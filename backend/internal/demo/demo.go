// Package demo is a make-believe Windows computer, to look around in. It runs
// inside the hub and connects to it as a real agent would; everything about it
// is made up and kept in memory.
package demo

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"labhub/internal/auth"
	"labhub/internal/proto"
	"labhub/internal/store"
)

const Name = "demo-pc"

var ErrTaken = errors.New("there is already a server called " + Name)

// Demo keeps the demo computer, if there is to be one. Its secret is kept in
// the hub's data folder; removing the server makes that worthless, and ends it.
type Demo struct {
	ctx  context.Context
	st   *store.Store
	file string
	hub  string // ws(s)://host:port

	mu      sync.Mutex
	running bool
}

// New prepares the demo for a hub that listens on listen.
func New(ctx context.Context, st *store.Store, dataDir, listen string, https bool) *Demo {
	first, _, _ := strings.Cut(listen, ",")
	host, port, _ := net.SplitHostPort(strings.TrimSpace(first))
	if ip := net.ParseIP(host); host == "" || ip != nil && ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	scheme := "ws://"
	if https {
		scheme = "wss://"
	}
	return &Demo{ctx: ctx, st: st, file: filepath.Join(dataDir, "demo-secret"), hub: scheme + net.JoinHostPort(host, port)}
}

// Resume brings the demo computer back after a restart of the hub.
func (d *Demo) Resume() {
	if b, err := os.ReadFile(d.file); err == nil && len(b) > 0 {
		d.start(string(b))
	}
}

// Add sets up the demo computer.
func (d *Demo) Add(ctx context.Context) error {
	_, err := d.st.GetServer(ctx, Name)
	if err == nil {
		return ErrTaken
	}
	if !errors.Is(err, store.ErrNotFound) {
		return err
	}
	d.mu.Lock()
	busy := d.running // one that was removed a moment ago
	d.mu.Unlock()
	if busy {
		return errors.New("the previous one is still closing down: try again in a few seconds")
	}
	secret := auth.NewSecret("as_")
	if err := os.WriteFile(d.file, []byte(secret), 0o600); err != nil {
		return err
	}
	if err := d.st.EnrollServer(ctx, Name, "demo", "shell,files", auth.HashToken(secret)); err != nil {
		os.Remove(d.file)
		return err
	}
	d.start(secret)
	return nil
}

func (d *Demo) start(secret string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.running {
		return
	}
	d.running = true
	go func() {
		pc := newPC()
		for d.ctx.Err() == nil {
			if d.connect(pc, secret) {
				os.Remove(d.file) // it was removed from labhub
				break
			}
			select {
			case <-d.ctx.Done():
			case <-time.After(2 * time.Second):
			}
		}
		d.mu.Lock()
		d.running = false
		d.mu.Unlock()
	}()
}

type link struct {
	pc     *pc
	ctx    context.Context
	hub    string
	header http.Header
	client *http.Client
	conn   *websocket.Conn
	mu     sync.Mutex
	shells map[string]*shell
}

func (l *link) send(m proto.Msg) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.conn.SetWriteDeadline(time.Now().Add(20 * time.Second))
	return l.conn.WriteJSON(m)
}

// connect stays until the connection ends; refused = the hub doesn't know it any more.
func (d *Demo) connect(p *pc, secret string) (refused bool) {
	h := http.Header{}
	h.Set("Authorization", "Bearer "+secret)
	h.Set("X-Agent-Name", Name)
	self := &tls.Config{InsecureSkipVerify: true} // it is talking to itself
	dialer := websocket.Dialer{HandshakeTimeout: 5 * time.Second, TLSClientConfig: self}
	conn, resp, err := dialer.Dial(d.hub+"/agent/v1/connect", h)
	if err != nil {
		return resp != nil && resp.StatusCode == http.StatusUnauthorized
	}
	defer conn.Close()
	ctx, cancel := context.WithCancel(d.ctx)
	defer cancel()
	defer context.AfterFunc(ctx, func() { conn.Close() })()
	l := &link{pc: p, ctx: ctx, hub: "http" + strings.TrimPrefix(d.hub, "ws"), header: h, client: &http.Client{Transport: &http.Transport{TLSClientConfig: self}}, conn: conn, shells: map[string]*shell{}}
	alive := func() { conn.SetReadDeadline(time.Now().Add(proto.DeadAfter)) }
	alive()
	conn.SetPingHandler(func(s string) error {
		alive()
		return conn.WriteControl(websocket.PongMessage, []byte(s), time.Now().Add(10*time.Second))
	})
	if l.send(proto.Msg{Type: proto.TypeHello, Info: p.info()}) != nil {
		return false
	}
	go func() {
		t := time.NewTicker(10 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				l.send(proto.Msg{Type: proto.TypeStats, Info: p.info()})
			}
		}
	}()
	for {
		var m proto.Msg
		if conn.ReadJSON(&m) != nil {
			return false
		}
		alive()
		switch m.Type {
		case proto.TypeOpen:
			l.shells[m.Session] = newShell(p, func(b string) { l.send(proto.Msg{Type: proto.TypeData, Session: m.Session, Data: []byte(b)}) })
		case proto.TypeData:
			if s := l.shells[m.Session]; s != nil && s.input(string(m.Data)) {
				delete(l.shells, m.Session)
				l.send(proto.Msg{Type: proto.TypeClose, Session: m.Session})
			}
		case proto.TypeClose, proto.TypeKill:
			delete(l.shells, m.Session)
		case proto.TypeFS:
			if m.FS != nil {
				go l.answer(m.Session, *m.FS)
			}
		}
	}
}

func (l *link) answer(id string, req proto.FSReq) {
	out, err := l.do(req)
	m := proto.Msg{Type: proto.TypeFSDone, Session: id}
	switch {
	case err == nil && out != nil:
		m.Data, _ = json.Marshal(out)
	case errors.Is(err, fs.ErrNotExist):
		m.Error, m.Code = "no such file or folder", http.StatusNotFound
	case errors.Is(err, fs.ErrExist):
		m.Error, m.Code = "something with that name already exists", http.StatusConflict
	case errors.Is(err, errNotEmpty):
		m.Error, m.Code = err.Error(), http.StatusConflict
	case errors.Is(err, errGone):
		m.Error, m.Code = err.Error(), http.StatusGone
	case errors.Is(err, errKept):
		m.Error, m.Code = err.Error(), http.StatusForbidden
	case err != nil:
		m.Error, m.Code = err.Error(), http.StatusBadRequest
	}
	l.send(m)
}

func (l *link) do(req proto.FSReq) (any, error) {
	p := l.pc
	switch req.Op {
	case proto.FSTerms:
		return []proto.Term{}, nil
	case proto.FSControl:
		return control, nil
	case proto.FSTasks:
		return p.taskList(), nil
	case proto.FSTaskEnd:
		return p.endTask(req.PID)
	case proto.FSServices:
		return p.serviceList(), nil
	case proto.FSServiceDo:
		return nil, p.serviceDo(req.Unit, req.Action)
	case proto.FSList:
		if req.Path == "" {
			req.Path = home
		}
		return p.list(req.Path)
	case proto.FSMkdir:
		return nil, p.put(req.Path, nil, true, false)
	case proto.FSRename:
		return nil, p.rename(req.Path, req.To)
	case proto.FSDelete:
		return nil, p.remove(req.Path)
	case proto.FSGet:
		b, err := p.read(req.Path)
		if err != nil {
			return nil, err
		}
		total := len(b)
		if req.Offset > 0 || req.Length > 0 {
			if req.Offset < 0 || req.Offset >= int64(total) {
				return nil, errors.New("the file is shorter than that")
			}
			b = b[req.Offset:]
			if req.Length > 0 {
				b = b[:min(int64(len(b)), req.Length)]
			}
		}
		resp, err := l.transfer(http.MethodPost, req.Transfer, bytes.NewReader(b), total)
		if err != nil {
			return nil, err
		}
		return nil, resp.Body.Close()
	case proto.FSPut:
		if err := p.mayPut(req.Path, req.Overwrite); err != nil {
			return nil, err
		}
		resp, err := l.transfer(http.MethodGet, req.Transfer, nil, 0)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(io.LimitReader(resp.Body, maxFile+1))
		if err != nil {
			return nil, err
		}
		if len(b) > maxFile {
			return nil, errors.New("the demo takes files up to 5 MB")
		}
		return nil, p.put(req.Path, b, false, req.Overwrite)
	}
	return nil, errors.New("the demo can't do this")
}

func (l *link) transfer(method, id string, body io.Reader, total int) (*http.Response, error) {
	req, err := http.NewRequestWithContext(l.ctx, method, l.hub+"/agent/v1/transfer/"+id, body)
	if err != nil {
		return nil, err
	}
	req.Header = l.header.Clone()
	req.Header.Set(proto.HeaderTotal, strconv.Itoa(total))
	resp, err := l.client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("the hub ended the transfer (HTTP %d)", resp.StatusCode)
	}
	return resp, nil
}

func jitter(base, by float64) float64 { return max(0, base+(rand.Float64()*2-1)*by) }

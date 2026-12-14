package agentgw

import (
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"labhub/internal/proto"
)

var (
	ErrNoFiles    = errors.New("this server's agent is too old for this; update it")
	ErrNotWindows = errors.New("labhub can't do this on Windows yet")
	ErrTimeout    = errors.New("the server didn't answer in time")
	errLost       = errors.New("the connection to the server was lost")
)

const fsTimeout = 20 * time.Second

// FSError is a refusal from the server itself (no such file, no permission...).
type FSError struct {
	Code int
	Msg  string
}

func (e *FSError) Error() string { return e.Msg }

// transfer is one file copy waiting for its agent to connect to
// /agent/v1/transfer/{id}. File contents use their own HTTP request rather
// than the agent's WebSocket, so a slow download never holds up a terminal.
type transfer struct {
	agent string
	conn  chan *agentConn
	gone  chan struct{} // closed when the browser side has finished or given up
}

type agentConn struct {
	w    http.ResponseWriter
	r    *http.Request
	done chan bool // the browser side is finished; false = abort the connection
}

// abort unblocks any read or write still running on the connection.
func (c *agentConn) abort() {
	rc := http.NewResponseController(c.w)
	rc.SetReadDeadline(time.Now())
	rc.SetWriteDeadline(time.Now())
}

// Supports reports why a server can't do something now, or nil if it can.
func (g *Gateway) Supports(name, feature string) error {
	_, err := g.featureAgent(name, feature)
	return err
}

func (g *Gateway) filesAgent(name string) (*agent, error) {
	return g.featureAgent(name, proto.FeatureFiles)
}

func (g *Gateway) featureAgent(name, feature string) (*agent, error) {
	g.mu.Lock()
	a := g.agents[name]
	g.mu.Unlock()
	if a == nil {
		return nil, ErrOffline
	}
	a.mu.Lock()
	ok := slices.Contains(a.info.Features, feature)
	windows := a.info.Platform == "windows"
	a.mu.Unlock()
	if !ok {
		if windows {
			return nil, ErrNotWindows
		}
		return nil, ErrNoFiles
	}
	return a, nil
}

// request registers for a reply and sends req. Call done when finished.
func (a *agent) request(req proto.FSReq) (id string, reply chan proto.Msg, done func(), err error) {
	id = newID()
	reply = make(chan proto.Msg, 1)
	a.mu.Lock()
	a.pending[id] = reply
	a.mu.Unlock()
	done = func() {
		a.mu.Lock()
		delete(a.pending, id)
		a.mu.Unlock()
	}
	return id, reply, done, a.send(proto.Msg{Type: proto.TypeFS, Session: id, FS: &req})
}

func (a *agent) wait(ctx context.Context, reply chan proto.Msg, limit time.Duration) ([]byte, error) {
	t := time.NewTimer(limit)
	defer t.Stop()
	select {
	case m := <-reply:
		return m.Data, replyErr(m)
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-a.gone:
		return nil, errLost
	case <-t.C:
		return nil, ErrTimeout
	}
}

func replyErr(m proto.Msg) error {
	if m.Error == "" {
		return nil
	}
	code := m.Code
	if code < 400 || code > 499 {
		code = http.StatusBadGateway
	}
	return &FSError{Code: code, Msg: m.Error}
}

// FS runs a small file operation (list, mkdir, rename, delete) and returns the agent's JSON.
func (g *Gateway) FS(ctx context.Context, name string, req proto.FSReq) ([]byte, error) {
	return g.FSWait(ctx, name, req, fsTimeout)
}

// FSWait is FS for operations that may take longer.
func (g *Gateway) FSWait(ctx context.Context, name string, req proto.FSReq, limit time.Duration) ([]byte, error) {
	a, err := g.filesAgent(name)
	if err != nil {
		return nil, err
	}
	_, reply, done, err := a.request(req)
	defer done()
	if err != nil {
		return nil, errLost
	}
	return a.wait(ctx, reply, limit)
}

// copying is a transfer whose agent has connected.
type copying struct {
	*agentConn
	reply   chan proto.Msg
	cleanup func()
	ended   bool
}

// end releases the agent's connection; ok=false cuts it, so the other side
// can tell the copy is incomplete. Only the first call counts.
func (c *copying) end(ok bool) {
	if !c.ended {
		c.ended = true
		c.done <- ok
	}
}

// open asks the agent to start a transfer and waits for it to connect.
// The caller must call end and cleanup.
func (g *Gateway) open(ctx context.Context, a *agent, req proto.FSReq) (*copying, error) {
	id := newID() + newID()
	req.Transfer = id
	t := &transfer{agent: a.name, conn: make(chan *agentConn), gone: make(chan struct{})}
	g.mu.Lock()
	g.transfers[id] = t
	g.mu.Unlock()
	_, reply, done, err := a.request(req)
	cleanup := func() {
		close(t.gone)
		g.mu.Lock()
		delete(g.transfers, id)
		g.mu.Unlock()
		done()
	}
	if err != nil {
		cleanup()
		return nil, errLost
	}
	timer := time.NewTimer(fsTimeout)
	defer timer.Stop()
	select {
	case c := <-t.conn:
		// If the server drops off mid-copy, don't wait on a dead connection.
		go func() {
			select {
			case <-a.gone:
				c.abort()
			case <-ctx.Done():
				c.abort()
			case <-t.gone:
			}
		}()
		return &copying{agentConn: c, reply: reply, cleanup: cleanup}, nil
	case m := <-reply: // refused before it connected
		if err = replyErr(m); err == nil {
			err = errLost
		}
	case <-ctx.Done():
		err = ctx.Err()
	case <-a.gone:
		err = errLost
	case <-timer.C:
		err = ErrTimeout
	}
	cleanup()
	return nil, err
}

// Download copies a file from the server. start is called once, before any
// data, with the size (-1 if unknown) and returns where to write.
func (g *Gateway) Download(ctx context.Context, name, path string, start func(size int64) io.Writer) error {
	return g.Fetch(ctx, name, proto.FSReq{Op: proto.FSGet, Path: path}, start)
}

// DownloadPart copies length bytes from offset (0 = to the end). start also
// gets the size of the whole file. Needs FeatureRanges.
func (g *Gateway) DownloadPart(ctx context.Context, name, path string, offset, length int64, start func(size, total int64) io.Writer) error {
	req := proto.FSReq{Op: proto.FSGet, Path: path, Offset: offset, Length: length}
	return g.fetch(ctx, name, req, func(r *http.Request) io.Writer {
		total, err := strconv.ParseInt(r.Header.Get(proto.HeaderTotal), 10, 64)
		if err != nil {
			total = -1
		}
		return start(r.ContentLength, total)
	})
}

// Fetch runs any operation in which the server sends data.
func (g *Gateway) Fetch(ctx context.Context, name string, req proto.FSReq, start func(size int64) io.Writer) error {
	return g.fetch(ctx, name, req, func(r *http.Request) io.Writer { return start(r.ContentLength) })
}

func (g *Gateway) fetch(ctx context.Context, name string, req proto.FSReq, start func(*http.Request) io.Writer) error {
	a, err := g.filesAgent(name)
	if err != nil {
		return err
	}
	c, err := g.open(ctx, a, req)
	if err != nil {
		return err
	}
	defer c.cleanup()
	defer c.end(false)
	if c.r.Method != http.MethodPost {
		return errLost
	}
	if _, err = io.Copy(start(c.r), c.r.Body); err != nil {
		return err
	}
	c.end(true)
	return nil
}

// Upload copies body to a file on the server and waits until it is saved.
func (g *Gateway) Upload(ctx context.Context, name, path string, overwrite bool, size int64, body io.Reader) error {
	return g.Push(ctx, name, proto.FSReq{Op: proto.FSPut, Path: path, Overwrite: overwrite}, size, body)
}

// Push runs any operation in which the server receives data. size -1 = unknown.
func (g *Gateway) Push(ctx context.Context, name string, req proto.FSReq, size int64, body io.Reader) error {
	a, err := g.filesAgent(name)
	if err != nil {
		return err
	}
	c, err := g.open(ctx, a, req)
	if err != nil {
		return err
	}
	defer c.cleanup()
	defer c.end(false) // the agent then discards the partial file
	if c.r.Method != http.MethodGet {
		return errLost
	}
	if size >= 0 {
		c.w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	}
	c.w.Header().Set("Content-Type", "application/octet-stream")
	c.w.WriteHeader(http.StatusOK)
	if _, err = io.Copy(c.w, body); err != nil {
		// The agent may have stopped for a reason it can tell us (disk full).
		select {
		case m := <-c.reply:
			if e := replyErr(m); e != nil {
				err = e
			}
		case <-time.After(time.Second):
		}
		return err
	}
	c.end(true)
	_, err = a.wait(ctx, c.reply, 2*time.Minute)
	return err
}

// HandleTransfer serves /agent/v1/transfer/{id}: the agent POSTs a file being
// downloaded, or GETs one being uploaded.
func (g *Gateway) HandleTransfer(w http.ResponseWriter, r *http.Request) {
	name := r.Header.Get("X-Agent-Name")
	if !validName(name) || !g.authorized(r.Context(), name, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	id := r.PathValue("id")
	g.mu.Lock()
	t := g.transfers[id]
	if t != nil && t.agent == name {
		delete(g.transfers, id) // one connection per transfer
	} else {
		t = nil
	}
	g.mu.Unlock()
	if t == nil {
		http.Error(w, "no such transfer", http.StatusNotFound)
		return
	}
	c := &agentConn{w: w, r: r, done: make(chan bool, 1)}
	select {
	case t.conn <- c:
	case <-t.gone:
		http.Error(w, "cancelled", http.StatusGone)
		return
	}
	if ok := <-c.done; !ok {
		panic(http.ErrAbortHandler) // cuts the connection so a partial copy can't look complete
	}
}

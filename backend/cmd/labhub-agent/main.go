// labhub-agent runs on each server. It dials OUT to the hub, so the server
// needs no open inbound ports, and serves shell sessions over that link.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	mrand "math/rand/v2"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/gorilla/websocket"

	"labhub/internal/proto"
)

// Config is the agent's identity, written by "labhub-agent enroll".
type Config struct {
	Hub    string   `json:"hub"`            // first address (kept for older configs)
	Hubs   []string `json:"hubs,omitempty"` // every ws(s):// address of /agent/v1/connect, tried in order
	Name   string   `json:"name"`           // server name, chosen when the join token was made
	CA     string   `json:"ca,omitempty"`   // the hub's own certificate authority, PEM
	Secret string   `json:"secret"`         // this agent's own secret (the hub keeps only its hash)
}

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "enroll":
			enroll(os.Args[2:])
			return
		case "version":
			fmt.Println("labhub-agent", proto.Version)
			return
		case "install-service":
			installService(os.Args[2:])
			return
		default:
			if platformCommand(os.Args[1], os.Args[2:]) {
				return
			}
		}
	}

	cfgPath := flag.String("config", defaultConfigPath(), "agent config written by 'labhub-agent enroll'")
	hubURL := flag.String("hub", os.Getenv("LABHUB_HUB"), "hub agent endpoint (dev, with LABHUB_AGENT_TOKEN)")
	name := flag.String("name", "", "server name (dev, with LABHUB_AGENT_TOKEN; default: hostname)")
	platformFlags()
	flag.Parse()

	// Don't leave anything running behind.
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sig
		platformStop()
		os.Exit(0)
	}()

	var cfg Config
	cfgFromFile := false
	if b, err := os.ReadFile(*cfgPath); err == nil {
		cfgFromFile = true
		startNewer()
		keepsUpdated = canUpdate()
		if err := json.Unmarshal(b, &cfg); err != nil {
			log.Fatalf("read %s: %v", *cfgPath, err)
		}
	} else if tok := os.Getenv("LABHUB_AGENT_TOKEN"); tok != "" {
		// Development: shared token instead of enrollment.
		cfg = Config{Hub: *hubURL, Name: *name, Secret: tok}
		if cfg.Hub == "" {
			cfg.Hub = "ws://127.0.0.1:8080/agent/v1/connect"
		}
		if cfg.Name == "" {
			cfg.Name, _ = os.Hostname()
		}
	} else {
		log.Fatalf("no config at %s: enroll first with 'labhub-agent enroll -hub URL -token TOKEN'", *cfgPath)
	}

	if len(cfg.Hubs) == 0 && cfg.Hub != "" {
		cfg.Hubs = []string{cfg.Hub}
	}
	var mu sync.Mutex
	hubs := func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), cfg.Hubs...) }
	// The hub may push a new address list (e.g. after its IP changed): save it.
	onHubs := func(list []string, ca string) {
		mu.Lock()
		defer mu.Unlock()
		if len(list) == 0 || ca == cfg.CA && strings.Join(list, ",") == strings.Join(cfg.Hubs, ",") {
			return
		}
		cfg.Hubs, cfg.Hub, cfg.CA = list, list[0], ca
		trust(ca)
		if b, err := json.MarshalIndent(cfg, "", "  "); err == nil && cfgFromFile {
			if err := saveConfig(*cfgPath, b); err != nil {
				log.Printf("could not save new hub addresses: %v", err)
				return
			}
		}
		log.Printf("hub addresses updated: %s", strings.Join(list, ", "))
	}

	trust(cfg.CA)

	// Reconnect forever: try every address in turn, then back off (1s..30s, with jitter).
	backoff := time.Second
	for {
		// Pick up an edited or re-enrolled config without needing a restart:
		// servers without a screen must be able to recover by themselves.
		if cfgFromFile {
			if next, err := loadConfig(*cfgPath); err == nil {
				mu.Lock()
				cfg = next
				trust(cfg.CA)
				mu.Unlock()
			} else {
				log.Printf("keeping the current settings: %v", err)
			}
		}
		start := time.Now()
		for _, h := range hubs() {
			err := run(h, cfg.Name, cfg.Secret, onHubs)
			log.Printf("%s: %v", h, err)
			if time.Since(start) > time.Minute || errors.Is(err, errSwitch) {
				break // we were connected for a while: start the list again from the top
			}
		}
		if time.Since(start) > time.Minute {
			backoff = time.Second
		}
		time.Sleep(backoff + time.Duration(mrand.Int64N(int64(backoff/2)+1)))
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
}

// loadConfig reads a complete agent config; a half-written one is an error.
func loadConfig(path string) (Config, error) {
	var c Config
	b, err := os.ReadFile(path)
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, fmt.Errorf("read %s: %w", path, err)
	}
	if len(c.Hubs) == 0 && c.Hub != "" {
		c.Hubs = []string{c.Hub}
	}
	if len(c.Hubs) == 0 || c.Name == "" || c.Secret == "" {
		return c, fmt.Errorf("%s is incomplete", path)
	}
	return c, nil
}

// dialHub connects to the hub. Go's own resolver (used in static builds) can't
// look up mDNS names, so for *.local addresses we ask the system's.
func dialHub(ctx context.Context, network, addr string) (net.Conn, error) {
	d := net.Dialer{Timeout: 6 * time.Second} // an address from another network never answers
	host, port, err := net.SplitHostPort(addr)
	if err == nil && strings.HasSuffix(strings.ToLower(host), ".local") {
		out, _ := exec.CommandContext(ctx, "getent", "ahostsv4", host).Output()
		tried := map[string]bool{}
		for _, line := range strings.Split(string(out), "\n") {
			f := strings.Fields(line)
			if len(f) == 0 || tried[f[0]] {
				continue
			}
			tried[f[0]] = true
			one, cancel := context.WithTimeout(ctx, 4*time.Second)
			conn, err := d.DialContext(one, network, net.JoinHostPort(f[0], port))
			cancel()
			if err == nil {
				return conn, nil
			}
		}
	}
	return d.DialContext(ctx, network, addr)
}

// enroll trades a one-time join token for this agent's own secret and saves
// it, with the hub URL and the server name, to the config file (mode 0600).
func enroll(args []string) {
	fs := flag.NewFlagSet("enroll", flag.ExitOnError)
	hub := fs.String("hub", "", "hub base URL, e.g. http://10.8.0.1:8080")
	token := fs.String("token", os.Getenv("LABHUB_JOIN"), "one-time join token from the Add server page")
	cfgPath := fs.String("config", defaultConfigPath(), "where to write the agent config")
	fs.Parse(args)
	if *hub == "" || *token == "" {
		log.Fatal("enroll needs -hub and -token")
	}
	base := strings.TrimRight(*hub, "/")

	body, _ := json.Marshal(map[string]string{"token": *token})
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Post(base+"/api/v1/agent/enroll", "application/json", bytes.NewReader(body))
	if err != nil {
		log.Fatalf("enroll: %v", err)
	}
	defer resp.Body.Close()
	var out struct {
		Name        string   `json:"name"`
		Secret      string   `json:"secret"`
		ConnectPath string   `json:"connect_path"`
		Hubs        []string `json:"hubs"`
		Error       string   `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&out); err != nil {
		log.Fatalf("enroll: bad response (HTTP %d)", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		log.Fatalf("enroll refused: %s", out.Error)
	}

	ws := "ws" + strings.TrimPrefix(base, "http") // http->ws, https->wss
	// Prefer the hub's advertised addresses; always keep the one we enrolled through as a fallback.
	hubs := append([]string(nil), out.Hubs...)
	if own := ws + out.ConnectPath; !contains(hubs, own) {
		hubs = append(hubs, own)
	}
	cfg := Config{Hub: hubs[0], Hubs: hubs, Name: out.Name, Secret: out.Secret}
	b, _ := json.MarshalIndent(cfg, "", "  ")
	if err := privateDir(filepath.Dir(*cfgPath)); err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(*cfgPath, b, 0o600); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("enrolled as %q; config saved to %s\n", out.Name, *cfgPath)
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// keepsUpdated: a real, enrolled agent, not one started for development.
var keepsUpdated bool

type agent struct {
	conn     *websocket.Conn
	writeMu  sync.Mutex
	mu       sync.Mutex
	sessions map[string]*session

	ctx         context.Context
	header      http.Header   // authenticates file transfers
	transferURL string        // http(s)://hub/agent/v1/transfer/
	fsSlots     chan struct{} // limits file operations running at once
}

type session struct {
	tty  tty
	term *term // outlives the session
}

// tty is a shell in a terminal of its own.
type tty interface {
	io.ReadWriteCloser
	Resize(cols, rows uint16) error
	Kill()              // it and what it started
	Wait()              // until it has ended
	Foreground() string // the name of what is running in it, if known
}

func (a *agent) send(m proto.Msg) error {
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	a.conn.SetWriteDeadline(time.Now().Add(20 * time.Second))
	return a.conn.WriteJSON(m)
}

var triedSecure atomic.Bool

var errSwitch = errors.New("changing to an encrypted connection")

func run(hubURL, name, token string, onHubs func([]string, string)) error {
	h := http.Header{}
	h.Set("Authorization", "Bearer "+token)
	h.Set("X-Agent-Name", name)
	dialer := websocket.Dialer{HandshakeTimeout: 15 * time.Second, NetDialContext: dialHub, Proxy: http.ProxyFromEnvironment, TLSClientConfig: tlsConf()}
	conn, resp, err := dialer.Dial(hubURL, h)
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusUnauthorized {
			return fmt.Errorf("refused by hub: this server was removed or its secret is wrong; enroll it again")
		}
		return err
	}
	defer conn.Close()
	log.Printf("connected to %s as %q", hubURL, name)

	// Keepalive: the hub pings every proto.PingEvery. If nothing arrives for
	// proto.DeadAfter (hub asleep, IP changed, cable pulled) the read fails and
	// we reconnect instead of waiting on a dead link forever.
	conn.SetReadDeadline(time.Now().Add(proto.DeadAfter))
	conn.SetPingHandler(func(data string) error {
		conn.SetReadDeadline(time.Now().Add(proto.DeadAfter))
		return conn.WriteControl(websocket.PongMessage, []byte(data), time.Now().Add(10*time.Second))
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel() // stops file transfers when the link drops
	a := &agent{conn: conn, sessions: map[string]*session{}, ctx: ctx, header: h, fsSlots: make(chan struct{}, 8),
		transferURL: "http" + strings.TrimPrefix(strings.TrimSuffix(hubURL, "/connect"), "ws") + "/transfer/"}
	defer a.closeAll()

	if err := a.send(proto.Msg{Type: proto.TypeHello, Info: collectInfo()}); err != nil {
		return err
	}

	if keepsUpdated {
		well := time.AfterFunc(30*time.Second, startedWell)
		defer well.Stop()
	}

	done := make(chan struct{})
	defer close(done)
	go func() {
		t := time.NewTicker(10 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				if a.send(proto.Msg{Type: proto.TypeStats, Info: collectInfo()}) != nil {
					return
				}
			}
		}
	}()

	for {
		var m proto.Msg
		if err := conn.ReadJSON(&m); err != nil {
			return err
		}
		conn.SetReadDeadline(time.Now().Add(proto.DeadAfter))
		switch m.Type {
		case proto.TypeOpen:
			a.open(m)
		case proto.TypeData:
			if s := a.get(m.Session); s != nil {
				s.tty.Write(m.Data)
			}
		case proto.TypeResize:
			if s := a.get(m.Session); s != nil {
				s.tty.Resize(m.Cols, m.Rows)
			}
		case proto.TypeClose:
			a.kill(m.Session)
		case proto.TypeKill:
			if s := a.get(m.Session); s != nil && s.term != nil {
				s.term.end()
			}
		case proto.TypeUpdate:
			if keepsUpdated {
				go a.update(m.Build, m.Force)
			}
		case proto.TypeFS:
			if m.FS != nil {
				go a.handleFS(m.Session, *m.FS)
			}
		case proto.TypeHubs:
			if onHubs != nil {
				onHubs(m.Hubs, m.CA)
				// Now that we know how, change to an encrypted connection. Once: if it
				// turns out not to work, this one will do.
				if len(m.Hubs) > 0 && strings.HasPrefix(hubURL, "ws:") && strings.HasPrefix(m.Hubs[0], "wss:") && !triedSecure.Swap(true) && secureWorks(m.Hubs[0]) {
					return errSwitch
				}
			}
		}
	}
}

func (a *agent) get(id string) *session {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.sessions[id]
}

func (a *agent) open(m proto.Msg) {
	cols, rows := m.Cols, m.Rows
	if cols == 0 || rows == 0 {
		cols, rows = 80, 24
	}
	if m.Term != "" {
		a.openTerm(m, cols, rows)
		return
	}
	f, err := startTTY(cols, rows)
	if err != nil {
		a.send(proto.Msg{Type: proto.TypeClose, Session: m.Session, Error: err.Error()})
		return
	}
	s := &session{tty: f}
	a.mu.Lock()
	a.sessions[m.Session] = s
	a.mu.Unlock()
	log.Printf("session %s opened", m.Session)

	go func() {
		buf := make([]byte, 32*1024)
		for {
			n, err := f.Read(buf)
			if n > 0 {
				if a.send(proto.Msg{Type: proto.TypeData, Session: m.Session, Data: append([]byte(nil), buf[:n]...)}) != nil {
					break
				}
			}
			if err != nil {
				break
			}
		}
		f.Wait()
		a.mu.Lock()
		delete(a.sessions, m.Session)
		a.mu.Unlock()
		f.Close()
		a.send(proto.Msg{Type: proto.TypeClose, Session: m.Session})
		log.Printf("session %s closed", m.Session)
	}()
}

func (a *agent) kill(id string) {
	s := a.get(id)
	if s != nil && s.term != nil {
		s.term.leave(id)
		a.mu.Lock()
		delete(a.sessions, id)
		a.mu.Unlock()
		return
	}
	if s != nil {
		s.tty.Kill()
	}
}

func (a *agent) closeAll() {
	a.mu.Lock()
	defer a.mu.Unlock()
	for id, s := range a.sessions {
		if s.term != nil {
			s.term.leave(id)
			continue
		}
		s.tty.Kill()
	}
}

// ---- system info ----

func collectInfo() *proto.Info {
	h, _ := os.Hostname()
	info := &proto.Info{Hostname: h, OS: osName(), Arch: runtime.GOARCH, Platform: platform, Version: proto.Version}
	info.NICs = nics()
	info.User = agentUser()
	info.Features = slices.Clone(features)
	if keepsUpdated {
		info.Features = append(info.Features, proto.FeatureUpdate)
		info.Build = ownSum()
	}
	stats.sample(info)
	info.Uptime = uptime()
	return info
}

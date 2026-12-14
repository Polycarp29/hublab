// Package agentgw accepts agent connections, keeps their live state and
// metrics history, and relays shell sessions between browsers and agents.
package agentgw

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"labhub/internal/auth"
	"labhub/internal/proto"
	"labhub/internal/store"
)

const historyLen = 360 // one hour at one point per 10 s

var ErrOffline = errors.New("server is not connected")

type Gateway struct {
	token          string
	store          *store.Store
	hubs           func() []string // base URLs agents can use now, best first
	builds         builds
	securePort, ca string

	mu        sync.Mutex
	agents    map[string]*agent
	hist      map[string]*history
	transfers map[string]*transfer
}

type agent struct {
	name    string
	conn    *websocket.Conn
	writeMu sync.Mutex

	mu       sync.Mutex
	info     proto.Info
	since    time.Time
	sessions map[string]*session
	pending  map[string]chan proto.Msg // file operations waiting for a reply
	gone     chan struct{}             // closed when the agent disconnects
}

type session struct {
	browser *websocket.Conn
	writeMu sync.Mutex
	done    chan struct{}
	once    sync.Once
	why     atomic.Int32 // the WebSocket close code to give the browser
}

// Close codes for terminals. 1000 = the shell has ended.
const (
	closeLost  = 4000 // the connection failed; the terminal may well still be running
	closeTaken = 4002 // opened somewhere else
)

func (s *session) write(kind int, data []byte) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	s.browser.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return s.browser.WriteMessage(kind, data)
}

func (s *session) end() { s.once.Do(func() { close(s.done) }) }

type history struct {
	t        []int64
	cpu, mem []float64
	rx, tx   []float64    // network, bytes per second
	sum      store.Metric // of this five minutes
	n        float64
}

func New(token string, st *store.Store, hubs func() []string, agentDir string) *Gateway {
	return &Gateway{builds: builds{dir: agentDir, m: map[string]build{}}, token: token, store: st, hubs: hubs, agents: map[string]*agent{}, hist: map[string]*history{}, transfers: map[string]*transfer{}}
}

// Hubs returns the agent URLs to use now (may be empty).
func (g *Gateway) Hubs() []string {
	var out []string
	for _, u := range g.hubs() {
		out = append(out, "ws"+strings.TrimPrefix(u, "http")+"/agent/v1/connect")
	}
	return out
}

// SetSecure adds the HTTPS side: its port, and who signed its certificate.
func (g *Gateway) SetSecure(port, ca string) { g.securePort, g.ca = port, ca }

// sendHubs tells an agent where to find the hub from now on.
func (g *Gateway) sendHubs(a *agent, info proto.Info) {
	m := proto.Msg{Type: proto.TypeHubs, Hubs: g.Hubs()}
	if len(m.Hubs) == 0 {
		return
	}
	if g.securePort != "" && slices.Contains(info.Features, proto.FeatureTLS) {
		var secure []string
		for _, h := range m.Hubs {
			if u, err := url.Parse(h); err == nil && u.Scheme == "ws" {
				u.Scheme, u.Host = "wss", net.JoinHostPort(u.Hostname(), g.securePort)
				secure = append(secure, strings.ToLower(u.String()))
			}
		}
		m.Hubs, m.CA = append(secure, m.Hubs...), g.ca
	}
	a.send(m)
}

func (a *agent) send(m proto.Msg) error {
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	a.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return a.conn.WriteJSON(m)
}

// agentUpgrader: agents are not browsers and send no Origin header.
var agentUpgrader = websocket.Upgrader{ReadBufferSize: 32 << 10, WriteBufferSize: 32 << 10}

// HandleAgent serves /agent/v1/connect.
//
// An enrolled agent authenticates with its own secret (only the hash is
// stored). Servers that predate enrollment, or dev setups, may use the
// optional shared LABHUB_AGENT_TOKEN instead.
func (g *Gateway) HandleAgent(w http.ResponseWriter, r *http.Request) {
	name := r.Header.Get("X-Agent-Name")
	if !validName(name) {
		http.Error(w, "bad agent name", http.StatusBadRequest)
		return
	}
	if !g.authorized(r.Context(), name, strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	conn, err := agentUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	conn.SetReadLimit(1 << 20)
	conn.SetReadDeadline(time.Now().Add(proto.DeadAfter))
	conn.SetPongHandler(func(string) error { return conn.SetReadDeadline(time.Now().Add(proto.DeadAfter)) })

	a := &agent{name: name, conn: conn, since: time.Now(), sessions: map[string]*session{}, pending: map[string]chan proto.Msg{}, gone: make(chan struct{})}
	g.mu.Lock()
	if old := g.agents[name]; old != nil {
		old.conn.Close() // a reconnect replaces the stale link
	}
	g.agents[name] = a
	g.mu.Unlock()

	ctx := context.Background()
	g.audit(ctx, name, "agent", "Agent connected from "+r.RemoteAddr)
	log.Printf("agent %q connected from %s", name, r.RemoteAddr)

	// Keepalive pings. WriteControl is safe alongside other writers.
	stopPing := make(chan struct{})
	go func() {
		t := time.NewTicker(proto.PingEvery)
		defer t.Stop()
		for {
			select {
			case <-stopPing:
				return
			case <-t.C:
				if conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(10*time.Second)) != nil {
					conn.Close()
					return
				}
			}
		}
	}()

	defer func() {
		close(stopPing)
		close(a.gone)
		g.mu.Lock()
		if g.agents[name] == a {
			delete(g.agents, name)
		}
		g.mu.Unlock()
		a.mu.Lock()
		for _, s := range a.sessions {
			s.end()
		}
		a.mu.Unlock()
		conn.Close()
		g.audit(ctx, name, "agent", "Agent disconnected")
		log.Printf("agent %q disconnected", name)
	}()

	for {
		var m proto.Msg
		if err := conn.ReadJSON(&m); err != nil {
			return // includes a silent link passing DeadAfter
		}
		conn.SetReadDeadline(time.Now().Add(proto.DeadAfter))
		switch m.Type {
		case proto.TypeHello, proto.TypeStats:
			if m.Info != nil {
				a.mu.Lock()
				a.info = *m.Info
				a.mu.Unlock()
				if m.Type == proto.TypeHello {
					g.sendHubs(a, *m.Info)
				}
				if m.Type == proto.TypeHello && g.AgentUpdate(*m.Info) == "waiting" {
					g.offerUpdate(a, *m.Info, false)
				}
				g.record(name, *m.Info)
				basic := *m.Info
				basic.Detail = nil // only of use while it is fresh
				if b, err := json.Marshal(basic); err == nil {
					g.store.UpsertServer(ctx, name, string(b))
				}
			}
		case proto.TypeData:
			if s := a.get(m.Session); s != nil {
				if s.write(websocket.BinaryMessage, m.Data) != nil {
					s.end()
				}
			}
		case proto.TypeFSDone:
			a.mu.Lock()
			ch := a.pending[m.Session]
			a.mu.Unlock()
			if ch != nil {
				select {
				case ch <- m:
				default: // already answered
				}
			}
		case proto.TypeClose:
			if s := a.get(m.Session); s != nil {
				s.why.Store(1000)
				if m.Code == proto.CodeTaken {
					s.why.Store(closeTaken)
				}
				if m.Error != "" {
					s.write(websocket.BinaryMessage, []byte("\r\n[labhub] "+m.Error+"\r\n"))
				}
				s.end()
			}
		}
	}
}

func (g *Gateway) authorized(ctx context.Context, name, secret string) bool {
	if secret == "" {
		return false
	}
	h, err := g.store.ServerSecretHash(ctx, name)
	if err == nil && h != "" {
		return subtle.ConstantTimeCompare([]byte(auth.HashToken(secret)), []byte(h)) == 1
	}
	// Not enrolled: only the shared dev token works, if one is configured.
	return g.token != "" && subtle.ConstantTimeCompare([]byte(secret), []byte(g.token)) == 1
}

// Disconnect drops a live agent connection (used when a server is removed).
func (g *Gateway) Disconnect(name string) {
	g.mu.Lock()
	a := g.agents[name]
	delete(g.hist, name)
	g.mu.Unlock()
	if a != nil {
		a.conn.Close()
	}
}

func (a *agent) get(id string) *session {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.sessions[id]
}

func (g *Gateway) record(name string, info proto.Info) {
	mem := 0.0
	if info.MemTotal > 0 {
		mem = float64(info.MemUsed) / float64(info.MemTotal) * 100
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	h := g.hist[name]
	if h == nil {
		h = &history{}
		g.hist[name] = h
	}
	h.t = append(h.t, time.Now().Unix())
	h.cpu = append(h.cpu, round1(info.CPU))
	h.mem = append(h.mem, round1(mem))
	rx, tx := 0.0, 0.0
	if d := info.Detail; d != nil {
		rx, tx = d.NetRx, d.NetTx
	}
	h.rx, h.tx = append(h.rx, float64(int64(rx))), append(h.tx, float64(int64(tx)))
	disk := 0.0
	if d := info.Detail; d != nil {
		for _, k := range d.Disks {
			if k.Total > 0 {
				disk = max(disk, 100*float64(k.Used)/float64(k.Total))
			}
		}
	}
	if t := time.Now().Unix() / 300 * 300; h.sum.T != t {
		if h.n > 0 {
			m := h.sum
			m.CPU, m.Mem, m.Rx, m.Tx = m.CPU/h.n, m.Mem/h.n, m.Rx/h.n, m.Tx/h.n
			go func() {
				if err := g.store.AddMetric(context.Background(), name, m); err != nil {
					log.Printf("metrics: %v", err)
				}
			}()
		}
		h.sum, h.n = store.Metric{T: t}, 0
	}
	h.sum.CPU += info.CPU
	h.sum.Mem += mem
	h.sum.Disk = max(h.sum.Disk, disk)
	h.sum.Rx += rx
	h.sum.Tx += tx
	h.n++
	if n := len(h.t); n > historyLen {
		h.t, h.cpu, h.mem = h.t[n-historyLen:], h.cpu[n-historyLen:], h.mem[n-historyLen:]
		h.rx, h.tx = h.rx[n-historyLen:], h.tx[n-historyLen:]
	}
}

// ---- read side for the API ----

type Status struct {
	Name     string     `json:"name"`
	Online   bool       `json:"online"`
	Since    int64      `json:"since,omitempty"`
	Sessions int        `json:"sessions"`
	Info     proto.Info `json:"info"`
}

// Live returns the status of every connected agent, keyed by name.
func (g *Gateway) Live() map[string]Status {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := make(map[string]Status, len(g.agents))
	for name, a := range g.agents {
		a.mu.Lock()
		out[name] = Status{Name: name, Online: true, Since: a.since.Unix(), Sessions: len(a.sessions), Info: a.info}
		a.mu.Unlock()
	}
	return out
}

type Metrics struct {
	T   []int64   `json:"t"`
	CPU []float64 `json:"cpu"`
	Mem []float64 `json:"mem"`
	Rx  []float64 `json:"rx"` // network, bytes per second
	Tx  []float64 `json:"tx"`
}

func (g *Gateway) Metrics(name string) Metrics {
	g.mu.Lock()
	defer g.mu.Unlock()
	h := g.hist[name]
	if h == nil {
		return Metrics{T: []int64{}, CPU: []float64{}, Mem: []float64{}, Rx: []float64{}, Tx: []float64{}}
	}
	return Metrics{
		T:   append([]int64(nil), h.t...),
		CPU: append([]float64(nil), h.cpu...),
		Mem: append([]float64(nil), h.mem...),
		Rx:  append([]float64(nil), h.rx...),
		Tx:  append([]float64(nil), h.tx...),
	}
}

// Names of online agents, sorted.
func (g *Gateway) Names() []string {
	g.mu.Lock()
	defer g.mu.Unlock()
	names := make([]string, 0, len(g.agents))
	for n := range g.agents {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// ---- shell relay ----

// Shell runs one terminal session between an upgraded browser WebSocket and
// the named agent. It returns when either side ends.
//
// Browser -> hub: JSON text frames {"t":"data","d":"..."} / {"t":"resize","c":N,"r":N}
// Hub -> browser: raw terminal output as binary frames.
// With term, the terminal carries on when the browser leaves, for owner to come back to.
func (g *Gateway) Shell(name string, browser *websocket.Conn, cols, rows uint16, term, owner string) error {
	g.mu.Lock()
	a := g.agents[name]
	g.mu.Unlock()
	if a == nil {
		return ErrOffline
	}

	id := newID()
	s := &session{browser: browser, done: make(chan struct{})}
	s.why.Store(1000)
	if term != "" {
		s.why.Store(closeLost)
	}
	a.mu.Lock()
	a.sessions[id] = s
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		delete(a.sessions, id)
		a.mu.Unlock()
		a.send(proto.Msg{Type: proto.TypeClose, Session: id})
	}()

	if err := a.send(proto.Msg{Type: proto.TypeOpen, Session: id, Cols: cols, Rows: rows, Term: term, Owner: owner}); err != nil {
		return err
	}

	// Reader: browser -> agent. Ends the session when the browser goes away.
	go func() {
		defer s.end()
		for {
			var m struct {
				T string `json:"t"`
				D string `json:"d"`
				C uint16 `json:"c"`
				R uint16 `json:"r"`
			}
			if err := browser.ReadJSON(&m); err != nil {
				return
			}
			switch m.T {
			case "data":
				if a.send(proto.Msg{Type: proto.TypeData, Session: id, Data: []byte(m.D)}) != nil {
					return
				}
			case "kill":
				a.send(proto.Msg{Type: proto.TypeKill, Session: id})
			case "resize":
				if m.C > 0 && m.R > 0 {
					a.send(proto.Msg{Type: proto.TypeResize, Session: id, Cols: m.C, Rows: m.R})
				}
			}
		}
	}()

	<-s.done
	s.write(websocket.CloseMessage, websocket.FormatCloseMessage(int(s.why.Load()), "session ended"))
	return nil
}

// ---- helpers ----

func (g *Gateway) audit(ctx context.Context, server, event, details string) {
	if err := g.store.AddAudit(ctx, store.Event{User: "system", Server: server, Event: event, Details: details}); err != nil {
		log.Printf("audit: %v", err)
	}
}

// ValidName reports whether s is an acceptable server name.
func ValidName(s string) bool { return validName(s) }

func validName(s string) bool {
	if len(s) == 0 || len(s) > 63 {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '.' || c == '_' || c >= 'A' && c <= 'Z') {
			return false
		}
	}
	return true
}

func newID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func round1(f float64) float64 { return float64(int64(f*10+0.5)) / 10 }

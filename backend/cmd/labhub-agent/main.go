// labhub-agent runs on each server. It dials OUT to the hub, so the server
// needs no open inbound ports, and serves shell sessions over that link.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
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
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
	"github.com/gorilla/websocket"

	"labhub/internal/proto"
)

// Config is the agent's identity, written by "labhub-agent enroll".
type Config struct {
	Hub    string   `json:"hub"`            // first address (kept for older configs)
	Hubs   []string `json:"hubs,omitempty"` // every ws(s):// address of /agent/v1/connect, tried in order
	Name   string   `json:"name"`           // server name, chosen when the join token was made
	Secret string   `json:"secret"`         // this agent's own secret (the hub keeps only its hash)
}

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "enroll":
			enroll(os.Args[2:])
			return
		case "control":
			controlMain(os.Args[2:])
			return
		case "allow-control":
			allowControl(os.Args[2:])
			return
		case "install-service":
			installService(os.Args[2:])
			return
		}
	}

	cfgPath := flag.String("config", defaultConfigPath(), "agent config written by 'labhub-agent enroll'")
	hubURL := flag.String("hub", os.Getenv("LABHUB_HUB"), "hub agent endpoint (dev, with LABHUB_AGENT_TOKEN)")
	name := flag.String("name", "", "server name (dev, with LABHUB_AGENT_TOKEN; default: hostname)")
	flag.DurationVar(&desk.idleAfter, "desktop-idle", 30*time.Minute, "stop the remote desktop after this long with nobody connected")
	flag.Parse()

	// Don't leave the remote desktop behind.
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-sig
		desk.stop()
		os.Exit(0)
	}()

	var cfg Config
	cfgFromFile := false
	if b, err := os.ReadFile(*cfgPath); err == nil {
		cfgFromFile = true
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
	onHubs := func(list []string) {
		mu.Lock()
		defer mu.Unlock()
		if len(list) == 0 || strings.Join(list, ",") == strings.Join(cfg.Hubs, ",") {
			return
		}
		cfg.Hubs, cfg.Hub = list, list[0]
		if b, err := json.MarshalIndent(cfg, "", "  "); err == nil && cfgFromFile {
			if err := os.WriteFile(*cfgPath, b, 0o600); err != nil {
				log.Printf("could not save new hub addresses: %v", err)
				return
			}
		}
		log.Printf("hub addresses updated: %s", strings.Join(list, ", "))
	}

	// Reconnect forever: try every address in turn, then back off (1s..30s, with jitter).
	backoff := time.Second
	for {
		// Pick up an edited or re-enrolled config without needing a restart:
		// servers without a screen must be able to recover by themselves.
		if cfgFromFile {
			if next, err := loadConfig(*cfgPath); err == nil {
				mu.Lock()
				cfg = next
				mu.Unlock()
			} else {
				log.Printf("keeping the current settings: %v", err)
			}
		}
		start := time.Now()
		for _, h := range hubs() {
			err := run(h, cfg.Name, cfg.Secret, onHubs)
			log.Printf("%s: %v", h, err)
			if time.Since(start) > time.Minute {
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
	var d net.Dialer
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
	if err := os.MkdirAll(filepath.Dir(*cfgPath), 0o700); err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(*cfgPath, b, 0o600); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("enrolled as %q; config saved to %s\n", out.Name, *cfgPath)
}

// installService registers the agent with systemd so it keeps running after
// the terminal closes and starts again after a reboot. As root it installs a
// system service; as a normal user, a systemd --user service (no root needed).
func installService(args []string) {
	fs := flag.NewFlagSet("install-service", flag.ExitOnError)
	cfgPath := fs.String("config", defaultConfigPath(), "agent config written by 'labhub-agent enroll'")
	fs.Parse(args)

	if _, err := os.Stat(*cfgPath); err != nil {
		log.Fatalf("no config at %s: run 'labhub-agent enroll' first", *cfgPath)
	}
	cfgAbs, _ := filepath.Abs(*cfgPath)
	exe, err := os.Executable()
	if err != nil {
		log.Fatal(err)
	}
	exe, _ = filepath.EvalSymlinks(exe)

	root := os.Geteuid() == 0
	unitDir := "/etc/systemd/system"
	wantedBy := "multi-user.target"
	ctl := []string{"systemctl"}
	if !root {
		dir, err := os.UserConfigDir()
		if err != nil {
			log.Fatal(err)
		}
		unitDir = filepath.Join(dir, "systemd", "user")
		wantedBy = "default.target"
		ctl = []string{"systemctl", "--user"}
	}
	unit := fmt.Sprintf(`[Unit]
Description=labhub agent
After=network-online.target
Wants=network-online.target

[Service]
ExecStart=%s -config %s
Restart=always
RestartSec=5

[Install]
WantedBy=%s
`, exe, cfgAbs, wantedBy)

	if err := os.MkdirAll(unitDir, 0o755); err != nil {
		log.Fatal(err)
	}
	unitPath := filepath.Join(unitDir, "labhub-agent.service")
	if err := os.WriteFile(unitPath, []byte(unit), 0o644); err != nil {
		log.Fatal(err)
	}
	for _, cmd := range [][]string{append(ctl, "daemon-reload"), append(ctl, "enable", "labhub-agent"), append(ctl, "restart", "labhub-agent")} {
		c := exec.Command(cmd[0], cmd[1:]...)
		c.Stdout, c.Stderr = os.Stdout, os.Stderr
		if err := c.Run(); err != nil {
			log.Fatalf("%s: %v", strings.Join(cmd, " "), err)
		}
	}
	fmt.Printf("labhub agent is now a %s service (%s).\n", map[bool]string{true: "system", false: "user"}[root], unitPath)
	fmt.Printf("It keeps running after you close this terminal. Logs: %s status labhub-agent\n", strings.Join(ctl, " "))
	if !root {
		fmt.Println("To keep it running after you log out and start it at boot, run once:")
		fmt.Printf("  sudo loginctl enable-linger %s\n", os.Getenv("USER"))
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func defaultConfigPath() string {
	if os.Geteuid() == 0 {
		return "/etc/labhub/agent.json"
	}
	if dir, err := os.UserConfigDir(); err == nil {
		return filepath.Join(dir, "labhub", "agent.json")
	}
	return "agent.json"
}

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
	cmd *exec.Cmd
	pty *os.File
}

func (a *agent) send(m proto.Msg) error {
	a.writeMu.Lock()
	defer a.writeMu.Unlock()
	return a.conn.WriteJSON(m)
}

func run(hubURL, name, token string, onHubs func([]string)) error {
	h := http.Header{}
	h.Set("Authorization", "Bearer "+token)
	h.Set("X-Agent-Name", name)
	dialer := websocket.Dialer{HandshakeTimeout: 15 * time.Second, NetDialContext: dialHub, Proxy: http.ProxyFromEnvironment}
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
				s.pty.Write(m.Data)
			}
		case proto.TypeResize:
			if s := a.get(m.Session); s != nil {
				pty.Setsize(s.pty, &pty.Winsize{Cols: m.Cols, Rows: m.Rows})
			}
		case proto.TypeClose:
			a.kill(m.Session)
		case proto.TypeFS:
			if m.FS != nil {
				go a.handleFS(m.Session, *m.FS)
			}
		case proto.TypeHubs:
			if onHubs != nil {
				onHubs(m.Hubs)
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
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/bash"
		if _, err := os.Stat(shell); err != nil {
			shell = "/bin/sh"
		}
	}
	cmd := exec.Command(shell, "-l")
	cmd.Env = append(os.Environ(), "TERM=xterm-256color")
	if home, err := os.UserHomeDir(); err == nil {
		cmd.Dir = home
	}
	size := &pty.Winsize{Cols: 80, Rows: 24}
	if m.Cols > 0 && m.Rows > 0 {
		size = &pty.Winsize{Cols: m.Cols, Rows: m.Rows}
	}
	f, err := pty.StartWithSize(cmd, size)
	if err != nil {
		a.send(proto.Msg{Type: proto.TypeClose, Session: m.Session, Error: err.Error()})
		return
	}
	s := &session{cmd: cmd, pty: f}
	a.mu.Lock()
	a.sessions[m.Session] = s
	a.mu.Unlock()
	log.Printf("session %s opened (%s)", m.Session, shell)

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
		cmd.Wait()
		a.mu.Lock()
		delete(a.sessions, m.Session)
		a.mu.Unlock()
		f.Close()
		a.send(proto.Msg{Type: proto.TypeClose, Session: m.Session})
		log.Printf("session %s closed", m.Session)
	}()
}

func (a *agent) kill(id string) {
	if s := a.get(id); s != nil && s.cmd.Process != nil {
		s.cmd.Process.Kill()
	}
}

func (a *agent) closeAll() {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, s := range a.sessions {
		if s.cmd.Process != nil {
			s.cmd.Process.Kill()
		}
	}
}

// ---- system info (Linux /proc) ----

func collectInfo() *proto.Info {
	h, _ := os.Hostname()
	info := &proto.Info{Hostname: h, OS: osName(), Arch: runtime.GOARCH, Version: proto.Version}
	info.NICs = nics()
	info.Features = []string{proto.FeatureFiles, proto.FeatureSync, proto.FeatureDesktop, proto.FeatureServices, proto.FeatureRanges, proto.FeatureControl}
	stats.sample(info)
	if b, err := os.ReadFile("/proc/uptime"); err == nil {
		if f := strings.Fields(string(b)); len(f) > 0 {
			v, _ := strconv.ParseFloat(f[0], 64)
			info.Uptime = uint64(v)
		}
	}
	return info
}

// nics lists the physical network cards, so the hub can wake this server later.
// Bridges, VPNs and containers have no "device" entry and are skipped.
func nics() []proto.NIC {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []proto.NIC
	for _, i := range ifs {
		dir := filepath.Join("/sys/class/net", i.Name)
		if _, err := os.Stat(filepath.Join(dir, "device")); err != nil || len(i.HardwareAddr) != 6 {
			continue
		}
		_, err := os.Stat(filepath.Join(dir, "wireless"))
		out = append(out, proto.NIC{Name: i.Name, MAC: i.HardwareAddr.String(), Wireless: err == nil})
	}
	return out
}

func osName() string {
	f, err := os.Open("/etc/os-release")
	if err != nil {
		return runtime.GOOS
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if v, ok := strings.CutPrefix(sc.Text(), "PRETTY_NAME="); ok {
			return strings.Trim(v, `"`)
		}
	}
	return runtime.GOOS
}

package phones

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"net"
	"os"
	"strings"
	"sync"
	"time"
)

// Router watches the hardware address of the router this computer uses.
// Someone who wants to listen in pretends to be it, and then the address
// changes. It only reads this computer's own records, and sends nothing.
type Router struct {
	mu      sync.Mutex
	now     spot
	seen    time.Time
	since   time.Time
	was     string
	changed time.Time
	read    func() spot
}

type spot struct{ iface, mine, ip, mac string }

type RouterState struct {
	IP      string `json:"ip"` // "" = not known
	MAC     string `json:"mac"`
	Since   int64  `json:"since"`
	Was     string `json:"was,omitempty"` // its address before
	Changed int64  `json:"changed,omitempty"`
}

func NewRouter() *Router { return &Router{read: look} }

func (r *Router) Run(ctx context.Context) {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		r.check(time.Now())
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// How long a change stays worth telling, and how long this computer may have
// been away (asleep, unplugged) and still call it the same network.
const (
	tellFor = time.Hour
	gap     = time.Minute
)

func (r *Router) check(now time.Time) {
	s := r.read()
	r.mu.Lock()
	defer r.mu.Unlock()
	if s.mac == "" {
		return // not in the records just now
	}
	old := r.now
	// Round(0): by the clock on the wall, which also goes on while asleep.
	same := old.mac != "" && old.iface == s.iface && old.mine == s.mine && old.ip == s.ip && now.Round(0).Sub(r.seen.Round(0)) <= gap
	switch {
	case !same:
		r.since, r.was, r.changed = now, "", time.Time{}
	case old.mac != s.mac:
		r.since, r.was, r.changed = now, old.mac, now
	}
	r.now, r.seen = s, now
}

func (r *Router) State() RouterState {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := RouterState{IP: r.now.ip, MAC: r.now.mac}
	if !r.since.IsZero() {
		s.Since = r.since.Unix()
	}
	if !r.changed.IsZero() && time.Since(r.changed) < tellFor {
		s.Was, s.Changed = r.was, r.changed.Unix()
	}
	return s
}

func look() (s spot) {
	routes, _ := os.ReadFile("/proc/net/route")
	var gw net.IP
	for line := range strings.Lines(string(routes)) {
		f := strings.Fields(line)
		if len(f) < 3 || f[1] != "00000000" || f[2] == "00000000" {
			continue
		}
		b, err := hex.DecodeString(f[2])
		if err != nil || len(b) != 4 {
			continue
		}
		gw = make(net.IP, 4)
		binary.BigEndian.PutUint32(gw, binary.NativeEndian.Uint32(b))
		s.iface, s.ip = f[0], gw.String()
		break
	}
	if gw == nil {
		return s
	}
	if i, err := net.InterfaceByName(s.iface); err == nil {
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.Contains(gw) {
				s.mine = n.IP.String()
			}
		}
	}
	arp, _ := os.ReadFile("/proc/net/arp")
	for line := range strings.Lines(string(arp)) {
		f := strings.Fields(line)
		if len(f) >= 6 && f[0] == s.ip && f[5] == s.iface && f[2] != "0x0" && f[3] != "00:00:00:00:00:00" {
			s.mac = f[3]
		}
	}
	return s
}

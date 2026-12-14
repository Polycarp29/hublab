package agentgw

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"labhub/internal/proto"
)

// Agent programs this hub hands out; agents keep themselves the same as these.
type builds struct {
	dir string
	mu  sync.Mutex
	m   map[string]build
}

type build struct {
	mod  time.Time
	size int64
	sum  string
}

// ProgramFile is the name of the agent for a kind of computer: amd64 and arm64
// for Linux, windows-amd64 and windows-arm64. "" = there is no such agent.
func ProgramFile(kind string) string {
	switch kind {
	case "amd64", "arm64":
		return "labhub-agent-linux-" + kind
	case "windows-amd64", "windows-arm64":
		return "labhub-agent-" + kind + ".exe"
	}
	return ""
}

func kindOf(info proto.Info) string {
	if info.Platform != "" {
		return info.Platform + "-" + info.Arch
	}
	return info.Arch
}

// sum is the SHA-256 of the agent for a kind of CPU, or "" if there is none.
func (b *builds) sum(arch string) string {
	name := ProgramFile(arch)
	if name == "" {
		return ""
	}
	path := filepath.Join(b.dir, name)
	fi, err := os.Stat(path)
	if err != nil {
		return ""
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if c, ok := b.m[arch]; ok && c.mod.Equal(fi.ModTime()) && c.size == fi.Size() {
		return c.sum
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return ""
	}
	c := build{fi.ModTime(), fi.Size(), hex.EncodeToString(h.Sum(nil))}
	b.m[arch] = c
	return c.sum
}

// AgentUpdate says how an agent stands: "" = current or unknown, "waiting" =
// it will update itself when nothing is running, "manual" = it can't.
func (g *Gateway) AgentUpdate(info proto.Info) string {
	want := g.builds.sum(kindOf(info))
	switch {
	case want == "" || info.Build == want:
		return ""
	case slices.Contains(info.Features, proto.FeatureUpdate):
		return "waiting"
	default:
		return "manual"
	}
}

func (g *Gateway) offerUpdate(a *agent, info proto.Info, force bool) error {
	return a.send(proto.Msg{Type: proto.TypeUpdate, Build: g.builds.sum(kindOf(info)), Force: force})
}

// UpdateAgent makes an agent update now, even if that ends what is running.
func (g *Gateway) UpdateAgent(name string) error {
	a, err := g.featureAgent(name, proto.FeatureUpdate)
	if err != nil {
		return err
	}
	a.mu.Lock()
	info := a.info
	a.mu.Unlock()
	if g.AgentUpdate(info) == "" {
		return nil
	}
	return g.offerUpdate(a, info, true)
}

// WatchAddresses tells agents when the hub's addresses change.
func (g *Gateway) WatchAddresses(stop <-chan struct{}) {
	last := g.Hubs()
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
		}
		now := g.Hubs()
		if len(now) == 0 || slices.Equal(now, last) {
			continue
		}
		last = now
		g.mu.Lock()
		agents := make([]*agent, 0, len(g.agents))
		for _, a := range g.agents {
			agents = append(agents, a)
		}
		g.mu.Unlock()
		for _, a := range agents {
			a.mu.Lock()
			info := a.info
			a.mu.Unlock()
			go g.sendHubs(a, info)
		}
	}
}

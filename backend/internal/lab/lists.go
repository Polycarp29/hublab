package lab

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Lists of what is known to be bad, from people who keep track of that. They
// are only downloaded: nothing about a phone is sent anywhere.
type lists struct {
	dir string

	mu       sync.Mutex
	at       time.Time
	busy     bool
	nets     []netip.Prefix    // computers criminals use
	hosts    map[string]string // spying apps' servers, and whose
	packages map[string]string // spying apps, by id
	hashes   map[string]string // known bad files, by SHA-256
}

var sources = []struct{ file, url string }{
	{"feodo.txt", "https://feodotracker.abuse.ch/downloads/ipblocklist.txt"},
	{"drop.json", "https://www.spamhaus.org/drop/drop_v4.json"},
	{"stalkerware.yaml", "https://raw.githubusercontent.com/AssoEchap/stalkerware-indicators/master/ioc.yaml"},
	{"stalkerware.csv", "https://raw.githubusercontent.com/AssoEchap/stalkerware-indicators/master/samples.csv"},
}

// A harmless file made for trying out virus scanners (eicar.org).
const eicar = "275a021bbfb6489e54d471899f7db9d1663fc695ec2fe2a2c4538aabf651fd0f"

type ListState struct {
	At    int64 `json:"at"` // 0 = there are none yet
	Nets  int   `json:"nets"`
	Apps  int   `json:"apps"`
	Files int   `json:"files"`
	Hosts int   `json:"hosts"`
}

func (l *lists) state() ListState {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := ListState{Nets: len(l.nets), Apps: len(l.packages), Files: len(l.hashes), Hosts: len(l.hosts)}
	if !l.at.IsZero() {
		s.At = l.at.Unix()
	}
	return s
}

// freshen loads what was kept, and gets newer ones once a day.
func (l *lists) freshen() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.hosts == nil {
		l.read()
	}
	if l.busy || time.Since(l.at) < 24*time.Hour {
		return
	}
	l.busy = true
	go func() {
		ok := false
		for _, s := range sources {
			if err := l.fetch(s.url, filepath.Join(l.dir, s.file)); err != nil {
				log.Printf("threat list %s: %v", s.file, err)
			} else {
				ok = true
			}
		}
		l.mu.Lock()
		defer l.mu.Unlock()
		l.read()
		l.busy = false
		if !ok { // try again in an hour
			l.at = time.Now().Add(-23 * time.Hour)
		}
	}()
}

func (l *lists) fetch(url, to string) error {
	if err := os.MkdirAll(l.dir, 0o700); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "threat-list-fetcher")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New(resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 20<<20))
	if err != nil || len(b) < 100 {
		return errors.New("it came out incomplete")
	}
	if err := os.WriteFile(to+".new", b, 0o600); err != nil {
		return err
	}
	return os.Rename(to+".new", to)
}

var hostName = regexp.MustCompile(`^[a-z0-9-]+(\.[a-z0-9-]+)+$`)

func (l *lists) read() {
	l.nets, l.hosts, l.packages, l.hashes = nil, map[string]string{}, map[string]string{}, map[string]string{eicar: "a test file for virus scanners (harmless)"}
	l.at = time.Time{}
	each := func(file string, f func(line string)) {
		h, err := os.Open(filepath.Join(l.dir, file))
		if err != nil {
			return
		}
		defer h.Close()
		if fi, err := h.Stat(); err == nil && (l.at.IsZero() || fi.ModTime().Before(l.at)) {
			l.at = fi.ModTime() // of the oldest
		}
		sc := bufio.NewScanner(h)
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			f(sc.Text())
		}
	}
	each("feodo.txt", func(s string) {
		if a, err := netip.ParseAddr(strings.TrimSpace(s)); err == nil {
			l.addNet(netip.PrefixFrom(a, a.BitLen()))
		}
	})
	each("drop.json", func(s string) {
		var v struct{ Cidr string }
		if json.Unmarshal([]byte(s), &v) == nil {
			if p, err := netip.ParsePrefix(v.Cidr); err == nil {
				l.addNet(p)
			}
		}
	})
	name, part := "", ""
	each("stalkerware.yaml", func(s string) {
		if v, ok := strings.CutPrefix(s, "- name:"); ok {
			name, part = strings.TrimSpace(v), ""
			return
		}
		t := strings.TrimSpace(s)
		if v, ok := strings.CutPrefix(t, "- "); ok {
			v = strings.ToLower(strings.Trim(v, `"' `))
			switch part {
			case "packages":
				if hostName.MatchString(strings.ReplaceAll(v, "_", "-")) {
					l.packages[v] = name
				}
			case "websites", "c2", "domains", "distribution":
				if hostName.MatchString(v) && part != "distribution" {
					l.hosts[v] = name
				}
			}
			return
		}
		if k, _, ok := strings.Cut(t, ":"); ok && strings.HasSuffix(t, ":") {
			part = k
		}
	})
	each("stalkerware.csv", func(s string) {
		f := strings.Split(s, ",")
		if len(f) >= 5 && len(f[0]) == 64 {
			l.hashes[strings.ToLower(f[0])] = "a spying app (" + f[4] + ")"
		}
	})
}

// addNet leaves out anything that isn't out on the internet, and whole continents, should a list be wrong.
func (l *lists) addNet(p netip.Prefix) {
	a := p.Addr()
	if a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() || a.IsUnspecified() || a.Is4() && p.Bits() < 8 {
		return
	}
	l.nets = append(l.nets, p.Masked())
}

func (l *lists) badAddr(a netip.Addr) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, p := range l.nets {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// badHost also knows what is under a bad one.
func (l *lists) badHost(h string) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	for h = strings.ToLower(h); strings.Contains(h, "."); _, h, _ = strings.Cut(h, ".") {
		if who := l.hosts[h]; who != "" {
			return who
		}
	}
	return ""
}

func (l *lists) badPackage(id string) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.packages[strings.ToLower(id)]
}

func (l *lists) badHash(h string) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.hashes[h]
}

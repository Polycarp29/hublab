// Package reach works out the addresses this hub can be reached at. They
// change by themselves, for instance when a laptop joins another network.
package reach

import (
	"net"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

type Finder struct {
	configured []string // -public-url
	port       string   // "" = only reachable from this computer

	mu   sync.Mutex
	at   time.Time
	urls []string
}

// New takes the -public-url list and the -listen addresses.
func New(configured []string, listen string) *Finder {
	f := &Finder{configured: configured}
	for _, l := range strings.Split(listen, ",") {
		host, port, err := net.SplitHostPort(strings.TrimSpace(l))
		if err != nil {
			continue
		}
		if ip := net.ParseIP(host); host == "" || ip != nil && !ip.IsLoopback() {
			f.port = port
			break
		}
	}
	return f
}

// URLs lists base URLs, best first. Empty = nothing is known.
func (f *Finder) URLs() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if time.Since(f.at) > 5*time.Second {
		f.at = time.Now()
		f.urls = arrange(f.configured, f.port, Local(), hostname())
	}
	return slices.Clone(f.urls)
}

// arrange puts what works now first: configured addresses, except private
// ones this computer doesn't have at the moment, which go last in case it
// gets them back; then the ones it has.
func arrange(configured []string, port string, mine []net.IP, host string) []string {
	var good, stale []string
	for _, c := range configured {
		u, err := url.Parse(c)
		if err != nil {
			continue
		}
		ip := net.ParseIP(u.Hostname())
		if ip != nil && ip.IsPrivate() && !slices.ContainsFunc(mine, ip.Equal) {
			stale = append(stale, c)
		} else {
			good = append(good, c)
		}
	}
	if port != "" {
		var found []string
		for _, ip := range mine {
			found = append(found, "http://"+net.JoinHostPort(ip.String(), port))
		}
		// An address goes before the name: not every network can look names up.
		names := slices.DeleteFunc(slices.Clone(good), func(s string) bool { return !strings.Contains(s, ".local") })
		good = slices.DeleteFunc(good, func(s string) bool { return strings.Contains(s, ".local") })
		good = append(append(good, found...), names...)
		if host != "" {
			good = append(good, "http://"+net.JoinHostPort(host+".local", port))
		}
	}
	var out []string
	for _, u := range append(good, stale...) {
		if !slices.Contains(out, u) {
			out = append(out, u)
		}
	}
	return out
}

func hostname() string {
	h, _ := os.Hostname()
	h, _, _ = strings.Cut(h, ".")
	if h == "localhost" {
		return ""
	}
	return h
}

// Local lists this computer's own IPv4 addresses on real networks and VPNs
// (not containers' or virtual machines' bridges), the main one first.
func Local() []net.IP {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []net.IP
	for _, i := range ifs {
		_, err := os.Stat("/sys/class/net/" + i.Name + "/device")
		vpn := strings.HasPrefix(i.Name, "tailscale") || strings.HasPrefix(i.Name, "wg")
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 || err != nil && !vpn {
			continue
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && !n.IP.IsLinkLocalUnicast() {
				out = append(out, n.IP.To4())
			}
		}
	}
	// The one that leads to the internet. Nothing is sent.
	if c, err := net.Dial("udp4", "192.0.2.1:9"); err == nil {
		main := c.LocalAddr().(*net.UDPAddr).IP
		c.Close()
		slices.SortStableFunc(out, func(a, b net.IP) int {
			switch {
			case a.Equal(main) && !b.Equal(main):
				return -1
			case b.Equal(main) && !a.Equal(main):
				return 1
			}
			return 0
		})
	}
	return out
}

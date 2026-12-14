package phones

import (
	"context"
	"net"
	"strconv"
	"sync"
	"time"
)

// OpenPort is something that answers on a phone. Ordinarily nothing does.
type OpenPort struct {
	Port int    `json:"port"`
	What string `json:"what"`
}

var known = []OpenPort{{21, "File sharing (FTP)"}, {22, "Remote terminal (SSH)"}, {23, "Remote terminal without encryption (Telnet)"}, {53, "Name lookups"}, {80, "Web page"}, {443, "Web page"}, {445, "File sharing (Windows)"}, {1080, "Proxy"}, {2121, "File sharing (FTP)"}, {2222, "Remote terminal (SSH)"}, {3128, "Proxy"}, {3389, "Remote screen"}, {4444, "Often used by break-in tools"}, {5037, "Debugging by a computer"}, {5555, "Debugging over the network: anyone on it could control the phone"}, {5800, "Remote screen (VNC)"}, {5900, "Remote screen (VNC)"}, {5901, "Remote screen (VNC)"}, {7001, "Screen sharing (AirPlay)"}, {8000, "Web page"}, {8008, "Casting"}, {8009, "Casting"}, {8022, "Remote terminal (Termux)"}, {8080, "Web page"}, {8443, "Web page"}, {8888, "Web page or proxy"}, {9090, "Web page"}, {12345, "Often used by break-in tools"}, {27042, "App tampering tool (Frida)"}, {31337, "Often used by break-in tools"}}

// Ports tries, gently, whether the well-known ones answer. It connects and hangs up.
func Ports(ctx context.Context, ip string) []OpenPort {
	found := make([]bool, len(known))
	slots := make(chan struct{}, 6)
	var wg sync.WaitGroup
	for i, p := range known {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			d := net.Dialer{Timeout: 1500 * time.Millisecond}
			if c, err := d.DialContext(ctx, "tcp", net.JoinHostPort(ip, strconv.Itoa(p.Port))); err == nil {
				c.Close()
				found[i] = true
			}
		})
	}
	wg.Wait()
	out := []OpenPort{}
	for i, ok := range found {
		if ok {
			out = append(out, known[i])
		}
	}
	return out
}

package reach

import (
	"net"
	"slices"
	"testing"
)

func TestArrange(t *testing.T) {
	conf := []string{"http://192.168.13.38:8080", "http://box.local:8080"}
	for _, c := range []struct {
		name string
		mine string
		want []string
	}{
		{"same network", "192.168.13.38", []string{"http://192.168.13.38:8080", "http://box.local:8080"}},
		{"moved", "192.168.100.16", []string{"http://192.168.100.16:8080", "http://box.local:8080", "http://192.168.13.38:8080"}},
	} {
		if got := arrange(conf, "8080", []net.IP{net.ParseIP(c.mine)}, "box"); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v", c.name, got)
		}
	}
	if got := arrange([]string{"https://hub.example.com"}, "8080", []net.IP{net.ParseIP("10.0.0.2")}, ""); got[0] != "https://hub.example.com" {
		t.Errorf("a public name goes first: %v", got)
	}
	if got := arrange(nil, "", []net.IP{net.ParseIP("10.0.0.2")}, "box"); len(got) != 0 {
		t.Errorf("only on this computer: %v", got)
	}
}

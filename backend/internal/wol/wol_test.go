package wol

import (
	"bytes"
	"net"
	"testing"
	"time"
)

func TestNormalize(t *testing.T) {
	for in, want := range map[string]string{
		"3C-52-82-AA-BB-CC":       "3c:52:82:aa:bb:cc",
		"3c52.82aa.bbcc":          "3c:52:82:aa:bb:cc",
		"":                        "",
		"nope":                    "",
		"ff:ff:ff:ff:ff:ff":       "",
		"00:00:00:00:00:00":       "",
		"02:00:5e:10:00:00:00:01": "",
	} {
		got, err := Normalize(in)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("Normalize(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}

func TestPacket(t *testing.T) {
	p, err := Packet("02:00:00:00:00:01")
	if err != nil || len(p) != 102 {
		t.Fatalf("len %d, err %v", len(p), err)
	}
	if !bytes.Equal(p[:6], bytes.Repeat([]byte{0xff}, 6)) || !bytes.Equal(p[96:], []byte{2, 0, 0, 0, 0, 1}) {
		t.Errorf("bad packet % x", p)
	}
}

func TestBroadcastOf(t *testing.T) {
	for in, want := range map[string]string{
		"192.168.1.38/24": "192.168.1.255",
		"10.1.2.3/20":      "10.1.15.255",
		"10.0.0.1/32":      "<nil>",
		"fe80::1/64":       "<nil>",
	} {
		ip, n, _ := net.ParseCIDR(in)
		n.IP = ip
		if got := broadcastOf(n).String(); got != want {
			t.Errorf("%s: got %s, want %s", in, got, want)
		}
	}
}

// Really broadcasts (to a made-up MAC) and receives it on this machine.
func TestSendArrives(t *testing.T) {
	if b, _ := broadcasts(); len(b) == 0 {
		t.Skip("no broadcast network here")
	}
	l, err := net.ListenUDP("udp4", &net.UDPAddr{})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err := Send([]string{"02:00:00:00:00:01"}, l.LocalAddr().(*net.UDPAddr).Port); err != nil {
		t.Fatal(err)
	}
	l.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 256)
	n, _, err := l.ReadFrom(buf)
	if err != nil {
		t.Fatal(err)
	}
	if want, _ := Packet("02:00:00:00:00:01"); !bytes.Equal(buf[:n], want) {
		t.Errorf("got % x", buf[:n])
	}
}

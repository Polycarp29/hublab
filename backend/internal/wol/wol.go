// Package wol powers on sleeping or switched-off machines with Wake-on-LAN.
package wol

import (
	"bytes"
	"errors"
	"net"
	"strconv"
	"time"
)

// Port is the usual Wake-on-LAN port ("discard"). The network card matches the
// packet's contents, so nothing has to be listening on it.
const Port = 9

var (
	ErrBadMAC    = errors.New("not a valid MAC address (example: 3c:52:82:aa:bb:cc)")
	ErrNoNetwork = errors.New("the hub has no network it can send a wake signal on")
)

// Normalize checks a MAC address and returns it as lowercase aa:bb:cc:dd:ee:ff.
func Normalize(s string) (string, error) {
	mac, err := net.ParseMAC(s)
	if err != nil || len(mac) != 6 || mac[0]&1 == 1 || bytes.Equal(mac, make([]byte, 6)) {
		return "", ErrBadMAC // also refuses multicast/broadcast and all-zero addresses
	}
	return mac.String(), nil
}

// Packet builds the magic packet: six 0xff bytes, then the MAC sixteen times.
func Packet(mac string) ([]byte, error) {
	norm, err := Normalize(mac)
	if err != nil {
		return nil, err
	}
	hw, _ := net.ParseMAC(norm)
	return append(bytes.Repeat([]byte{0xff}, 6), bytes.Repeat(hw, 16)...), nil
}

// Send broadcasts a magic packet for every MAC on every IPv4 network the hub
// is attached to. UDP can be lost, so each packet goes out three times.
// Success means the signal was sent; the target never acknowledges it.
func Send(macs []string, port int) error {
	var packets [][]byte
	for _, m := range macs {
		p, err := Packet(m)
		if err != nil {
			return err
		}
		packets = append(packets, p)
	}
	targets, err := broadcasts()
	if err != nil {
		return err
	}
	conn, err := net.ListenPacket("udp4", ":0") // Go sets SO_BROADCAST on UDP sockets
	if err != nil {
		return err
	}
	defer conn.Close()

	sent := false
	lastErr := ErrNoNetwork
	for i := range 3 {
		if i > 0 {
			time.Sleep(100 * time.Millisecond)
		}
		for _, ip := range targets {
			for _, p := range packets {
				if _, err := conn.WriteTo(p, &net.UDPAddr{IP: ip, Port: port}); err != nil {
					lastErr = errors.New("broadcast to " + net.JoinHostPort(ip.String(), strconv.Itoa(port)) + ": " + err.Error())
				} else {
					sent = true
				}
			}
		}
	}
	if !sent {
		return lastErr
	}
	return nil
}

func broadcasts() ([]net.IP, error) {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	var out []net.IP
	for _, i := range ifs {
		const want = net.FlagUp | net.FlagBroadcast | net.FlagRunning
		if i.Flags&want != want || i.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := i.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok {
				if ip := broadcastOf(n); ip != nil {
					out = append(out, ip)
				}
			}
		}
	}
	return out, nil
}

// broadcastOf returns the network's broadcast address, or nil if it has none.
func broadcastOf(n *net.IPNet) net.IP {
	ip := n.IP.To4()
	ones, bits := n.Mask.Size()
	if ip == nil || bits != 32 || ones > 30 {
		return nil
	}
	out := make(net.IP, 4)
	for i := range out {
		out[i] = ip[i] | ^n.Mask[i]
	}
	return out
}

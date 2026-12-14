//go:build linux

package main

import (
	"testing"

	"labhub/internal/proto"
)

func TestLoopback(t *testing.T) {
	for s, want := range map[string]bool{"0100007F": true, "00000000": false, "260DA8C0": false, "00000000000000000000000001000000": true, "00000000000000000000000000000000": false, "0000000000000000FFFF00000100007F": true, "x": false} {
		if got := loopback(s); got != want {
			t.Errorf("%s: %v", s, got)
		}
	}
}

func TestWho(t *testing.T) {
	m := whoLine.FindStringSubmatch("me       pts/0        2026-12-11 08:00 (192.168.1.5)")
	if m == nil || m[1] != "me" || m[3] != "192.168.1.5" {
		t.Error(m)
	}
	if m := whoLine.FindStringSubmatch("me seat0 2026-12-11 08:00"); m == nil || m[3] != "" {
		t.Error(m)
	}
}

func TestHealth(t *testing.T) {
	h := lookHealth(nil, false)
	if h == nil || h.Ports == nil || h.Users == nil {
		t.Fatalf("%+v", h)
	}
}

func TestSessions(t *testing.T) {
	got := parseSessions("Name=me\nClass=manager\nState=active\n\nRemoteHost=\nName=me\nClass=user\nState=active\n\nRemoteHost=10.0.0.2\nName=you\nClass=user\nState=online\n\nName=old\nClass=user\nState=closing\n")
	if len(got) != 2 || got[0].User != "me" || got[1].From != "10.0.0.2" {
		t.Error(got)
	}
}

func TestContainerPorts(t *testing.T) {
	got := containerPorts([]proto.Container{{Name: "web", Ports: "0.0.0.0:80->3000/tcp, [::]:80->3000/tcp, 127.0.0.1:90-91->90-91/tcp, 9000/tcp, 0.0.0.0:53->53/udp"}})
	if len(got) != 3 || got[portKey{80, true}] == "" || got[portKey{91, false}] == "" {
		t.Error(got)
	}
}

//go:build linux

package main

import (
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestUnitAllowed(t *testing.T) {
	for _, c := range []struct {
		unit, action string
		ok           bool
	}{
		{"nginx", "stop", true}, {"getty@tty1", "restart", true}, {"ssh", "restart", true},
		{"ssh", "stop", false}, {"ssh.service", "stop", false}, {"labhub-agent", "stop", false}, {"systemd-logind", "restart", false}, {"dbus", "restart", false},
		{"nginx", "mask", false}, {"-Hroot@evil", "stop", false}, {"a b", "stop", false}, {"../x", "start", false}, {"/etc/x", "start", false}, {"", "stop", false}, {"a\nb", "stop", false},
	} {
		if got := unitAllowed(c.unit, c.action) == nil; got != c.ok {
			t.Errorf("%s %s: got %v", c.action, c.unit, got)
		}
	}
}

func TestSignalTask(t *testing.T) {
	cmd := exec.Command("sleep", "60")
	if err := cmd.Start(); err != nil {
		t.Skip(err)
	}
	go cmd.Wait()
	p, ok := readProc(cmd.Process.Pid)
	for range 50 { // until it has become sleep
		if ok && p.name == "sleep" && !p.kernel {
			break
		}
		time.Sleep(10 * time.Millisecond)
		p, ok = readProc(cmd.Process.Pid)
	}
	if !ok {
		t.Fatal("not found")
	}
	if _, err := signalTask(p.pid, p.start+1, false); err != errChanged {
		t.Fatalf("a different program: %v", err)
	}
	if gone, err := signalTask(p.pid, p.start, false); !gone || err != nil {
		t.Fatalf("got %v %v", gone, err)
	}
	me, _ := readProc(os.Getpid())
	if _, err := signalTask(me.pid, me.start, false); err != errProtected {
		t.Fatalf("itself: %v", err)
	}
	if one, ok := readProc(1); ok {
		if _, err := signalTask(1, one.start, true); err != errProtected {
			t.Fatalf("init: %v", err)
		}
	}
}

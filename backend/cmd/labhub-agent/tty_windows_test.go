package main

import (
	"strings"
	"testing"
	"time"
)

func TestTTY(t *testing.T) {
	f, err := startTTY(80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	out := make(chan string, 1)
	go func() {
		var all strings.Builder
		b := make([]byte, 4096)
		for {
			n, err := f.Read(b)
			all.Write(b[:n])
			if strings.Contains(all.String(), "wordstwo") || err != nil {
				out <- all.String()
				return
			}
		}
	}()
	f.Resize(100, 30)
	time.Sleep(2 * time.Second)
	f.Write([]byte("echo words^two\r")) // cmd drops the ^, so this isn't just what was typed
	select {
	case s := <-out:
		if !strings.Contains(s, "wordstwo") {
			t.Errorf("%q", s)
		}
	case <-time.After(10 * time.Second):
		t.Error("no answer")
	}
	f.Kill()
	done := make(chan bool)
	go func() { f.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Error("it goes on")
	}
}

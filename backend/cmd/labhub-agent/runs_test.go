//go:build linux

package main

import (
	"testing"
	"time"
)

func TestScript(t *testing.T) {
	if err := startScript("t1", "read x\necho \"got:$x\"\ncat\necho after\nexit 4\n"); err != nil {
		t.Skip(err)
	}
	for range 100 {
		r, err := lookScript("t1", 0)
		if err != nil {
			t.Fatal(err)
		}
		if r.Ended {
			if r.Exit != 4 || r.Output[max(0, len(r.Output)-len("got:\nafter\n")):] != "got:\nafter\n" {
				t.Fatalf("%d %q", r.Exit, r.Output)
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("never ended")
}

//go:build linux

package main

import "testing"

func TestParseUnits(t *testing.T) {
	got := parseUnits("ssh.service loaded active running OpenBSD Secure Shell server\n"+
		"● backup.service loaded failed failed Nightly backup\n"+
		"gone.service not-found inactive dead gone.service\n\n", false)
	if len(got) != 2 || got[0].Name != "ssh" || got[0].Sub != "running" || got[1].Name != "backup" || got[1].Active != "failed" || got[1].Desc != "Nightly backup" {
		t.Fatalf("got %+v", got)
	}
}

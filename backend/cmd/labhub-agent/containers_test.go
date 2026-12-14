//go:build linux

package main

import "testing"

func TestContainers(t *testing.T) {
	got := parseContainers(`{"ID":"abc","Names":"web","Image":"nginx","State":"running","Status":"Up 2 hours","Ports":"80/tcp"}` + "\n" +
		`{"Id":"def","Names":["db"],"Image":"postgres","State":"exited","Status":"Exited"}` + "\nnonsense\n")
	if len(got) != 2 || got[0].Name != "db" || got[1].Name != "web" || got[1].Ports != "80/tcp" || got[0].State != "exited" {
		t.Fatalf("%+v", got)
	}
	for _, c := range [][2]string{{"stop", "--all"}, {"stop", "a b"}, {"rm", "web"}, {"exec", "web"}, {"logs", "-f"}, {"stop", ""}} {
		if _, err := containerArgs(c[0], c[1]); err == nil {
			t.Errorf("%v allowed", c)
		}
	}
}

//go:build linux

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrivate(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	os.MkdirAll(filepath.Join(home, ".labhub", "apps", "1"), 0o700)
	os.Symlink(filepath.Join(home, ".labhub"), filepath.Join(home, "way-in"))
	for p, want := range map[string]bool{"": false, "/.labhub": true, "/.labhub/apps/1/x": true, "/.labhubx": false, "/way-in/apps": true, "/way-in/none/y": true, "/Documents/../.labhub": true} {
		if got := private(home + p); got != want {
			t.Errorf("%q: %v", p, got)
		}
	}
}

func TestBinds(t *testing.T) {
	d := t.TempDir()
	os.MkdirAll(d+"/src", 0o700)
	os.WriteFile(d+"/src/a", nil, 0o600)
	os.MkdirAll(d+"/uploads", 0o700)
	os.WriteFile(d+"/uploads/.gitkeep", nil, 0o600)
	in := strings.ReplaceAll(`{"services":{"a":{"volumes":[{"type":"bind","source":"D/data"},{"type":"bind","source":"D/src"},{"type":"bind","source":"D/uploads"},{"type":"bind","source":"D/conf","read_only":true},{"type":"bind","source":"/etc"},{"type":"volume","source":"db"},{"type":"bind","source":"D"}]}}}`, "D", d)
	var out strings.Builder
	if err := binds(strings.NewReader(in), &out, d); err != nil {
		t.Fatal(err)
	}
	if out.String() != "keep data\nwarn src\nkeep uploads\n" {
		t.Errorf("%q", out.String())
	}
}

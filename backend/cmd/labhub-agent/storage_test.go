//go:build linux

package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestEmptyDir(t *testing.T) {
	base := t.TempDir()
	out, in := filepath.Join(base, "out"), filepath.Join(base, "in")
	os.MkdirAll(filepath.Join(in, "a", "b"), 0o700)
	os.MkdirAll(out, 0o700)
	os.WriteFile(filepath.Join(out, "precious"), []byte("x"), 0o600)
	os.WriteFile(filepath.Join(in, "a", "b", "f"), []byte("x"), 0o600)
	os.Symlink(out, filepath.Join(in, "link"))
	os.Symlink(out, filepath.Join(in, "a", "link"))
	if err := emptyDir(in); err != nil {
		t.Fatal(err)
	}
	if l, _ := os.ReadDir(in); len(l) != 0 {
		t.Errorf("left %v", l)
	}
	if _, err := os.Stat(filepath.Join(out, "precious")); err != nil {
		t.Fatal("followed a link out of the folder")
	}
	link := filepath.Join(base, "link")
	os.Symlink(out, link)
	if emptyDir(link) == nil {
		t.Error("emptied what a link points to")
	}
	if _, err := os.Stat(filepath.Join(out, "precious")); err != nil {
		t.Fatal("followed a link")
	}
}

func TestScan(t *testing.T) {
	d := t.TempDir()
	os.MkdirAll(filepath.Join(d, "big", "sub"), 0o700)
	os.WriteFile(filepath.Join(d, "big", "sub", "f"), make([]byte, 1<<20), 0o600)
	os.Link(filepath.Join(d, "big", "sub", "f"), filepath.Join(d, "big", "again"))
	os.WriteFile(filepath.Join(d, "small"), make([]byte, 10<<10), 0o600)
	u := scan(context.Background(), d, func(int64) {})
	if len(u.Entries) != 2 || u.Entries[0].Name != "big" || !u.Entries[0].Dir || u.Entries[1].Dir || u.Entries[0].Size < 1<<20 || u.Entries[0].Size > 3<<19 {
		t.Fatalf("%+v", u)
	}
}

func TestParseSize(t *testing.T) {
	for s, want := range map[string]int64{"2.626GB": 2626000000, "1.5kB (10%)": 1500, "0B": 0, "": 0, "392.5MB (96%)": 392500000} {
		if got := parseSize(s); got != want {
			t.Errorf("%q: %d", s, got)
		}
	}
}

package demo

import (
	"strings"
	"testing"
)

func TestFiles(t *testing.T) {
	p := newPC()
	if l, err := p.list("/"); err != nil || len(l.Entries) != 2 {
		t.Fatal(l, err)
	}
	for _, bad := range []string{"/C:/nope/x", "/E:", "/C:/a:b", "/x"} {
		if p.put(bad, nil, false, false) == nil {
			t.Error(bad)
		}
	}
	if p.put("/D:/a", nil, true, false) != nil || p.put("/D:/a/b", []byte("x"), false, false) != nil || p.remove("/D:/a") == nil || p.rename("/D:/a", "/D:/a/c") == nil || p.rename("/D:/a", "/C:/z") != nil {
		t.Error("changes")
	}
	if b, err := p.read("/C:/z/b"); err != nil || string(b) != "x" {
		t.Error(b, err)
	}
	if p.remove("/C:") == nil || p.rename("/D:", "/C:/d") == nil {
		t.Error("drives must stay")
	}
	if p.put("/D:/big", make([]byte, maxTotal), false, false) == nil {
		t.Error("no limit")
	}
}

func TestShell(t *testing.T) {
	var out strings.Builder
	s := newShell(newPC(), func(b string) { out.WriteString(b) })
	if s.input("echo hix\x7f\r\x1b[Acd ..\r") || !strings.Contains(out.String(), "\r\nhi\r\n") || s.dir != "/C:/Users" {
		t.Error(out.String(), s.dir)
	}
	s.input("cd C:\\\rcd ..\rdir é\x7f\x7f\x7f\r%s %d\r")
	if strings.Contains(out.String(), "MISSING") || !s.input("exit\r") {
		t.Error(out.String())
	}
}

package secret

import (
	"bytes"
	"os"
	"testing"
)

func TestBox(t *testing.T) {
	d := t.TempDir()
	b, err := Open(d)
	if err != nil {
		t.Fatal(err)
	}
	s := b.Seal("PASSWORD=hunter2", "app 1")
	if bytes.Contains(s, []byte("hunter2")) || bytes.Equal(s, b.Seal("PASSWORD=hunter2", "app 1")) {
		t.Error("not well hidden")
	}
	again, _ := Open(d)
	if got, err := again.Open(s, "app 1"); got != "PASSWORD=hunter2" || err != nil {
		t.Fatal(got, err)
	}
	if _, err := again.Open(s, "app 2"); err == nil {
		t.Error("opened in the wrong place")
	}
	s[len(s)-1] ^= 1
	if _, err := again.Open(s, "app 1"); err == nil {
		t.Error("opened after tampering")
	}
	if other, _ := Open(t.TempDir()); other != nil {
		if _, err := other.Open(b.Seal("x", "y"), "y"); err == nil {
			t.Error("opened with another key")
		}
	}
	if fi, _ := os.Stat(d + "/secrets.key"); fi.Mode().Perm() != 0o600 {
		t.Error(fi.Mode())
	}
}

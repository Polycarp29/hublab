package phones

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCache(t *testing.T) {
	c := NewCache(filepath.Join(t.TempDir(), "x"))
	c.most = 25
	if c.Get(1, "a") != nil {
		t.Error("nothing yet")
	}
	for _, k := range []string{"a", "b", "c"} {
		c.Put(1, k, []byte("0123456789"))
		time.Sleep(15 * time.Millisecond)
	}
	c.Get(1, "a") // seen again: b is now the oldest
	c.PutGallery(1, Gallery{Items: []Media{{Path: "/sdcard/x"}}, At: 5, Live: true})
	if c.Get(1, "b") != nil || c.Get(1, "a") == nil || c.Get(1, "c") == nil {
		t.Error("trimmed wrong")
	}
	if g, ok := c.Gallery(1); !ok || g.Live || g.At != 5 || len(g.Items) != 1 {
		t.Error(g, ok)
	}
	if c.Get(2, "a") != nil {
		t.Error("another phone's")
	}
	if fi, err := os.Stat(c.file(1, "a")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Error(fi, err)
	}
	c.Forget(1)
	if _, ok := c.Gallery(1); ok || c.Get(1, "a") != nil {
		t.Error("still there")
	}
}

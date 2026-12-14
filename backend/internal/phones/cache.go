package phones

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"
)

// Cache keeps what was seen of phones' galleries, so that it can be looked at
// again while a phone is locked or away. Removing a phone removes it all.
type Cache struct {
	dir  string
	most int64 // bytes for each phone
}

func NewCache(dir string) *Cache { return &Cache{dir: dir, most: 300 << 20} }

func (c *Cache) of(phone int64) string { return filepath.Join(c.dir, strconv.FormatInt(phone, 10)) }

func (c *Cache) file(phone int64, key string) string {
	sum := sha256.Sum256([]byte(key))
	return filepath.Join(c.of(phone), hex.EncodeToString(sum[:16]))
}

func (c *Cache) Get(phone int64, key string) []byte {
	name := c.file(phone, key)
	b, err := os.ReadFile(name)
	if err != nil || len(b) == 0 {
		return nil
	}
	now := time.Now()
	os.Chtimes(name, now, now) // the longest unseen go first
	return b
}

func (c *Cache) Put(phone int64, key string, b []byte) {
	if len(b) == 0 || os.MkdirAll(c.of(phone), 0o700) != nil {
		return
	}
	tmp, err := os.CreateTemp(c.of(phone), ".new-") // 0600
	if err != nil {
		return
	}
	_, err = tmp.Write(b)
	if err = errors.Join(err, tmp.Close()); err == nil {
		err = os.Rename(tmp.Name(), c.file(phone, key))
	}
	if err != nil {
		os.Remove(tmp.Name())
	}
}

// Trim makes room, oldest first.
func (c *Cache) Trim(phone int64) {
	list, err := os.ReadDir(c.of(phone))
	if err != nil {
		return
	}
	var all []fs.FileInfo
	var total int64
	for _, e := range list {
		if fi, err := e.Info(); err == nil && fi.Mode().IsRegular() && e.Name() != "gallery.json" {
			all = append(all, fi)
			total += fi.Size()
		}
	}
	slices.SortFunc(all, func(a, b fs.FileInfo) int { return a.ModTime().Compare(b.ModTime()) })
	for _, fi := range all {
		if total <= c.most {
			return
		}
		if os.Remove(filepath.Join(c.of(phone), fi.Name())) == nil {
			total -= fi.Size()
		}
	}
}

// Gallery is a phone's photos, videos and music, as they were At.
type Gallery struct {
	Items []Media `json:"items"`
	At    int64   `json:"at"`
	Live  bool    `json:"live"` // just now, not kept from before
}

func (c *Cache) PutGallery(phone int64, g Gallery) {
	b, err := json.Marshal(g)
	if err != nil || os.MkdirAll(c.of(phone), 0o700) != nil {
		return
	}
	name := filepath.Join(c.of(phone), "gallery.json")
	if os.WriteFile(name+".new", b, 0o600) == nil {
		os.Rename(name+".new", name)
	}
	c.Trim(phone)
}

func (c *Cache) Gallery(phone int64) (g Gallery, ok bool) {
	b, err := os.ReadFile(filepath.Join(c.of(phone), "gallery.json"))
	if err != nil || json.Unmarshal(b, &g) != nil || g.Items == nil {
		return g, false
	}
	g.Live = false
	return g, true
}

func (c *Cache) Forget(phone int64) {
	if c.dir != "" && phone > 0 {
		os.RemoveAll(c.of(phone))
	}
}

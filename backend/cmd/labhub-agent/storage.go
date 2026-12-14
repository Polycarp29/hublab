//go:build linux

package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"labhub/internal/proto"
)

// Making room: what can be cleared without losing anyone's work, and what
// takes up the rest. Both can take a while, so they go on in the background
// and the hub asks again until they are ready.

const (
	worthIt    = 20 << 20 // smaller leftovers aren't listed
	freshFor   = 5 * time.Minute
	bigFile    = 100 << 20
	journalMax = 200 << 20
)

// leftover is something that can be cleared.
type leftover struct {
	id, label, what string
	root            bool // needs root's help
	dir             string
	size            func() int64
	clear           func() error // nil = empty dir
}

// ---- sizes ----

// measure adds up what a folder takes on disk, without leaving its filesystem.
func measure(ctx context.Context, dir string, each func(path string, size int64, d fs.DirEntry)) (total int64) {
	var top syscall.Stat_t
	if syscall.Lstat(dir, &top) != nil {
		return 0
	}
	seen := map[uint64]bool{} // files with several names count once
	filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return nil // may not be read; leave it out
		}
		var st syscall.Stat_t
		if syscall.Lstat(path, &st) != nil {
			return nil
		}
		if st.Dev != top.Dev {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if st.Nlink > 1 && !d.IsDir() {
			if seen[st.Ino] {
				return nil
			}
			seen[st.Ino] = true
		}
		size := st.Blocks * 512
		total += size
		if each != nil {
			each(path, size, d)
		}
		return nil
	})
	return total
}

func dirSize(dir string) int64 { return measure(context.Background(), dir, nil) }

// emptyDir removes what is in a folder. It can't be led out of it by a link.
func emptyDir(dir string) error {
	fi, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !fi.IsDir() { // a link, for one
		return errors.New("that isn't a folder")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	f, err := root.Open(".")
	if err != nil {
		return err
	}
	entries, err := f.ReadDir(-1)
	f.Close()
	dev := fi.Sys().(*syscall.Stat_t).Dev
	for _, e := range entries {
		if i, ierr := e.Info(); ierr == nil && i.IsDir() && i.Sys().(*syscall.Stat_t).Dev != dev {
			continue // another disk is mounted there
		}
		if rerr := root.RemoveAll(e.Name()); rerr != nil {
			err = rerr // in use, or someone else's; go on with the others
		}
	}
	return err
}

// ---- what can be cleared ----

// These in ~/.cache aren't just copies, or are in use all the time.
var keepCaches = []string{"tracker3", "gvfs", "gvfsd", "ibus", "dconf", "doc", "keyring", "labhub", "gnome-software", "flatpak"}

var cacheName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._@+-]{0,100}$`)

func leftovers() []leftover {
	var out []leftover
	if home, err := os.UserHomeDir(); err == nil && home != "/" {
		in := func(p ...string) string { return filepath.Join(append([]string{home}, p...)...) }
		add := func(id, label, what, dir string) {
			out = append(out, leftover{id: id, label: label, what: what, dir: dir, size: func() int64 { return dirSize(dir) }})
		}
		add("gradle", "Gradle downloads", "Android and Java builds fetch these again. The next build is slower. Let running builds finish first.", in(".gradle", "caches"))
		add("npm", "npm downloads", "Fetched again when needed.", in(".npm", "_cacache"))
		add("pub", "Flutter and Dart downloads", "Fetched again with “pub get”.", in(".pub-cache", "hosted"))
		add("cargo", "Rust downloads", "Fetched again when needed.", in(".cargo", "registry", "cache"))
		entries, _ := os.ReadDir(in(".cache"))
		for _, e := range entries {
			n := e.Name()
			if !e.IsDir() || !cacheName.MatchString(n) || slices.Contains(keepCaches, n) {
				continue
			}
			what := "Temporary copies that it makes again."
			if n == "ms-playwright" {
				what = "Browsers for automatic tests. Downloaded again with “playwright install”."
			}
			add("cache:"+n, "Cache of "+n, what, in(".cache", n))
		}
		trash := in(".local", "share", "Trash")
		out = append(out, leftover{id: "trash", label: "Trash", what: "Files you deleted on this computer. They can't be got back after this.",
			size: func() int64 { return dirSize(trash) },
			clear: func() error {
				err := emptyDir(filepath.Join(trash, "files"))
				return errors.Join(err, emptyDir(filepath.Join(trash, "info")))
			}})
	}
	if engine() != "" {
		out = append(out,
			leftover{id: "docker-build", label: "Docker build leftovers", what: "Makes the next image builds slower. Containers, images and their data are not touched.",
				size: func() int64 { return dockerReclaimable("Build Cache") }, clear: func() error { _, err := runEngine(10*time.Minute, "builder", "prune", "-f"); return err }},
			leftover{id: "docker-old", label: "Replaced Docker images", what: "Old versions without a name that no container uses.",
				size: dockerDangling, clear: func() error { _, err := runEngine(10*time.Minute, "image", "prune", "-f"); return err }})
	}
	sys := func(id, label, what string, size func() int64) {
		out = append(out, leftover{id: id, label: label, what: what, root: true, size: size, clear: func() error {
			if os.Getuid() == 0 {
				return cleanSystem(id)
			}
			_, err := helper(5*time.Minute, "clean", id)
			return err
		}})
	}
	sys("journal", "Old system logs", "Keeps the newest 200 MB.", func() int64 { return max(0, dirSize("/var/log/journal")-journalMax) })
	sys("apt", "Downloaded system packages", "Already installed.", func() int64 { return dirSize("/var/cache/apt/archives") })
	sys("snaps", "Old versions of snap apps", "The versions in use stay.", func() int64 {
		var n int64
		for _, s := range oldSnaps() {
			if fi, err := os.Stat("/var/lib/snapd/snaps/" + s[0] + "_" + s[1] + ".snap"); err == nil {
				n += fi.Size()
			}
		}
		return n
	})
	return out
}

var number = regexp.MustCompile(`([0-9.]+)\s*([kKMGT]?)i?B`)

func parseSize(s string) int64 {
	m := number.FindStringSubmatch(s)
	if m == nil {
		return 0
	}
	f, _ := strconv.ParseFloat(m[1], 64)
	return int64(f * map[string]float64{"": 1, "k": 1e3, "K": 1e3, "M": 1e6, "G": 1e9, "T": 1e12}[m[2]])
}

func dockerReclaimable(kind string) int64 {
	out, err := runEngine(60*time.Second, "system", "df", "--format", "{{json .}}")
	if err != nil {
		return 0
	}
	for line := range strings.Lines(out) {
		var r struct{ Type, Reclaimable string }
		if json.Unmarshal([]byte(line), &r) == nil && r.Type == kind {
			return parseSize(r.Reclaimable)
		}
	}
	return 0
}

func dockerDangling() int64 {
	out, err := runEngine(60*time.Second, "images", "-f", "dangling=true", "--format", "{{.Size}}")
	if err != nil {
		return 0
	}
	var n int64
	for line := range strings.Lines(out) {
		n += parseSize(line)
	}
	return n
}

// oldSnaps lists name and revision of versions that have been replaced.
func oldSnaps() (out [][2]string) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "snap", "list", "--all")
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	b, _ := cmd.Output()
	for line := range strings.Lines(string(b)) {
		f := strings.Fields(line)
		if len(f) >= 6 && strings.Contains(f[len(f)-1], "disabled") && regexp.MustCompile(`^[a-z0-9-]+$`).MatchString(f[0]) && regexp.MustCompile(`^x?[0-9]+$`).MatchString(f[2]) {
			out = append(out, [2]string{f[0], f[2]})
		}
	}
	return out
}

// cleanSystem is run as root.
func cleanSystem(id string) error {
	run := func(name string, args ...string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
		defer cancel()
		if out, err := exec.CommandContext(ctx, name, args...).CombinedOutput(); err != nil {
			return fmt.Errorf("%s: %s", name, cmp.Or(strings.TrimSpace(string(out)), err.Error()))
		}
		return nil
	}
	switch id {
	case "journal":
		return run("journalctl", "--rotate", "--vacuum-size="+strconv.Itoa(journalMax))
	case "apt":
		return run("apt-get", "clean")
	case "snaps":
		var err error
		for _, s := range oldSnaps() {
			err = errors.Join(err, run("snap", "remove", s[0], "--revision="+s[1]))
		}
		return err
	}
	return errors.New("not something labhub can do")
}

// ---- the report ----

var storage struct {
	sync.Mutex
	at     time.Time
	busy   bool
	items  []proto.Leftover
	clears string // what is being cleared
	note   string // how the last clearing went
	bad    bool
}

func lookForLeftovers() {
	found := []proto.Leftover{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	all := control().All
	slots := make(chan struct{}, 3)
	for _, l := range leftovers() {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			if n := l.size(); n >= worthIt {
				mu.Lock()
				found = append(found, proto.Leftover{ID: l.id, Label: l.label, What: l.what, Size: n, Locked: l.root && !all, Personal: l.id == "trash"})
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	slices.SortFunc(found, func(a, b proto.Leftover) int { return cmp.Or(cmp.Compare(b.Size, a.Size), cmp.Compare(a.ID, b.ID)) })
	s := &storage
	s.Lock()
	s.items, s.at, s.busy = found, time.Now(), false
	s.Unlock()
}

func storageReport(again bool) *proto.Storage {
	s := &storage
	s.Lock()
	defer s.Unlock()
	if !s.busy && s.clears == "" && (again || time.Since(s.at) > freshFor) {
		s.busy = true
		go lookForLeftovers()
	}
	home, _ := os.UserHomeDir()
	return &proto.Storage{Ready: !s.at.IsZero(), Busy: s.busy, Clearing: s.clears, Note: s.note, Failed: s.bad, Items: slices.Clone(s.items), Disks: disks(), Home: home, Control: control()}
}

// clearLeftover starts clearing one; storageReport tells how it goes.
func clearLeftover(id string) error {
	all := leftovers()
	i := slices.IndexFunc(all, func(l leftover) bool { return l.id == id })
	if i < 0 {
		return errors.New("that is no longer there")
	}
	l := all[i]
	if l.root && !control().All {
		return errNotMine
	}
	s := &storage
	s.Lock()
	defer s.Unlock()
	if s.clears != "" {
		return errors.New("something else is being cleared; wait for it to finish")
	}
	s.clears, s.note, s.bad = id, "", false
	go func() {
		before := l.size()
		var err error
		if l.clear != nil {
			err = l.clear()
		} else {
			err = emptyDir(l.dir)
		}
		freed := max(0, before-l.size())
		note := fmt.Sprintf("%s: freed %s", l.label, inWords(freed))
		if err != nil {
			log.Printf("clearing %s: %v", id, err)
			note = fmt.Sprintf("%s: freed %s, but some of it couldn't be cleared", l.label, inWords(freed))
		}
		s.Lock()
		s.clears, s.note, s.bad, s.busy = "", note, err != nil, true
		s.Unlock()
		lookForLeftovers()
	}()
	return nil
}

func inWords(n int64) string {
	if n >= 1<<30 {
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	}
	return fmt.Sprintf("%d MB", n>>20)
}

// ---- what takes the space ----

var scans struct {
	sync.Mutex
	path   string
	done   *proto.Usage
	at     time.Time
	count  int64
	cancel context.CancelFunc
}

// usage sizes up what is in a folder.
func usage(path string, again bool) (*proto.Usage, error) {
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() {
		return nil, syscall.ENOTDIR
	}
	s := &scans
	s.Lock()
	defer s.Unlock()
	if s.path == path && !(again && s.done != nil) && (s.done == nil || time.Since(s.at) < freshFor) {
		if s.done != nil {
			return s.done, nil
		}
		return &proto.Usage{Path: path, Seen: s.count}, nil
	}
	if s.cancel != nil {
		s.cancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	s.path, s.done, s.count, s.cancel = path, nil, 0, cancel
	go func() {
		defer cancel()
		u := scan(ctx, path, func(n int64) {
			s.Lock()
			if s.path == path {
				s.count = n
			}
			s.Unlock()
		})
		s.Lock()
		defer s.Unlock()
		if ctx.Err() == context.Canceled && s.path != path {
			return // someone looked elsewhere
		}
		if s.path == path {
			s.done, s.at = u, time.Now()
		}
	}()
	return &proto.Usage{Path: path}, nil
}

func scan(ctx context.Context, path string, progress func(int64)) *proto.Usage {
	u := &proto.Usage{Path: path, Ready: true, Entries: []proto.UsageEntry{}, Big: []proto.UsageEntry{}}
	sizes := map[string]int64{}
	dirs := map[string]bool{}
	var n int64
	prefix := strings.TrimSuffix(path, "/") + "/"
	u.Total = measure(ctx, path, func(p string, size int64, d fs.DirEntry) {
		if n++; n%5000 == 0 {
			progress(n)
		}
		if p == path {
			return
		}
		rel := strings.TrimPrefix(p, prefix)
		first, _, deeper := strings.Cut(rel, "/")
		sizes[first] += size
		if deeper || d.IsDir() {
			dirs[first] = true
		}
		if size >= bigFile && d.Type().IsRegular() {
			u.Big = append(u.Big, proto.UsageEntry{Name: p, Size: size})
		}
	})
	u.Partial = ctx.Err() != nil
	for name, size := range sizes {
		u.Entries = append(u.Entries, proto.UsageEntry{Name: name, Size: size, Dir: dirs[name]})
	}
	bySize := func(a, b proto.UsageEntry) int {
		return cmp.Or(cmp.Compare(b.Size, a.Size), cmp.Compare(a.Name, b.Name))
	}
	slices.SortFunc(u.Entries, bySize)
	slices.SortFunc(u.Big, bySize)
	u.Entries, u.Big = u.Entries[:min(len(u.Entries), 60)], u.Big[:min(len(u.Big), 25)]
	return u
}

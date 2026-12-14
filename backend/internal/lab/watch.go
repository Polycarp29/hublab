package lab

import (
	"cmp"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Threat is something found on a phone. Level is bad, warn or info.
type Threat struct {
	Key   string `json:"key"`
	Level string `json:"level"`
	Title string `json:"title"`
	Text  string `json:"text"`
	App   string `json:"app,omitempty"`
	File  string `json:"file,omitempty"`
	At    int64  `json:"at"`
}

type Conn struct {
	To    string `json:"to"`
	Port  int    `json:"port"`
	Open  bool   `json:"open"` // now
	Bad   bool   `json:"bad"`
	Note  string `json:"note,omitempty"`
	First int64  `json:"first"`
	Last  int64  `json:"last"`
}

type App struct {
	ID     string  `json:"id"`
	UID    int     `json:"uid"`
	Added  bool    `json:"added"` // not part of the phone
	Shop   bool    `json:"shop"`  // from an app store
	CPU    float64 `json:"cpu"`   // percent of the whole phone
	Mem    uint64  `json:"mem"`
	Rx     int64   `json:"rx"` // since the phone started; -1 = not known
	Tx     int64   `json:"tx"`
	RxRate float64 `json:"rx_rate"`
	TxRate float64 `json:"tx_rate"`
	Procs  int     `json:"procs"`
	Conns  []Conn  `json:"conns"`
}

type Proc struct {
	PID  int     `json:"pid"`
	Name string  `json:"name"`
	User string  `json:"user"`
	App  string  `json:"app,omitempty"`
	CPU  float64 `json:"cpu"`
	Mem  uint64  `json:"mem"`
}

type Live struct {
	At       int64     `json:"at"`
	Model    string    `json:"model"`
	Android  string    `json:"android"`
	Patch    string    `json:"patch"`
	CPU      float64   `json:"cpu"`
	MemTotal uint64    `json:"mem_total"`
	MemFree  uint64    `json:"mem_free"`
	DiskSize uint64    `json:"disk_size"`
	DiskFree uint64    `json:"disk_free"`
	Battery  int       `json:"battery"` // -1 = not known
	RxRate   float64   `json:"rx_rate"`
	TxRate   float64   `json:"tx_rate"`
	Front    string    `json:"front"` // the app on the screen
	Apps     []App     `json:"apps"`
	Procs    []Proc    `json:"procs"`
	Threats  []Threat  `json:"threats"`
	Scan     Scan      `json:"scan"`
	Lists    ListState `json:"lists"`
}

type pkg struct {
	id, from string
	uid      int
	added    bool
}

type device struct {
	serial string

	sampling sync.Mutex // one at a time
	mu       sync.Mutex
	at       time.Time
	live     *Live
	pkgAt    time.Time
	pkgs     map[int][]pkg
	about    [3]string
	ticks    map[string]uint64 // by pid and start
	total    uint64
	bytes    map[int][2]int64
	conns    map[int]map[string]*Conn
	threats  map[string]Threat
	scan     Scan
	stop     context.CancelFunc
}

func (l *Lab) device(serial string) *device {
	l.mu.Lock()
	defer l.mu.Unlock()
	d := l.devices[serial]
	if d == nil {
		d = &device{serial: serial, conns: map[int]map[string]*Conn{}, threats: map[string]Threat{}}
		l.devices[serial] = d
	}
	return d
}

func (d *device) found(t Threat) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, ok := d.threats[t.Key]; !ok && len(d.threats) < 300 {
		t.At = time.Now().Unix()
		d.threats[t.Key] = t
	}
}

// forget drops what was found about an app that is gone.
func (d *device) forget(app string) {
	d.sampling.Lock()
	d.pkgAt = time.Time{}
	d.sampling.Unlock()
	d.mu.Lock()
	defer d.mu.Unlock()
	for k, t := range d.threats {
		if t.App == app {
			delete(d.threats, k)
		}
	}
}

// Dismiss takes something off the list that the owner is sure of.
func (l *Lab) Dismiss(serial, key string) { l.device(serial).drop(key) }

func (d *device) drop(key string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if t, ok := d.threats[key]; ok {
		t.Level = "" // so that it isn't found again
		d.threats[key] = t
	}
}

// Problems is what the owner should get an alert about.
func (l *Lab) Problems() []Threat {
	l.mu.Lock()
	all := make([]*device, 0, len(l.devices))
	for _, d := range l.devices {
		all = append(all, d)
	}
	l.mu.Unlock()
	var out []Threat
	for _, d := range all {
		d.mu.Lock()
		for _, t := range d.threats {
			if t.Level == "bad" {
				t.Key = d.serial + " " + t.Key
				out = append(out, t)
			}
		}
		d.mu.Unlock()
	}
	return out
}

// shops are app stores, and what phones' makers install with.
var shops = []string{"com.android.vending", "com.google.android.feedback", "com.sec.android.app.samsungapps", "com.amazon.venezia", "com.xiaomi.mipicks", "com.xiaomi.market", "com.huawei.appmarket", "com.transsnet.store", "com.heytap.market", "com.oppo.market", "com.vivo.appstore", "com.hihonor.appmarket", "org.fdroid.fdroid"}

const sampleScript = `echo @about; getprop ro.product.model; getprop ro.build.version.release; getprop ro.build.version.security_patch
echo @stat; head -1 /proc/stat; cat /proc/[0-9]*/stat 2>/dev/null
echo @ps; ps -A -o PID,UID,USER,RSS,NAME
echo @tcp; cat /proc/net/tcp /proc/net/tcp6 2>/dev/null
echo @net; dumpsys netstats 2>/dev/null | sed -n '/mAppUidStatsMap:$/,/:$/p'
echo @mem; grep -E '^(MemTotal|MemAvailable)' /proc/meminfo
echo @disk; df -k /data | tail -1
echo @battery; dumpsys battery | grep ' level:'
echo @front; dumpsys activity activities 2>/dev/null | grep -m1 -E 'ResumedActivity'`

// Live measures a phone, or returns the last measurement if that is fresh.
func (l *Lab) Live(ctx context.Context, serial string) (*Live, error) {
	if err := l.ready(ctx, serial); err != nil {
		return nil, err
	}
	l.lists.freshen()
	d := l.device(serial)
	d.sampling.Lock()
	defer d.sampling.Unlock()
	if d.live == nil || time.Since(d.at) > 3*time.Second {
		if d.pkgs == nil || time.Since(d.pkgAt) > time.Minute {
			if err := l.packages(ctx, d); err != nil {
				return nil, err
			}
		}
		text, err := l.shell(ctx, serial, 30*time.Second, sampleScript)
		if err != nil && text == "" {
			return nil, err
		}
		l.take(d, text, time.Now())
	}
	out := *d.live
	out.Lists = l.lists.state()
	d.mu.Lock()
	defer d.mu.Unlock()
	out.Scan = d.scan
	out.Threats = []Threat{}
	for _, t := range d.threats {
		if t.Level != "" {
			out.Threats = append(out.Threats, t)
		}
	}
	rank := map[string]int{"bad": 0, "warn": 1, "info": 2}
	slices.SortFunc(out.Threats, func(a, b Threat) int {
		return cmp.Or(rank[a.Level]-rank[b.Level], cmp.Compare(a.Title, b.Title))
	})
	return &out, nil
}

// packages finds out which app each user number stands for.
func (l *Lab) packages(ctx context.Context, d *device) error {
	text, err := l.shell(ctx, d.serial, time.Minute, "pm list packages -U -i; echo @; pm list packages -3")
	if err != nil {
		return err
	}
	all, added, _ := strings.Cut(text, "@\n")
	theirs := map[string]bool{}
	for _, s := range strings.Fields(added) {
		theirs[strings.TrimPrefix(s, "package:")] = true
	}
	pkgs := map[int][]pkg{}
	for line := range strings.Lines(all) {
		var p pkg
		for _, f := range strings.Fields(line) {
			k, v, _ := strings.Cut(f, ":")
			switch {
			case k == "package":
				p.id = v
			case k == "uid":
				p.uid, _ = strconv.Atoi(strings.Split(v, ",")[0])
			case strings.HasPrefix(f, "installer="):
				p.from = strings.TrimPrefix(f, "installer=")
			}
		}
		if p.id == "" || p.uid == 0 {
			continue
		}
		p.added = theirs[p.id]
		pkgs[p.uid] = append(pkgs[p.uid], p)
		if who := l.lists.badPackage(p.id); who != "" {
			d.found(Threat{Key: "app:" + p.id + ":known", Level: "bad", App: p.id, Title: p.id + " is a known spying app", Text: fmt.Sprintf("It has the same id as %s, which watches people secretly. Uninstall it. If someone else may have put it there, get advice first: they could notice.", who)})
		}
	}
	d.pkgs, d.pkgAt = pkgs, time.Now()
	return nil
}

// appOf is which app a user number stands for.
func (d *device) appOf(uid int) (id string, added, shop bool) {
	list := d.pkgs[uid]
	if len(list) == 0 {
		list = d.pkgs[uid%100000] // another person's copy
	}
	switch {
	case len(list) == 0:
		return "", false, false
	case uid%100000 < 10000: // the phone's own, under one number
		return "Android", false, true
	}
	p := list[0]
	return p.id, p.added, !p.added || slices.Contains(shops, p.from)
}

func (l *Lab) take(d *device, text string, now time.Time) {
	part := map[string][]string{}
	name := ""
	for line := range strings.Lines(text) {
		line = strings.TrimRight(line, "\r\n")
		if s, ok := strings.CutPrefix(line, "@"); ok && !strings.Contains(s, " ") {
			name = s
			continue
		}
		part[name] = append(part[name], line)
	}
	secs := now.Sub(d.at).Seconds()
	first := d.live == nil || secs > 120
	v := &Live{At: now.Unix(), Battery: -1, Apps: []App{}, Procs: []Proc{}}
	if a := part["about"]; len(a) >= 3 {
		v.Model, v.Android, v.Patch = a[0], a[1], a[2]
	}

	// CPU: what each process used since last time, out of what the phone had.
	ticks := map[string]uint64{}
	used := map[int]uint64{}
	var total, idle uint64
	for i, line := range part["stat"] {
		if i == 0 && strings.HasPrefix(line, "cpu") {
			for j, s := range strings.Fields(line)[1:] {
				n, _ := strconv.ParseUint(s, 10, 64)
				if j < 8 {
					total += n
				}
				if j == 3 || j == 4 {
					idle += n
				}
			}
			continue
		}
		a, b := strings.IndexByte(line, '('), strings.LastIndexByte(line, ')')
		if a < 1 || b < a {
			continue
		}
		pid, _ := strconv.Atoi(strings.TrimSpace(line[:a]))
		f := strings.Fields(line[b+1:])
		if len(f) < 20 {
			continue
		}
		ut, _ := strconv.ParseUint(f[11], 10, 64)
		st, _ := strconv.ParseUint(f[12], 10, 64)
		key := fmt.Sprint(pid, " ", f[19])
		ticks[key] = ut + st
		if old, ok := d.ticks[key]; ok && !first && ut+st >= old {
			used[pid] = ut + st - old
		}
	}
	span := float64(total - min(total, d.total))
	share := func(n uint64) float64 {
		if first || span <= 0 {
			return 0
		}
		return min(100, float64(int(1000*float64(n)/span))/10)
	}
	if oldIdle := d.ticks["idle"]; !first && span > 0 && idle >= oldIdle {
		v.CPU = max(0, 100-100*float64(idle-oldIdle)/span)
	}
	ticks["idle"] = idle
	d.ticks, d.total = ticks, total

	apps := map[int]*App{}
	app := func(uid int) *App {
		a := apps[uid]
		if a == nil {
			id, added, shop := d.appOf(uid)
			if id == "" {
				return nil
			}
			if id == "Android" { // all of the phone's own as one
				uid = 1000
				if a = apps[uid]; a != nil {
					return a
				}
			}
			a = &App{ID: id, UID: uid, Added: added, Shop: shop, Rx: -1, Tx: -1, Conns: []Conn{}}
			apps[uid] = a
		}
		return a
	}
	for i, line := range part["ps"] {
		f := strings.Fields(line)
		if i == 0 || len(f) < 5 {
			continue
		}
		pid, _ := strconv.Atoi(f[0])
		uid, _ := strconv.Atoi(f[1])
		rss, _ := strconv.ParseUint(f[3], 10, 64)
		if rss == 0 {
			continue // part of the kernel
		}
		p := Proc{PID: pid, Name: strings.Join(f[4:], " "), User: f[2], CPU: share(used[pid]), Mem: rss << 10}
		if a := app(uid); a != nil {
			p.App = a.ID
			a.Procs++
			a.Mem += p.Mem
			a.CPU += p.CPU
		}
		v.Procs = append(v.Procs, p)
	}

	bytes := map[int][2]int64{}
	for _, line := range part["net"] {
		f := strings.Fields(line)
		if len(f) != 5 {
			continue
		}
		uid, err := strconv.Atoi(f[0])
		rx, err2 := strconv.ParseInt(f[1], 10, 64)
		tx, err3 := strconv.ParseInt(f[3], 10, 64)
		if errors.Join(err, err2, err3) != nil {
			continue
		}
		bytes[uid] = [2]int64{rx, tx}
		rate := func(now, old int64, known bool) float64 {
			if first || !known || now < old || secs <= 0 {
				return 0
			}
			return float64(now-old) / secs
		}
		old, known := d.bytes[uid]
		r, t := rate(rx, old[0], known), rate(tx, old[1], known)
		v.RxRate, v.TxRate = v.RxRate+r, v.TxRate+t
		if a := app(uid); a != nil {
			a.Rx, a.Tx = max(a.Rx, 0)+rx, max(a.Tx, 0)+tx
			a.RxRate, a.TxRate = a.RxRate+r, a.TxRate+t
		}
	}
	d.bytes = bytes

	l.connections(d, part["tcp"], now)
	for uid, list := range d.conns {
		a := app(uid)
		for k, c := range list {
			if now.Unix()-c.Last > 600 && !c.Bad {
				delete(list, k)
			} else if a != nil {
				a.Conns = append(a.Conns, *c)
			}
		}
	}

	for _, a := range apps {
		slices.SortFunc(a.Conns, func(x, y Conn) int { return cmp.Or(cmp.Compare(y.Last, x.Last), cmp.Compare(x.To, y.To)) })
		a.Conns = a.Conns[:min(len(a.Conns), 40)]
		a.CPU = float64(int(a.CPU*10)) / 10
		if a.Procs > 0 || a.Added || len(a.Conns) > 0 {
			v.Apps = append(v.Apps, *a)
		}
	}
	for uid, list := range d.pkgs { // those that aren't running, too
		for _, p := range list {
			if p.added && apps[uid] == nil {
				v.Apps = append(v.Apps, App{ID: p.id, UID: uid, Added: true, Shop: slices.Contains(shops, p.from), Rx: -1, Tx: -1, Conns: []Conn{}})
			}
		}
	}
	slices.SortFunc(v.Apps, func(x, y App) int {
		return cmp.Or(cmp.Compare(y.CPU, x.CPU), cmp.Compare(y.Mem, x.Mem), cmp.Compare(x.ID, y.ID))
	})
	slices.SortFunc(v.Procs, func(x, y Proc) int { return cmp.Or(cmp.Compare(y.CPU, x.CPU), cmp.Compare(y.Mem, x.Mem)) })

	for _, line := range part["mem"] {
		f := strings.Fields(line)
		n, _ := strconv.ParseUint(f[1], 10, 64)
		if strings.HasPrefix(line, "MemTotal") {
			v.MemTotal = n << 10
		} else {
			v.MemFree = n << 10
		}
	}
	if p := part["disk"]; len(p) > 0 {
		if f := strings.Fields(p[0]); len(f) >= 4 {
			size, _ := strconv.ParseUint(f[1], 10, 64)
			free, _ := strconv.ParseUint(f[3], 10, 64)
			v.DiskSize, v.DiskFree = size<<10, free<<10
		}
	}
	if p := part["battery"]; len(p) > 0 {
		if _, s, ok := strings.Cut(p[0], "level:"); ok {
			if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
				v.Battery = n
			}
		}
	}
	if p := part["front"]; len(p) > 0 {
		for _, f := range strings.Fields(p[0]) {
			if id, _, ok := strings.Cut(f, "/"); ok && appID.MatchString(id) {
				v.Front = id
				break
			}
		}
	}
	d.live, d.at = v, now
}

// connections reads the kernel's table of them.
func (l *Lab) connections(d *device, lines []string, now time.Time) {
	for _, m := range d.conns {
		for _, c := range m {
			c.Open = false
		}
	}
	for _, line := range lines {
		f := strings.Fields(line)
		if len(f) < 10 || f[0] == "sl" {
			continue
		}
		if f[3] != "01" && f[3] != "02" { // connected, or trying to be
			continue
		}
		at, ok := kernelAddr(f[2])
		uid, err := strconv.Atoi(f[7])
		if !ok || err != nil || at.Addr().IsLoopback() || at.Addr().IsUnspecified() {
			continue
		}
		m := d.conns[uid]
		if m == nil {
			m = map[string]*Conn{}
			d.conns[uid] = m
		}
		c := m[at.String()]
		if c == nil {
			if len(m) >= 300 {
				continue
			}
			c = &Conn{To: at.Addr().String(), Port: int(at.Port()), First: now.Unix()}
			c.Bad = l.lists.badAddr(at.Addr())
			switch {
			case c.Bad:
				c.Note = "known to be used by criminals"
			case at.Addr().IsPrivate() || at.Addr().IsLinkLocalUnicast():
				c.Note = "on your own network"
			case c.Port == 80:
				c.Note = "not encrypted"
			case slices.Contains([]int{21, 23, 25, 4444, 5555, 6667, 1337, 31337}, c.Port):
				c.Note = "unusual for an app"
			}
			m[at.String()] = c
		}
		c.Open, c.Last = true, now.Unix()
		if !c.Bad && c.Note != "unusual for an app" {
			continue
		}
		id, _, _ := d.appOf(uid)
		id = cmp.Or(id, fmt.Sprintf("Something (user %d)", uid))
		if c.Bad {
			d.found(Threat{Key: fmt.Sprintf("net:%d:%s", uid, c.To), Level: "bad", App: id, Title: id + " is talking to a dangerous address", Text: fmt.Sprintf("It connected to %s, port %d, which is on a list of computers that criminals use. Stop the app and find out why.", c.To, c.Port)})
		} else {
			d.found(Threat{Key: fmt.Sprintf("net:%d:%s", uid, at), Level: "warn", App: id, Title: id + " makes an unusual connection", Text: fmt.Sprintf("It connected to %s, port %d. Apps rarely need that one, but break-in tools use it.", c.To, c.Port)})
		}
	}
}

// kernelAddr reads an address the way Linux writes it: 32-bit words in the (little-endian) machine's order.
func kernelAddr(s string) (netip.AddrPort, bool) {
	a, p, ok := strings.Cut(s, ":")
	b, err := hex.DecodeString(a)
	port, err2 := strconv.ParseUint(p, 16, 16)
	if !ok || err != nil || err2 != nil || len(b) != 4 && len(b) != 16 {
		return netip.AddrPort{}, false
	}
	for i := 0; i < len(b); i += 4 {
		b[i], b[i+1], b[i+2], b[i+3] = b[i+3], b[i+2], b[i+1], b[i]
	}
	ip, _ := netip.AddrFromSlice(b)
	return netip.AddrPortFrom(ip.Unmap(), uint16(port)), true
}

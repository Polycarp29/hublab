package lab

import (
	"archive/zip"
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Scan is a search for bad files and apps.
type Scan struct {
	Running bool   `json:"running"`
	Doing   string `json:"doing"`
	Files   int    `json:"files"` // looked at
	Apps    int    `json:"apps"`
	At      int64  `json:"at"` // when the last one ended; 0 = never
	Error   string `json:"error"`
}

// StartScan looks through the phone's shared storage and the apps that were added to it.
func (l *Lab) StartScan(ctx context.Context, serial string) error {
	if err := l.ready(ctx, serial); err != nil {
		return err
	}
	l.lists.freshen()
	d := l.device(serial)
	d.mu.Lock()
	if d.scan.Running {
		d.mu.Unlock()
		return errors.New("it is already looking")
	}
	d.scan = Scan{Running: true, Doing: "Starting"}
	run, cancel := context.WithTimeout(context.Background(), time.Hour)
	d.stop = cancel
	// What was found before is looked at afresh; what was dismissed stays so.
	for k, t := range d.threats {
		if t.Level != "" && (strings.HasPrefix(k, "file:") || strings.HasPrefix(k, "app:")) {
			delete(d.threats, k)
		}
	}
	d.mu.Unlock()
	go func() {
		defer cancel()
		err := l.scanFiles(run, d) // the quick part
		if err == nil {
			err = l.scanApps(run, d)
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		d.scan.Running, d.scan.Doing, d.scan.At = false, "", time.Now().Unix()
		if err != nil {
			d.scan.Error = err.Error()
			if errors.Is(run.Err(), context.Canceled) {
				d.scan.Error = "stopped before the end"
			}
		}
	}()
	return nil
}

func (l *Lab) StopScan(serial string) {
	d := l.device(serial)
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.scan.Running && d.stop != nil {
		d.stop()
	}
}

func (d *device) progress(f func(s *Scan)) {
	d.mu.Lock()
	defer d.mu.Unlock()
	f(&d.scan)
}

// ---- files ----

// Files that shouldn't be programs.
var innocent = []string{".jpg", ".jpeg", ".png", ".gif", ".webp", ".mp3", ".mp4", ".pdf", ".txt", ".doc", ".docx", ".xls", ".xlsx", ".csv"}

var doubled = regexp.MustCompile(`(?i)\.(jpe?g|png|gif|pdf|docx?|xlsx?|txt|mp[34])\.(apk|exe|scr|js|vbs|bat|cmd|jar|sh)$`)

func (l *Lab) scanFiles(ctx context.Context, d *device) error {
	d.progress(func(s *Scan) { s.Doing = "Looking at files" })
	pr, pw := io.Pipe()
	go func() {
		pw.CloseWithError(l.run(ctx, time.Hour, nil, pw, "-s", d.serial, "shell", "-T", "find /sdcard/ -type f -size -204800k -print0 2>/dev/null | xargs -0 -n 40 sha256sum 2>/dev/null; true"))
	}()
	sc := bufio.NewScanner(pr)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		hash, name, ok := strings.Cut(sc.Text(), "  ")
		if !ok || len(hash) != 64 {
			continue
		}
		d.progress(func(s *Scan) { s.Files++ })
		l.judgeFile(d, name, hash)
	}
	if err := sc.Err(); err != nil {
		return err
	}
	// Programs dressed up as pictures or documents.
	d.progress(func(s *Scan) { s.Doing = "Looking for files in disguise" })
	var tests []string
	for _, x := range innocent {
		tests = append(tests, "-iname '*"+x+"'")
	}
	pr, pw = io.Pipe()
	go func() {
		pw.CloseWithError(l.run(ctx, time.Hour, nil, pw, "-s", d.serial, "shell", "-T", `find /sdcard/ -type f \( `+strings.Join(tests, " -o ")+` \) -exec file {} + 2>/dev/null; true`))
	}()
	sc = bufio.NewScanner(pr)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		if i := strings.LastIndex(sc.Text(), ": "); i > 0 {
			judgeKind(d, sc.Text()[:i], strings.TrimSpace(sc.Text()[i+2:]))
		}
	}
	return sc.Err()
}

func (l *Lab) judgeFile(d *device, name, hash string) {
	name = strings.Replace(name, "/sdcard//", "/sdcard/", 1)
	base := path.Base(name)
	switch {
	case l.lists.badHash(hash) != "":
		d.found(Threat{Key: "file:" + name, Level: "bad", File: name, Title: base + " is a known harmful file", Text: "It is " + l.lists.badHash(hash) + ". Delete it, and don't open it."})
	case doubled.MatchString(base):
		d.found(Threat{Key: "file:" + name, Level: "bad", File: name, Title: base + " pretends to be something else", Text: "Its name looks like a picture or document, but it is a program. That is a common trick. Delete it unless you made it."})
	case strings.EqualFold(path.Ext(base), ".apk"):
		d.found(Threat{Key: "file:" + name, Level: "info", File: name, Title: base + " is an app waiting to be installed", Text: "Delete it if you don't know where it came from."})
	case slices.Contains([]string{".exe", ".scr", ".vbs", ".bat", ".cmd", ".js", ".hta", ".lnk"}, strings.ToLower(path.Ext(base))):
		d.found(Threat{Key: "file:" + name, Level: "info", File: name, Title: base + " is a program for computers", Text: "It can't harm the phone, but could harm a Windows computer it is copied to."})
	}
}

func judgeKind(d *device, name, kind string) {
	name = strings.Replace(name, "/sdcard//", "/sdcard/", 1)
	k := strings.ToLower(kind)
	for _, p := range []string{"elf ", "dalvik", "dex file", "ms-dos executable", "pe32", "ms executable"} {
		if strings.Contains(k, p) {
			d.found(Threat{Key: "file:" + name, Level: "bad", File: name, Title: path.Base(name) + " pretends to be something else", Text: "Going by its name it is a picture or document, but it is a program. Delete it unless you made it."})
			return
		}
	}
}

// ---- apps ----

var powers = map[string]string{"READ_SMS": "read text messages", "RECEIVE_SMS": "read text messages", "SEND_SMS": "send text messages", "READ_CALL_LOG": "see calls", "RECORD_AUDIO": "use the microphone", "ACCESS_BACKGROUND_LOCATION": "follow where the phone is", "READ_CONTACTS": "read contacts", "CAMERA": "use the camera"}

func (l *Lab) scanApps(ctx context.Context, d *device) error {
	d.sampling.Lock()
	err := l.packages(ctx, d)
	var todo []pkg
	for _, list := range d.pkgs {
		for _, p := range list {
			if p.added {
				todo = append(todo, p)
			}
		}
	}
	d.sampling.Unlock()
	if err != nil {
		return err
	}
	set := func(s string) string {
		t, _ := l.shell(ctx, d.serial, 15*time.Second, s)
		return t
	}
	watchers := set("settings get secure enabled_accessibility_services")
	readers := set("settings get secure enabled_notification_listeners")
	admins := set("dumpsys device_policy | grep -E 'ComponentInfo|admin='")
	slices.SortFunc(todo, func(a, b pkg) int { return strings.Compare(a.id, b.id) })
	for _, p := range todo {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !appID.MatchString(p.id) {
			continue
		}
		d.progress(func(s *Scan) { s.Doing = "Looking at " + p.id })
		can := map[string]bool{}
		for line := range strings.Lines(set("dumpsys package " + p.id + " | grep -E 'granted=true|flags=\\['")) {
			if n, _, ok := strings.Cut(strings.TrimSpace(line), ":"); ok && strings.Contains(line, "granted=true") {
				if w := powers[strings.TrimPrefix(n, "android.permission.")]; w != "" {
					can[w] = true
				}
			}
		}
		strong := false
		if strings.Contains(watchers, p.id+"/") {
			can["see and control the screen"], strong = true, true
		}
		if strings.Contains(admins, p.id+"/") {
			can["manage the phone"], strong = true, true
		}
		if strings.Contains(readers, p.id+"/") {
			can["read notifications"] = true
		}
		var words []string
		for w := range can {
			words = append(words, w)
		}
		slices.Sort(words)
		shop := slices.Contains(shops, p.from)
		if !shop && (strong || len(words) >= 2) {
			level := "warn"
			if strong {
				level = "bad"
			}
			d.found(Threat{Key: "app:" + p.id + ":can", Level: level, App: p.id, Title: p.id + " has a lot of power", Text: "It came from outside an app store and can " + strings.Join(words, ", ") + ". Expected of your own app; suspicious in one you don't know."})
		}

		// The app's own files: are they known to be bad, and what do they talk to?
		var apks []string
		for line := range strings.Lines(set("pm path " + p.id)) {
			if f := strings.TrimPrefix(strings.TrimSpace(line), "package:"); strings.HasPrefix(f, "/data/app/") {
				apks = append(apks, f)
			}
		}
		for _, f := range apks {
			if h := strings.Fields(set("sha256sum " + quote(f))); len(h) > 0 {
				if what := l.lists.badHash(h[0]); what != "" {
					d.found(Threat{Key: "app:" + p.id + ":hash", Level: "bad", App: p.id, Title: p.id + " is known to be harmful", Text: "It is " + what + ". Uninstall it."})
				}
			}
			if !shop { // a store has looked at the others
				if err := l.inside(ctx, d, p.id, f); err != nil && ctx.Err() == nil {
					d.found(Threat{Key: "app:" + p.id + ":read", Level: "info", App: p.id, Title: p.id + " couldn't be read", Text: err.Error()})
				}
			}
		}
		d.progress(func(s *Scan) { s.Apps++ })
	}
	return nil
}

var urlIn = regexp.MustCompile(`(?i)(https?|wss?|ftp)://([a-z0-9][a-z0-9.-]{2,100})`)

// inside fetches an app and reads which addresses are written in it.
func (l *Lab) inside(ctx context.Context, d *device, id, apk string) error {
	tmp, err := os.MkdirTemp("", "labhub-apk-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	local := filepath.Join(tmp, "app.apk")
	if _, err := l.output(ctx, 5*time.Minute, nil, "-s", d.serial, "pull", apk, local); err != nil {
		return err
	}
	plain, bad, err := l.addresses(local)
	if err != nil {
		return err
	}
	for h, who := range bad {
		d.found(Threat{Key: "app:" + id + ":host:" + h, Level: "bad", App: id, Title: id + " contains the address of a spying service", Text: fmt.Sprintf("%s is written in it, which belongs to %s.", h, who)})
	}
	if len(plain) > 0 {
		more := ""
		if len(plain) > 6 {
			more = fmt.Sprintf(" and %d more", len(plain)-6)
		}
		d.found(Threat{Key: "app:" + id + ":plain", Level: "info", App: id, Title: id + " may send things without encryption", Text: "It contains addresses that start with http:// rather than https:// — " + strings.Join(plain[:min(len(plain), 6)], ", ") + more + ". Many are only notes left by the libraries it uses. If it is yours, make sure none carry real data."})
	}
	return nil
}

// addresses finds those in an app that aren't encrypted, and those that are known to be bad.
func (l *Lab) addresses(apk string) (plain []string, bad map[string]string, err error) {
	z, err := zip.OpenReader(apk)
	if err != nil {
		return nil, nil, errors.New("its file is damaged")
	}
	defer z.Close()
	bad = map[string]string{}
	seen := map[string]bool{}
	left := int64(400 << 20) // a zip can be made to unpack without end
	buf := make([]byte, 1<<20)
	for _, f := range z.File {
		switch strings.ToLower(filepath.Ext(f.Name)) {
		case ".png", ".jpg", ".webp", ".ttf", ".otf", ".mp3", ".mp4", ".ogg", ".rsa", ".sf", ".mf":
			continue
		}
		r, err := f.Open()
		if err != nil {
			continue
		}
		keep := 0
		for left > 0 {
			n, err := r.Read(buf[keep:])
			left -= int64(n)
			b := buf[:keep+n]
			for _, m := range urlIn.FindAllSubmatch(b, -1) {
				scheme, host := strings.ToLower(string(m[1])), strings.ToLower(strings.TrimRight(string(m[2]), ".-"))
				if who := l.lists.badHost(host); who != "" {
					bad[host] = who
				}
				if scheme == "http" && !seen[host] && strings.Contains(host, ".") && !namesOnly(host) && len(seen) < 500 {
					seen[host] = true
				}
			}
			keep = copy(buf, b[max(0, len(b)-200):]) // one may lie across two pieces
			if err != nil {
				break
			}
		}
		r.Close()
	}
	for h := range seen {
		plain = append(plain, h)
	}
	slices.SortFunc(plain, func(a, b string) int { return cmp.Compare(a, b) })
	return plain, bad, nil
}

// namesOnly: addresses that are only used as names in files, and never visited.
func namesOnly(h string) bool {
	for _, x := range []string{"schemas.android.com", "www.w3.org", "ns.adobe.com", "xmlpull.org", "apache.org", "xml.org", "java.sun.com", "example.com", "schemas.microsoft.com", "purl.org", "json-schema.org", "localhost", "openssl.org", "mozilla.org", "gnu.org", "scripts.sil.org", "opensource.org"} {
		if h == x || strings.HasSuffix(h, "."+x) {
			return true
		}
	}
	return false
}

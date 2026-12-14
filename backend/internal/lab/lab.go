// Package lab is for developing on Android phones and emulators: it watches
// their apps, files and traffic through adb, Android's connection for
// developers. It only ever sees devices that were set to allow this computer.
package lab

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	ErrNoADB    = errors.New("adb isn't installed on the computer labhub runs on (sudo apt install adb)")
	ErrNoDevice = errors.New("that device isn't connected")
	ErrPath     = errors.New("labhub only opens the phone's shared storage (/sdcard)")
	ErrExists   = errors.New("something with that name is already there")
)

type Lab struct {
	adb   string
	lists *lists

	mu      sync.Mutex
	devices map[string]*device
	emus    map[string]*exec.Cmd
}

// New makes a lab that keeps its lists under dataDir.
func New(dataDir string) *Lab {
	l := &Lab{lists: &lists{dir: filepath.Join(dataDir, "threats")}, devices: map[string]*device{}, emus: map[string]*exec.Cmd{}}
	l.adb = findTool("adb", "platform-tools")
	return l
}

func findTool(name, dir string) string {
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	home, _ := os.UserHomeDir()
	for _, sdk := range []string{os.Getenv("ANDROID_HOME"), filepath.Join(home, "Android", "Sdk")} {
		p := filepath.Join(sdk, dir, name)
		if _, err := os.Stat(p); sdk != "" && err == nil {
			return p
		}
	}
	return ""
}

func (l *Lab) Lists() ListState { return l.lists.state() }

// ---- adb ----

// output runs adb and returns what it says.
func (l *Lab) output(ctx context.Context, limit time.Duration, stdin io.Reader, args ...string) (string, error) {
	var out bytes.Buffer
	err := l.run(ctx, limit, stdin, &out, args...)
	return out.String(), err
}

func (l *Lab) run(ctx context.Context, limit time.Duration, stdin io.Reader, stdout io.Writer, args ...string) error {
	if l.adb == "" {
		return ErrNoADB
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, l.adb, args...)
	var errs bytes.Buffer
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, &errs
	cmd.WaitDelay = 2 * time.Second
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return errors.New("the phone didn't answer in time")
	}
	if err != nil {
		if line, _, _ := strings.Cut(strings.TrimSpace(errs.String()), "\n"); line != "" {
			return errors.New(strings.TrimPrefix(strings.TrimPrefix(line, "adb: "), "error: "))
		}
	}
	return err
}

func (l *Lab) shell(ctx context.Context, serial string, limit time.Duration, cmd string) (string, error) {
	return l.output(ctx, limit, nil, "-s", serial, "shell", "-T", cmd)
}

// quote makes s one word for the phone's shell.
func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

type Device struct {
	Serial string `json:"serial"`
	State  string `json:"state"` // device = ready, unauthorized, offline
	Model  string `json:"model"`
	Kind   string `json:"kind"` // usb, wifi, emulator
}

var serialName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,120}$`)

func (l *Lab) Devices(ctx context.Context) ([]Device, error) {
	text, err := l.output(ctx, 15*time.Second, nil, "devices", "-l")
	if err != nil {
		return nil, err
	}
	out := []Device{}
	for line := range strings.Lines(text) {
		f := strings.Fields(line)
		if len(f) < 2 || !serialName.MatchString(f[0]) || f[0] == "List" || strings.HasPrefix(line, "*") {
			continue
		}
		d := Device{Serial: f[0], State: f[1], Kind: "usb"}
		for _, x := range f[2:] {
			if m, ok := strings.CutPrefix(x, "model:"); ok {
				d.Model = strings.ReplaceAll(m, "_", " ")
			}
		}
		switch {
		case strings.HasPrefix(d.Serial, "emulator-"):
			d.Kind = "emulator"
		case strings.Contains(d.Serial, ":") || strings.Contains(d.Serial, "._adb-tls"):
			d.Kind = "wifi"
		}
		out = append(out, d)
	}
	return out, nil
}

// ready checks that a device is there before anything is run on it.
func (l *Lab) ready(ctx context.Context, serial string) error {
	list, err := l.Devices(ctx)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(list, func(d Device) bool { return d.Serial == serial && d.State == "device" }) {
		return ErrNoDevice
	}
	return nil
}

// nearby takes addresses on private networks only: this isn't for reaching out over the internet.
func nearby(addr string) error {
	a, err := netip.ParseAddrPort(strings.TrimSpace(addr))
	if err != nil || !a.Addr().Is4() || a.Port() == 0 || !(a.Addr().IsPrivate() || a.Addr().IsLoopback() || netip.MustParsePrefix("100.64.0.0/10").Contains(a.Addr())) {
		return errors.New("type the address and port as the phone shows them, like 192.168.1.20:37123")
	}
	return nil
}

func (l *Lab) Pair(ctx context.Context, addr, code string) error {
	if err := nearby(addr); err != nil {
		return err
	}
	if !regexp.MustCompile(`^[0-9]{6}$`).MatchString(code) {
		return errors.New("the pairing code has six digits")
	}
	out, err := l.output(ctx, 20*time.Second, strings.NewReader(code+"\n"), "pair", strings.TrimSpace(addr))
	if err != nil {
		return err
	}
	if !strings.Contains(out, "Successfully") {
		return errors.New("it didn't pair: the code changes each time, so check it and the port again")
	}
	return nil
}

func (l *Lab) Connect(ctx context.Context, addr string) error {
	if err := nearby(addr); err != nil {
		return err
	}
	out, err := l.output(ctx, 20*time.Second, nil, "connect", strings.TrimSpace(addr))
	if err != nil {
		return err
	}
	if !strings.Contains(out, "connected to") {
		return errors.New("the phone didn't answer: is Wireless debugging on, and is the port right? It isn't the pairing one")
	}
	return nil
}

func (l *Lab) Disconnect(ctx context.Context, serial string) error {
	if !strings.Contains(serial, ":") || !serialName.MatchString(serial) {
		return errors.New("unplug it instead")
	}
	_, err := l.output(ctx, 10*time.Second, nil, "disconnect", serial)
	return err
}

// ---- emulators ----

type Emulator struct {
	Name string `json:"name"`
	Ours bool   `json:"ours"` // started from here
}

func (l *Lab) Emulators(ctx context.Context) []Emulator {
	out := []Emulator{}
	tool := emulatorTool()
	if tool == "" {
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	b, _ := exec.CommandContext(ctx, tool, "-list-avds").Output()
	l.mu.Lock()
	defer l.mu.Unlock()
	for line := range strings.Lines(string(b)) {
		if n := strings.TrimSpace(line); avdName.MatchString(n) {
			out = append(out, Emulator{n, l.emus[n] != nil})
		}
	}
	return out
}

var avdName = regexp.MustCompile(`^[A-Za-z0-9._-]{1,80}$`)

// The emulator needs its own folder, so a link to it on the PATH won't do.
func emulatorTool() string {
	home, _ := os.UserHomeDir()
	for _, sdk := range []string{os.Getenv("ANDROID_HOME"), filepath.Join(home, "Android", "Sdk")} {
		p := filepath.Join(sdk, "emulator", "emulator")
		if _, err := os.Stat(p); sdk != "" && err == nil {
			return p
		}
	}
	return ""
}

func (l *Lab) StartEmulator(ctx context.Context, name string) error {
	if !slices.ContainsFunc(l.Emulators(ctx), func(e Emulator) bool { return e.Name == name }) {
		return errors.New("there is no such emulator")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.emus[name] != nil {
		return nil
	}
	cmd := exec.Command(emulatorTool(), "-avd", name, "-no-window", "-no-audio", "-no-boot-anim", "-no-snapshot-save", "-gpu", "swiftshader_indirect")
	if err := cmd.Start(); err != nil {
		return err
	}
	l.emus[name] = cmd
	go func() {
		cmd.Wait()
		l.mu.Lock()
		delete(l.emus, name)
		l.mu.Unlock()
	}()
	return nil
}

func (l *Lab) StopEmulator(name string) error {
	l.mu.Lock()
	cmd := l.emus[name]
	l.mu.Unlock()
	if cmd == nil {
		return errors.New("labhub didn't start that one")
	}
	return cmd.Process.Signal(os.Interrupt)
}

// ---- the screen ----

func (l *Lab) Screen(ctx context.Context, serial string) ([]byte, error) {
	if err := l.ready(ctx, serial); err != nil {
		return nil, err
	}
	out, err := l.output(ctx, 20*time.Second, nil, "-s", serial, "exec-out", "screencap", "-p")
	if err != nil {
		return nil, err
	}
	i := strings.Index(out, "\x89PNG") // some phones put a warning first
	if i < 0 {
		return nil, errors.New("the phone won't show its screen now")
	}
	return []byte(out[i:]), nil
}

type Input struct {
	Kind string `json:"kind"` // tap, swipe, key, text
	X    int    `json:"x"`
	Y    int    `json:"y"`
	X2   int    `json:"x2"`
	Y2   int    `json:"y2"`
	MS   int    `json:"ms"`
	Text string `json:"text"`
}

var keyNames = map[string]string{"back": "BACK", "home": "HOME", "recent": "APP_SWITCH", "power": "POWER", "enter": "ENTER", "delete": "DEL"}

func (l *Lab) Input(ctx context.Context, serial string, in Input) error {
	var cmd string
	switch in.Kind {
	case "tap":
		cmd = fmt.Sprintf("input tap %d %d", in.X, in.Y)
	case "swipe":
		cmd = fmt.Sprintf("input swipe %d %d %d %d %d", in.X, in.Y, in.X2, in.Y2, min(max(in.MS, 50), 3000))
	case "key":
		k := keyNames[in.Text]
		if k == "" {
			return errors.New("no such key")
		}
		cmd = "input keyevent " + k
	case "text":
		if in.Text == "" || len(in.Text) > 500 || strings.ContainsFunc(in.Text, func(r rune) bool { return r < ' ' || r > '~' }) {
			return errors.New("plain letters, digits and signs only")
		}
		cmd = "input text " + quote(strings.ReplaceAll(in.Text, " ", "%s"))
	default:
		return errors.New("no such input")
	}
	if err := l.ready(ctx, serial); err != nil {
		return err
	}
	_, err := l.shell(ctx, serial, 15*time.Second, cmd)
	return err
}

// ---- files ----

type File struct {
	Name  string `json:"name"`
	Dir   bool   `json:"dir"`
	Size  int64  `json:"size"`
	MTime int64  `json:"mtime"`
}

// storage checks a path on the phone: shared storage, nothing else.
func storage(p string) (string, error) {
	p = path.Clean(p)
	if (p != "/sdcard" && !strings.HasPrefix(p, "/sdcard/")) || strings.ContainsAny(p, "\x00\r\n") || len(p) > 1000 {
		return "", ErrPath
	}
	return p, nil
}

func (l *Lab) Files(ctx context.Context, serial, dir string) ([]File, error) {
	dir, err := storage(dir)
	if err != nil {
		return nil, err
	}
	if err := l.ready(ctx, serial); err != nil {
		return nil, err
	}
	// The slash: /sdcard itself is a link.
	text, err := l.shell(ctx, serial, 30*time.Second, "cd "+quote(dir+"/")+" && find . -maxdepth 1 -mindepth 1 -exec stat -c '%F|%s|%Y|%n' {} + 2>/dev/null; cd "+quote(dir+"/"))
	if err != nil {
		return nil, errors.New("can't open that folder")
	}
	out := []File{}
	for line := range strings.Lines(text) {
		f := strings.SplitN(strings.TrimRight(line, "\r\n"), "|", 4)
		if len(f) != 4 || len(out) >= 5000 {
			continue
		}
		size, _ := strconv.ParseInt(f[1], 10, 64)
		at, _ := strconv.ParseInt(f[2], 10, 64)
		out = append(out, File{strings.TrimPrefix(f[3], "./"), f[0] == "directory", size, at})
	}
	return out, nil
}

// Size is how big a file is.
func (l *Lab) Size(ctx context.Context, serial, file string) (int64, error) {
	file, err := storage(file)
	if err != nil {
		return 0, err
	}
	if err := l.ready(ctx, serial); err != nil {
		return 0, err
	}
	text, err := l.shell(ctx, serial, 15*time.Second, "[ -f "+quote(file)+" ] && stat -L -c %s "+quote(file))
	if err != nil {
		return 0, errors.New("no such file")
	}
	return strconv.ParseInt(strings.TrimSpace(text), 10, 64)
}

// Get writes a file of the phone to w.
func (l *Lab) Get(ctx context.Context, serial, file string, w io.Writer) error {
	file, err := storage(file)
	if err != nil {
		return err
	}
	return l.run(ctx, time.Hour, nil, w, "-s", serial, "shell", "-T", "cat "+quote(file))
}

// Part writes length bytes of a file from offset on; length 0 = the rest.
func (l *Lab) Part(ctx context.Context, serial, file string, offset, length int64, w io.Writer) error {
	file, err := storage(file)
	if err != nil {
		return err
	}
	cmd := fmt.Sprintf("tail -c +%d %s", offset+1, quote(file))
	if length > 0 {
		cmd += fmt.Sprintf(" 2>/dev/null | head -c %d", length)
	}
	return l.run(ctx, time.Hour, nil, w, "-s", serial, "shell", "-T", cmd)
}

// Put saves r on the phone; a file that is only half there never takes the real name.
func (l *Lab) Put(ctx context.Context, serial, file string, r io.Reader, size int64, overwrite bool) error {
	file, err := storage(file)
	if err != nil {
		return err
	}
	if file == "/sdcard" {
		return ErrPath
	}
	if err := l.ready(ctx, serial); err != nil {
		return err
	}
	q, tmp := quote(file), quote(path.Join(path.Dir(file), ".labhub-"+path.Base(file)+".part"))
	if _, err := l.shell(ctx, serial, 15*time.Second, "[ -e "+q+" ]"); err == nil && !overwrite {
		return ErrExists
	}
	drop := func() { l.shell(context.WithoutCancel(ctx), serial, 10*time.Second, "rm -f "+tmp) }
	if err := l.run(ctx, time.Hour, r, io.Discard, "-s", serial, "shell", "-T", "cat > "+tmp); err != nil {
		drop()
		return err
	}
	text, err := l.shell(ctx, serial, 15*time.Second, "stat -c %s "+tmp)
	if got, perr := strconv.ParseInt(strings.TrimSpace(text), 10, 64); err != nil || perr != nil || size >= 0 && got != size {
		drop()
		return errors.New("the file didn't arrive whole")
	}
	if ctx.Err() != nil {
		drop()
		return ctx.Err()
	}
	if _, err := l.shell(ctx, serial, 15*time.Second, "mv -f "+tmp+" "+q); err != nil {
		drop()
		return err
	}
	return nil
}

// Delete removes a file or an empty folder.
func (l *Lab) Delete(ctx context.Context, serial, file string) error {
	file, err := storage(file)
	if err != nil {
		return err
	}
	if strings.Count(file, "/") < 2 {
		return ErrPath
	}
	if err := l.ready(ctx, serial); err != nil {
		return err
	}
	q := quote(file)
	_, err = l.shell(ctx, serial, 20*time.Second, "if [ -d "+q+" ] && [ ! -L "+q+" ]; then rmdir "+q+"; else rm "+q+"; fi")
	return err
}

// ---- apps ----

var appID = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z0-9_]+)+$`)

// Install puts an app, from a file on this computer, on the phone.
func (l *Lab) Install(ctx context.Context, serial, apk string) error {
	if err := l.ready(ctx, serial); err != nil {
		return err
	}
	out, err := l.output(ctx, 10*time.Minute, nil, "-s", serial, "install", "-r", apk)
	if err == nil && strings.Contains(out, "Success") {
		return nil
	}
	msg := out
	if err != nil {
		msg += err.Error()
	}
	for code, say := range map[string]string{
		"UPDATE_INCOMPATIBLE":     "the phone has this app signed by someone else: uninstall that one first",
		"VERSION_DOWNGRADE":       "the phone has a newer version",
		"NO_MATCHING_ABIS":        "it wasn't built for this kind of phone",
		"INSUFFICIENT_STORAGE":    "the phone is full",
		"OLDER_SDK":               "this Android is too old for it",
		"USER_RESTRICTED":         "someone must allow it on the phone's screen (Install via USB)",
		"TEST_ONLY":               "it is a test build: build it normally",
		"NO_CERTIFICATES":         "it isn't signed",
		"NOT_APK":                 "that isn't an Android app",
		"INVALID_APK":             "that isn't an Android app",
		"must end in .apk":        "that isn't an Android app",
		"PARSE_FAILED":            "that isn't an Android app, or it is damaged",
		"VERIFICATION_FAILURE":    "the phone thinks it is harmful and refused",
		"Failed to parse APK":     "that isn't an Android app, or it is damaged",
		"failed to stat":          "that file is gone",
		"INSTALL_FAILED_ABORTED":  "it was stopped on the phone",
		"DEPRECATED_SDK_VERSION":  "it was built for an Android too old for this phone",
		"INSTALL_FAILED_DEXOPT":   "the phone couldn't prepare it",
		"INCONSISTENT_CERTIFICAT": "the phone has this app signed by someone else: uninstall that one first",
	} {
		if strings.Contains(msg, code) {
			return errors.New("not installed: " + say)
		}
	}
	if err == nil {
		err = errors.New(strings.TrimSpace(out))
	}
	return fmt.Errorf("not installed: %w", err)
}

// App starts, stops or uninstalls one.
func (l *Lab) App(ctx context.Context, serial, id, action string) error {
	if !appID.MatchString(id) {
		return errors.New("no such app")
	}
	if err := l.ready(ctx, serial); err != nil {
		return err
	}
	cmd := map[string]string{"start": "monkey -p " + id + " -c android.intent.category.LAUNCHER 1", "stop": "am force-stop " + id, "uninstall": "pm uninstall --user 0 " + id}[action]
	if cmd == "" {
		return errors.New("no such action")
	}
	if action == "uninstall" { // the phone's own aren't for removing from here
		own, err := l.shell(ctx, serial, 30*time.Second, "pm list packages -3")
		if err != nil {
			return err
		}
		if !slices.Contains(strings.Fields(own), "package:"+id) {
			return errors.New("that app belongs to the phone itself")
		}
	}
	out, err := l.shell(ctx, serial, time.Minute, cmd)
	if err != nil {
		return err
	}
	if strings.Contains(out, "Failure") || strings.Contains(out, "No activities found") {
		return errors.New("the phone refused")
	}
	if action == "uninstall" {
		l.device(serial).forget(id)
	}
	return nil
}

// Logs is the latest of what the phone's programs wrote down.
func (l *Lab) Logs(ctx context.Context, serial, app, level string) (string, error) {
	if !strings.Contains("VDIWEF", level) || len(level) != 1 {
		level = "I"
	}
	if err := l.ready(ctx, serial); err != nil {
		return "", err
	}
	cmd := "logcat -d -v time -t 400 '*:" + level + "'"
	if app != "" {
		if !appID.MatchString(app) {
			return "", errors.New("no such app")
		}
		cmd = "p=$(pidof " + app + "); [ -n \"$p\" ] && logcat -d -v time -t 400 --pid=${p%% *} '*:" + level + "'"
		out, err := l.shell(ctx, serial, 20*time.Second, cmd)
		if err != nil && out == "" {
			return "", errors.New("that app isn't running")
		}
		return strings.ToValidUTF8(out, "?"), nil
	}
	out, err := l.shell(ctx, serial, 20*time.Second, cmd)
	return strings.ToValidUTF8(out, "?"), err
}

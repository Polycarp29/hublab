//go:build linux

package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"os/user"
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

// Ending programs and controlling services.
//
// The agent may do what its own user may. To go further, someone with root on
// the server runs "labhub-agent allow-control" once: it installs a copy of
// this program, owned by root, that the agent's user may run through sudo for
// just the checked actions below.

const (
	helperPath  = "/usr/local/sbin/labhub-helper"
	sudoersPath = "/etc/sudoers.d/labhub-control"
)

// ---- what is running ----

type procStat struct {
	pid          int
	name         string
	uid          uint32
	ticks, start uint64
	rss          uint64
	kernel       bool
}

func readProc(pid int) (procStat, bool) {
	dir := "/proc/" + strconv.Itoa(pid)
	st := readFile(dir + "/stat")
	a, b := strings.IndexByte(st, '('), strings.LastIndexByte(st, ')')
	if a < 0 || b < a {
		return procStat{}, false
	}
	f := strings.Fields(st[b+1:])
	fi, err := os.Stat(dir)
	if len(f) < 22 || err != nil || f[0] == "Z" || f[0] == "X" {
		return procStat{}, false
	}
	num := func(i int) uint64 { n, _ := strconv.ParseUint(f[i], 10, 64); return n }
	p := procStat{pid: pid, name: st[a+1 : b], ticks: num(11) + num(12), start: num(19), rss: num(21) * uint64(os.Getpagesize())}
	p.kernel = p.rss == 0
	if sys, ok := fi.Sys().(*syscall.Stat_t); ok {
		p.uid = sys.Uid
	}
	return p, true
}

var taskSample struct {
	sync.Mutex
	at    time.Time
	ticks map[[2]uint64]uint64 // by pid and start time
}

var userNames sync.Map

func userName(uid uint32) string {
	if n, ok := userNames.Load(uid); ok {
		return n.(string)
	}
	id := strconv.FormatUint(uint64(uid), 10)
	name := id
	if u, err := user.LookupId(id); err == nil {
		name = u.Username
	}
	userNames.Store(uid, name)
	return name
}

func snapshot() []procStat {
	var out []procStat
	entries, _ := os.ReadDir("/proc")
	for _, e := range entries {
		if pid, err := strconv.Atoi(e.Name()); err == nil {
			if p, ok := readProc(pid); ok && !p.kernel {
				out = append(out, p)
			}
		}
	}
	return out
}

func listTasks() *proto.TaskList {
	s := &taskSample
	s.Lock()
	defer s.Unlock()
	keep := func(list []procStat) map[[2]uint64]uint64 {
		m := make(map[[2]uint64]uint64, len(list))
		for _, p := range list {
			m[[2]uint64{uint64(p.pid), p.start}] = p.ticks
		}
		return m
	}
	if time.Since(s.at) > 30*time.Second {
		s.ticks, s.at = keep(snapshot()), time.Now()
		time.Sleep(400 * time.Millisecond)
	}
	list := snapshot()
	secs := time.Since(s.at).Seconds()
	cores := max(1, len(readCPUs())-1)
	me := uint32(os.Getuid())
	out := &proto.TaskList{Control: control(), Tasks: make([]proto.Task, 0, len(list))}
	for _, p := range list {
		t := proto.Task{PID: p.pid, Start: p.start, Name: p.name, User: userName(p.uid), Mine: p.uid == me || me == 0, Mem: p.rss, Protected: protected(p)}
		if old, ok := s.ticks[[2]uint64{uint64(p.pid), p.start}]; ok && p.ticks > old && secs > 0 {
			// Linux counts in hundredths of a second.
			t.CPU = min(100, float64(int(float64(p.ticks-old)/secs/float64(cores)*10+.5))/10)
		}
		out.Tasks = append(out.Tasks, t)
	}
	slices.SortFunc(out.Tasks, func(a, b proto.Task) int { return cmp.Or(cmp.Compare(b.CPU, a.CPU), cmp.Compare(b.Mem, a.Mem)) })
	out.Tasks = out.Tasks[:min(len(out.Tasks), 3000)]
	if time.Since(s.at) > time.Second {
		s.ticks, s.at = keep(list), time.Now()
	}
	return out
}

// ---- what must be left alone ----

// protected reports whether ending a program would take labhub or the whole server down.
func protected(p procStat) bool {
	if p.pid <= 1 || p.kernel || p.pid == os.Getpid() {
		return true
	}
	// Names are cut to 15 characters by Linux.
	switch n := p.name; {
	case strings.HasPrefix(n, "labhub-"), strings.HasPrefix(n, "systemd"), n == "(sd-pam)", n == "init", strings.HasPrefix(n, "dbus-"):
		return true
	case n == "sshd", n == "NetworkManager", n == "wpa_supplicant", n == "tailscaled", n == "polkitd":
		return true
	}
	return false
}

var unitName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9@._:\\-]{0,200}$`)

func unitAllowed(unit, action string) error {
	if !unitName.MatchString(unit) || !slices.Contains([]string{"start", "stop", "restart"}, action) {
		return errors.New("that isn't something labhub can do")
	}
	name := strings.TrimSuffix(unit, ".service")
	for _, p := range []string{"labhub-", "systemd-", "dbus", "polkit", "user@", "user-runtime-dir@", "init"} {
		if strings.HasPrefix(name, p) {
			return errProtected
		}
	}
	// Without these nobody could get back in to start them again.
	if action == "stop" && slices.Contains([]string{"ssh", "sshd", "NetworkManager", "networking", "wpa_supplicant", "tailscaled", "netplan-wpa", "wicked"}, name) {
		return errProtected
	}
	return nil
}

// ---- doing it ----

// signalTask ends a program, and reports whether it went. start makes sure
// it is still the same one: Linux reuses the numbers.
func signalTask(pid int, start uint64, force bool) (gone bool, err error) {
	p, ok := readProc(pid)
	if !ok || p.start != start {
		return false, errChanged
	}
	if protected(p) {
		return false, errProtected
	}
	sig := syscall.SIGTERM
	if force {
		sig = syscall.SIGKILL
	}
	if err := syscall.Kill(pid, sig); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return true, nil
		}
		return false, err
	}
	for range 30 {
		time.Sleep(100 * time.Millisecond)
		if p, ok := readProc(pid); !ok || p.start != start {
			return true, nil
		}
	}
	return false, nil
}

func (a *agent) endTask(req proto.FSReq) (*proto.TaskEnd, error) {
	p, ok := readProc(req.PID)
	if !ok || p.start != req.Start {
		return nil, errChanged
	}
	if me := os.Getuid(); me == 0 || p.uid == uint32(me) {
		gone, err := signalTask(req.PID, req.Start, req.Overwrite)
		return &proto.TaskEnd{Gone: gone}, err
	}
	if protected(p) {
		return nil, errProtected
	}
	sig := "TERM"
	if req.Overwrite {
		sig = "KILL"
	}
	out, err := helper(10*time.Second, "signal", sig, strconv.Itoa(req.PID), strconv.FormatUint(req.Start, 10))
	if err != nil {
		return nil, err
	}
	return &proto.TaskEnd{Gone: strings.TrimSpace(out) == "gone"}, nil
}

func controlService(req proto.FSReq) error {
	if err := unitAllowed(req.Unit, req.Action); err != nil {
		return err
	}
	if req.UserUnit || os.Getuid() == 0 {
		return runSystemctl(req.UserUnit, req.Action, req.Unit)
	}
	_, err := helper(110*time.Second, "service", req.Action, req.Unit)
	return err
}

func runSystemctl(userUnit bool, action, unit string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Second)
	defer cancel()
	args := []string{"--no-ask-password", action, "--", strings.TrimSuffix(unit, ".service") + ".service"}
	if userUnit {
		args = append([]string{"--user"}, args...)
	}
	cmd := exec.CommandContext(ctx, "systemctl", args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return errors.New("it is taking too long; check again in a while")
	}
	if err != nil {
		if line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n"); line != "" {
			return errors.New(line)
		}
	}
	return err
}

// ---- root's help ----

var helperOK struct {
	sync.Mutex
	at time.Time
	ok bool
}

// control says what this agent may do.
func control() proto.Control {
	c := proto.Control{User: userName(uint32(os.Getuid())), All: os.Getuid() == 0}
	c.Agent = installedPath()
	if c.All {
		return c
	}
	h := &helperOK
	h.Lock()
	defer h.Unlock()
	if time.Since(h.at) > 30*time.Second {
		h.at, h.ok = time.Now(), false
		if _, err := os.Stat(helperPath); err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			h.ok = exec.CommandContext(ctx, "sudo", "-n", helperPath, "control", "check").Run() == nil
			cancel()
		}
	}
	c.All = h.ok
	return c
}

func helper(limit time.Duration, args ...string) (string, error) {
	if !control().All {
		return "", errNotMine
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	var out, errs strings.Builder
	cmd := exec.CommandContext(ctx, "sudo", append([]string{"-n", helperPath, "control"}, args...)...)
	cmd.Stdout, cmd.Stderr = &out, &errs
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(errs.String()); msg != "" {
			return "", errors.New(msg)
		}
		return "", err
	}
	return out.String(), nil
}

// controlMain is the helper: root runs it, for a user who is not trusted with more than this.
func controlMain(args []string) {
	fail := func(err error) { fmt.Fprintln(os.Stderr, err); os.Exit(1) }
	if os.Geteuid() != 0 {
		fail(errors.New("this needs root"))
	}
	os.Clearenv()
	os.Setenv("PATH", "/usr/sbin:/usr/bin:/sbin:/bin")
	switch {
	case len(args) == 1 && args[0] == "check":
	case len(args) == 4 && args[0] == "signal" && (args[1] == "TERM" || args[1] == "KILL"):
		pid, err := strconv.Atoi(args[2])
		start, err2 := strconv.ParseUint(args[3], 10, 64)
		if err != nil || err2 != nil {
			fail(errors.New("bad program number"))
		}
		gone, err := signalTask(pid, start, args[1] == "KILL")
		if err != nil {
			fail(err)
		}
		if gone {
			fmt.Println("gone")
		}
	case len(args) == 3 && args[0] == "container":
		dargs, err := containerArgs(args[1], args[2])
		if err != nil {
			fail(err)
		}
		out, err := runEngine(95*time.Second, dargs...)
		if err != nil {
			fail(err)
		}
		fmt.Print(out)
	case len(args) == 2 && args[0] == "clean":
		if err := cleanSystem(args[1]); err != nil {
			fail(err)
		}
	case len(args) == 3 && args[0] == "service":
		if err := unitAllowed(args[2], args[1]); err != nil {
			fail(err)
		}
		if err := runSystemctl(false, args[1], args[2]); err != nil {
			fail(err)
		}
	default:
		fail(errors.New("not something labhub can do"))
	}
}

// allowControl installs (or with -off removes) the helper.
func allowControl(args []string) {
	fs := flag.NewFlagSet("allow-control", flag.ExitOnError)
	who := fs.String("user", os.Getenv("SUDO_USER"), "the user the agent runs as")
	off := fs.Bool("off", false, "take the permission away again")
	fs.Parse(args)
	if os.Geteuid() != 0 {
		log.Fatal("run this with sudo")
	}
	if *off {
		os.Remove(sudoersPath)
		os.Remove(helperPath)
		fmt.Println("labhub can no longer control other users' programs and system services here.")
		return
	}
	if !regexp.MustCompile(`^[a-z_][a-z0-9_-]*$`).MatchString(*who) || *who == "root" {
		log.Fatal("say which user the agent runs as, e.g. -user labhub")
	}
	if _, err := user.Lookup(*who); err != nil {
		log.Fatal(err)
	}
	if _, err := exec.LookPath("visudo"); err != nil {
		log.Fatal("sudo isn't installed on this server")
	}
	// A copy that only root can change: the agent's user must not be able to replace it.
	exe, err := os.Executable()
	if err != nil {
		log.Fatal(err)
	}
	if err := copyAsRoot(exe, helperPath); err != nil {
		log.Fatal(err)
	}
	tmp, err := os.CreateTemp("", "labhub-sudoers")
	if err != nil {
		log.Fatal(err)
	}
	defer os.Remove(tmp.Name())
	fmt.Fprintf(tmp, "# Lets labhub end programs and control services; see 'labhub-agent allow-control'.\n%s ALL=(root) NOPASSWD: %s control *\n", *who, helperPath)
	tmp.Close()
	if out, err := exec.Command("visudo", "-cf", tmp.Name()).CombinedOutput(); err != nil {
		os.Remove(helperPath)
		log.Fatalf("sudo refused the rule: %s", out)
	}
	b, err := os.ReadFile(tmp.Name())
	if err == nil {
		err = writeNew(sudoersPath, b, 0o440)
	}
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("labhub (user %s) can now end any program and control services on this server.\nTo undo: sudo %s allow-control -off\n", *who, helperPath)
}

func copyAsRoot(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	b, err := io.ReadAll(in)
	if err != nil {
		return err
	}
	return writeNew(to, b, 0o755)
}

// writeNew replaces a file in one step.
func writeNew(path string, b []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	// sudo ignores files with a dot in their name, so a half-made one does nothing.
	tmp := path + ".new"
	os.Remove(tmp)
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

package main

import (
	"bufio"
	"crypto/rand"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/gorilla/websocket"

	"labhub/internal/proto"
)

// The remote desktop: a TigerVNC virtual screen with the Openbox window
// manager, started when someone connects. VNC listens on a private Unix
// socket, never on the network, so file permissions are all the access
// control it needs. It outlives the hub connection, but not the agent.
var desk desktop

var errNotInstalled = errors.New("remote desktop isn't installed on this server")

type desktop struct {
	idleAfter time.Duration

	mu      sync.Mutex
	run     *desktopRun
	viewers int
	keep    bool
	idle    *time.Timer
}

type desktopRun struct {
	socket string
	x      *exec.Cmd
	done   chan struct{} // closed once everything has stopped
}

// start makes sure the desktop is running.
func (d *desktop) start(keep bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.keep = keep
	if d.run == nil {
		r, err := startDesktop()
		if err != nil {
			return err
		}
		d.run = r
		log.Print("remote desktop started")
		go func() {
			<-r.done
			log.Print("remote desktop stopped")
			d.mu.Lock()
			if d.run == r {
				d.run = nil
			}
			d.mu.Unlock()
		}()
	}
	d.watchIdle()
	return nil
}

// watchIdle (re)starts the countdown to stopping. Call with mu held.
func (d *desktop) watchIdle() {
	if d.idle != nil {
		d.idle.Stop()
		d.idle = nil
	}
	r := d.run
	if r == nil || d.keep || d.viewers > 0 {
		return
	}
	d.idle = time.AfterFunc(d.idleAfter, func() {
		d.mu.Lock()
		due := d.run == r && d.viewers == 0 && !d.keep
		d.mu.Unlock()
		if due {
			d.stop()
		}
	})
}

func (d *desktop) setKeep(keep bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.keep = keep
	d.watchIdle()
}

func (d *desktop) addViewer(n int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.viewers += n
	d.watchIdle()
}

// stop ends the desktop and waits for it.
func (d *desktop) stop() {
	d.mu.Lock()
	r := d.run
	d.run = nil
	d.mu.Unlock()
	if r == nil {
		return
	}
	r.x.Process.Signal(syscall.SIGTERM)
	select {
	case <-r.done:
	case <-time.After(5 * time.Second):
		r.x.Process.Kill()
		<-r.done
	}
}

func (d *desktop) socket() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.run == nil {
		return ""
	}
	return d.run.socket
}

func findProgram(names ...string) string {
	for _, n := range names {
		if p, err := exec.LookPath(n); err == nil {
			return p
		}
	}
	return ""
}

func startDesktop() (_ *desktopRun, err error) {
	xvnc, wm := findProgram("Xtigervnc", "Xvnc"), findProgram("openbox")
	if xvnc == "" || wm == "" {
		return nil, errNotInstalled
	}
	dir, err := desktopDir()
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			os.RemoveAll(dir)
		}
	}()

	// Only programs that know this cookie may use the screen.
	auth := filepath.Join(dir, "xauth")
	cookie := make([]byte, 16)
	rand.Read(cookie)
	if err := os.WriteFile(auth, xauthority(cookie), 0o600); err != nil {
		return nil, err
	}
	socket := filepath.Join(dir, "vnc")
	ready, readyW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer ready.Close()
	x := exec.Command(xvnc, "-displayfd", "3", "-rfbport", "-1", "-rfbunixpath", socket, "-rfbunixmode", "384",
		"-SecurityTypes", "None", "-nolisten", "tcp", "-auth", auth, "-geometry", "1280x800", "-depth", "24")
	x.ExtraFiles = []*os.File{readyW}
	logFile, err := os.Create(filepath.Join(dir, "log"))
	if err != nil {
		readyW.Close()
		return nil, err
	}
	defer logFile.Close()
	x.Stdout, x.Stderr = logFile, logFile
	err = x.Start()
	readyW.Close()
	if err != nil {
		return nil, err
	}
	ready.SetReadDeadline(time.Now().Add(10 * time.Second))
	display, err := bufio.NewReader(ready).ReadString('\n')
	if err != nil {
		x.Process.Kill()
		x.Wait()
		out, _ := os.ReadFile(logFile.Name())
		log.Printf("remote desktop: %s", out)
		return nil, errors.New("the remote desktop didn't start; the agent's log on the server says why")
	}

	env := desktopEnv(":"+strings.TrimSpace(display), auth)
	home, _ := os.UserHomeDir()
	args := []string{wm}
	if p := findProgram("xterm", "x-terminal-emulator"); p != "" {
		args = append(args, "--startup", p) // so there is something to start with
	}
	// Its own D-Bus, or on a computer with a screen apps could open on that one.
	if p := findProgram("dbus-run-session"); p != "" {
		args = append([]string{p, "--"}, args...)
	} else {
		env = append(env, "DBUS_SESSION_BUS_ADDRESS=disabled:")
	}
	w := exec.Command(args[0], args[1:]...)
	w.Env, w.Dir = env, home
	if err := w.Start(); err != nil {
		x.Process.Kill()
		x.Wait()
		return nil, err
	}

	r := &desktopRun{socket: socket, x: x, done: make(chan struct{})}
	wmDone := make(chan struct{})
	go func() {
		w.Wait()
		close(wmDone)
		x.Process.Signal(syscall.SIGTERM) // "Exit" in the menu ends the desktop
	}()
	go func() {
		x.Wait() // programs on the screen end with it
		select {
		case <-wmDone:
		case <-time.After(2 * time.Second):
			w.Process.Kill()
		}
		os.RemoveAll(dir)
		close(r.done)
	}()
	return r, nil
}

// desktopDir makes a private folder, and removes any that a power cut left behind.
func desktopDir() (string, error) {
	base := os.Getenv("XDG_RUNTIME_DIR")
	if base == "" {
		c, err := os.UserCacheDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(c, "labhub")
		if err := os.MkdirAll(base, 0o700); err != nil {
			return "", err
		}
	}
	old, _ := filepath.Glob(filepath.Join(base, "labhub-desktop-*"))
	for _, d := range old {
		fi, err := os.Lstat(d)
		if err != nil || !fi.IsDir() || time.Since(fi.ModTime()) < time.Minute {
			continue
		}
		c, err := net.Dial("unix", filepath.Join(d, "vnc"))
		if err == nil {
			c.Close() // another agent's, in use
			continue
		}
		os.RemoveAll(d)
	}
	return os.MkdirTemp(base, "labhub-desktop-")
}

// desktopEnv is the agent's environment without any other screen's settings.
func desktopEnv(display, auth string) []string {
	var env []string
	for _, v := range os.Environ() {
		k, _, _ := strings.Cut(v, "=")
		switch k {
		case "DISPLAY", "XAUTHORITY", "WAYLAND_DISPLAY", "DBUS_SESSION_BUS_ADDRESS", "SESSION_MANAGER", "GDK_BACKEND", "QT_QPA_PLATFORM",
			"XDG_CURRENT_DESKTOP", "XDG_SESSION_DESKTOP", "XDG_SESSION_TYPE", "XDG_SESSION_ID", "XDG_MENU_PREFIX", "DESKTOP_SESSION", "GNOME_SETUP_DISPLAY":
			continue
		}
		env = append(env, v)
	}
	return append(env, "DISPLAY="+display, "XAUTHORITY="+auth, "XDG_SESSION_TYPE=x11")
}

// xauthority is an Xauthority file with one cookie, valid for any display.
func xauthority(cookie []byte) []byte {
	const name = "MIT-MAGIC-COOKIE-1"
	b := []byte{0xff, 0xff, 0, 0, 0, 0, 0, byte(len(name))} // any address, any number
	b = append(b, name...)
	b = append(b, 0, byte(len(cookie)))
	return append(b, cookie...)
}

// openDesktop joins the desktop to the hub until either side hangs up.
func (a *agent) openDesktop(transfer string) error {
	socket := desk.socket()
	if socket == "" {
		return errors.New("the remote desktop isn't running")
	}
	vnc, err := net.Dial("unix", socket)
	if err != nil {
		return err
	}
	defer vnc.Close()
	desk.addViewer(1)
	defer desk.addViewer(-1)

	dialer := websocket.Dialer{HandshakeTimeout: 15 * time.Second, NetDialContext: dialHub, Proxy: http.ProxyFromEnvironment}
	ws, _, err := dialer.DialContext(a.ctx, "ws"+strings.TrimPrefix(a.transferURL, "http")+transfer, a.header)
	if err != nil {
		return fmt.Errorf("could not reach the hub: %w", err)
	}
	defer ws.Close()
	ws.SetReadLimit(1 << 20)
	ws.SetPingHandler(func(data string) error {
		ws.SetReadDeadline(time.Now().Add(proto.DeadAfter))
		return ws.WriteControl(websocket.PongMessage, []byte(data), time.Now().Add(10*time.Second))
	})
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-a.ctx.Done():
		case <-done:
		}
		ws.Close()
	}()

	go func() {
		defer ws.Close()
		buf := make([]byte, 64<<10)
		for {
			n, err := vnc.Read(buf)
			if n > 0 {
				ws.SetWriteDeadline(time.Now().Add(30 * time.Second))
				if ws.WriteMessage(websocket.BinaryMessage, buf[:n]) != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	for {
		ws.SetReadDeadline(time.Now().Add(proto.DeadAfter))
		_, b, err := ws.ReadMessage()
		if err != nil {
			return nil
		}
		vnc.SetWriteDeadline(time.Now().Add(30 * time.Second))
		if _, err := vnc.Write(b); err != nil {
			return nil
		}
	}
}

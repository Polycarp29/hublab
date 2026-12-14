//go:build linux

package main

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"labhub/internal/proto"
)

// Scripts the hub runs here. They go on if the hub goes away, which asks for
// the rest of the output when it is back.
const (
	runOutput = 256 << 10 // the newest part is kept
	runLimit  = 2 * time.Hour
	runKeep   = time.Hour // after it has ended
)

type script struct {
	cmd *exec.Cmd

	mu      sync.Mutex
	buf     []byte
	dropped int64 // bytes no longer in buf
	ended   bool
	exit    int
	note    string
}

func (s *script) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.buf = append(s.buf, p...)
	if over := len(s.buf) - runOutput; over > 0 {
		s.buf = append([]byte(nil), s.buf[over:]...)
		s.dropped += int64(over)
	}
	return len(p), nil
}

var scripts = struct {
	sync.Mutex
	m map[string]*script
}{m: map[string]*script{}}

func scriptsRunning() bool {
	scripts.Lock()
	defer scripts.Unlock()
	for _, s := range scripts.m {
		s.mu.Lock()
		going := !s.ended
		s.mu.Unlock()
		if going {
			return true
		}
	}
	return false
}

func startScript(id, text string) error {
	if id == "" || text == "" {
		return errors.New("there is nothing to run")
	}
	scripts.Lock()
	defer scripts.Unlock()
	if scripts.m[id] != nil {
		return nil // asked twice
	}
	base := shellCommand() // for its folder and environment
	bash := findProgram("bash", "sh")
	if bash == "" {
		return errors.New("this server has no shell")
	}
	exe, _ := os.Executable()
	s := &script{}
	// A login shell, for the same PATH as a terminal. The script goes in by
	// stdin, so that it doesn't show in the list of programs; all of it is read
	// first, so that nothing in it can swallow the rest.
	s.cmd = exec.Command(bash, "-l", "-c", `eval "$(cat)"`)
	s.cmd.Env, s.cmd.Dir = append(base.Env, "GIT_TERMINAL_PROMPT=0", "GIT_SSH_COMMAND=ssh -o BatchMode=yes", "DEBIAN_FRONTEND=noninteractive", "NO_COLOR=1", "LABHUB_BIN="+exe), base.Dir
	s.cmd.Stdin = strings.NewReader(text)
	s.cmd.Stdout, s.cmd.Stderr = s, s
	s.cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // so all of it can be ended together
	s.cmd.WaitDelay = 5 * time.Second                      // something left in the background doesn't hold it up
	if err := s.cmd.Start(); err != nil {
		return err
	}
	scripts.m[id] = s
	tooLong := time.AfterFunc(runLimit, func() { s.stop("it took longer than two hours") })
	go func() {
		err := s.cmd.Wait()
		tooLong.Stop()
		s.mu.Lock()
		s.ended, s.exit = true, s.cmd.ProcessState.ExitCode()
		if err != nil && s.exit == 0 && !errors.Is(err, exec.ErrWaitDelay) {
			s.note = err.Error()
		}
		s.mu.Unlock()
		time.AfterFunc(runKeep, func() { scripts.Lock(); delete(scripts.m, id); scripts.Unlock() })
	}()
	return nil
}

func (s *script) stop(why string) {
	s.mu.Lock()
	ended := s.ended
	if !ended {
		s.note = why
	}
	s.mu.Unlock()
	if ended {
		return
	}
	pg := s.cmd.Process.Pid
	syscall.Kill(-pg, syscall.SIGTERM)
	time.AfterFunc(5*time.Second, func() {
		s.mu.Lock()
		ended := s.ended
		s.mu.Unlock()
		if !ended {
			syscall.Kill(-pg, syscall.SIGKILL)
		}
	})
}

func findScript(id string) (*script, error) {
	scripts.Lock()
	defer scripts.Unlock()
	if s := scripts.m[id]; s != nil {
		return s, nil
	}
	return nil, errChanged
}

// lookScript gives the output from an offset on.
func lookScript(id string, from int64) (*proto.RunState, error) {
	s, err := findScript(id)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	from = min(max(from, s.dropped), s.dropped+int64(len(s.buf)))
	part := s.buf[from-s.dropped:]
	if most := 128 << 10; len(part) > most { // the rest next time
		part = part[:most]
	}
	end := from + int64(len(part))
	return &proto.RunState{Ended: s.ended && end == s.dropped+int64(len(s.buf)), Exit: s.exit, Note: s.note, Output: plain(string(part)), Next: end}, nil
}

// plain removes colours and other control codes.
func plain(t string) string {
	t = ansi.ReplaceAllString(strings.ToValidUTF8(t, "?"), "")
	t = strings.ReplaceAll(t, "\r\n", "\n")
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\r':
			return '\n'
		case r < ' ' && r != '\n' && r != '\t':
			return -1
		}
		return r
	}, t)
}

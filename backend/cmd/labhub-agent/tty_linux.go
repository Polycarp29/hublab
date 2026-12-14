package main

import (
	"os"
	"os/exec"
	"strings"
	"syscall"
	"unsafe"

	"github.com/creack/pty"
)

type ptyTTY struct {
	*os.File
	cmd *exec.Cmd
}

func startTTY(cols, rows uint16) (tty, error) {
	cmd := shellCommand()
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: cols, Rows: rows})
	if err != nil {
		return nil, err
	}
	return &ptyTTY{f, cmd}, nil
}

func (t *ptyTTY) Resize(cols, rows uint16) error {
	return pty.Setsize(t.File, &pty.Winsize{Cols: cols, Rows: rows})
}

func (t *ptyTTY) Wait() { t.cmd.Wait() }

func (t *ptyTTY) Kill() {
	syscall.Kill(-t.cmd.Process.Pid, syscall.SIGHUP) // what it started
	t.cmd.Process.Kill()
}

func (t *ptyTTY) Foreground() string {
	var pgid int32
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, t.Fd(), syscall.TIOCGPGRP, uintptr(unsafe.Pointer(&pgid))); e != 0 || pgid <= 0 {
		return ""
	}
	p, _ := readProc(int(pgid))
	return p.name
}

func shellCommand() *exec.Cmd {
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/bash"
		if _, err := os.Stat(shell); err != nil {
			shell = "/bin/sh"
		}
	}
	cmd := exec.Command(shell, "-l")
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "LABHUB_") { // ours, not the person's
			cmd.Env = append(cmd.Env, v)
		}
	}
	cmd.Env = append(cmd.Env, "TERM=xterm-256color")
	if home, err := os.UserHomeDir(); err == nil {
		cmd.Dir = home
	}
	return cmd
}

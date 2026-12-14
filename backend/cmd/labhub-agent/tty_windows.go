package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// conTTY is a shell in a Windows pseudo console.
type conTTY struct {
	in, out *os.File
	job     windows.Handle // holds the shell and whatever it starts
	ended   chan struct{}

	mu  sync.Mutex
	con windows.Handle // 0 = closed
}

func shellPath() string {
	if p := os.Getenv("LABHUB_SHELL"); p != "" { // for tests
		return p
	}
	if p, err := exec.LookPath("pwsh.exe"); err == nil {
		return p
	}
	p := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	if fileExists(p) {
		return p
	}
	return os.Getenv("ComSpec")
}

func startTTY(cols, rows uint16) (_ tty, err error) {
	var inR, inW, outR, outW windows.Handle
	if err := windows.CreatePipe(&inR, &inW, nil, 0); err != nil {
		return nil, err
	}
	if err := windows.CreatePipe(&outR, &outW, nil, 0); err != nil {
		windows.CloseHandle(inR)
		windows.CloseHandle(inW)
		return nil, err
	}
	t := &conTTY{in: os.NewFile(uintptr(inW), "console input"), out: os.NewFile(uintptr(outR), "console output"), ended: make(chan struct{})}
	err = windows.CreatePseudoConsole(coord(cols, rows), inR, outW, 0, &t.con)
	windows.CloseHandle(inR) // the console has its own copies
	windows.CloseHandle(outW)
	if err != nil {
		t.Close()
		return nil, err
	}
	defer func() {
		if err != nil {
			t.Close()
		}
	}()

	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return nil, err
	}
	defer attrs.Delete()
	// The value is the handle itself, not where it is kept.
	if err := attrs.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, *(*unsafe.Pointer)(unsafe.Pointer(&t.con)), unsafe.Sizeof(t.con)); err != nil {
		return nil, err
	}
	si := windows.StartupInfoEx{ProcThreadAttributeList: attrs.List()}
	si.Cb = uint32(unsafe.Sizeof(si))
	si.Flags = windows.STARTF_USESTDHANDLES // of nothing: not the agent's own

	shell := shellPath()
	args := []string{shell}
	if strings.Contains(strings.ToLower(filepath.Base(shell)), "p") && !strings.EqualFold(filepath.Base(shell), "cmd.exe") {
		args = append(args, "-NoLogo")
	}
	line, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(args))
	if err != nil {
		return nil, err
	}
	var dir *uint16
	if home := homeDir(); home != "" {
		dir, _ = windows.UTF16PtrFromString(home)
	}
	if t.job, err = killJob(); err != nil {
		return nil, err
	}
	var pi windows.ProcessInformation
	env := shellEnv()
	err = windows.CreateProcess(nil, line, nil, nil, false, windows.EXTENDED_STARTUPINFO_PRESENT|windows.CREATE_UNICODE_ENVIRONMENT|windows.CREATE_SUSPENDED, &env[0], dir, &si.StartupInfo, &pi)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(pi.Thread)
	if err = windows.AssignProcessToJobObject(t.job, pi.Process); err != nil {
		windows.TerminateProcess(pi.Process, 1)
		windows.CloseHandle(pi.Process)
		return nil, err
	}
	if _, err = windows.ResumeThread(pi.Thread); err != nil {
		windows.TerminateProcess(pi.Process, 1)
		windows.CloseHandle(pi.Process)
		return nil, err
	}
	go func() {
		windows.WaitForSingleObject(pi.Process, windows.INFINITE)
		windows.CloseHandle(pi.Process)
		close(t.ended)
		t.closeConsole() // now its output ends
	}()
	return t, nil
}

func coord(cols, rows uint16) windows.Coord {
	return windows.Coord{X: int16(min(max(cols, 1), 1000)), Y: int16(min(max(rows, 1), 1000))}
}

// killJob makes a job whose programs all end when its handle is closed.
func killJob() (windows.Handle, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, err
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		windows.CloseHandle(job)
		return 0, err
	}
	return job, nil
}

// shellEnv is the environment as Windows wants it, without what is ours.
func shellEnv() []uint16 {
	var out []uint16
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "LABHUB_") && !strings.Contains(v, "\x00") {
			out = append(append(out, utf16.Encode([]rune(v))...), 0)
		}
	}
	return append(out, 0, 0)
}

func (t *conTTY) Read(p []byte) (int, error)  { return t.out.Read(p) }
func (t *conTTY) Write(p []byte) (int, error) { return t.in.Write(p) }

func (t *conTTY) Resize(cols, rows uint16) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.con == 0 {
		return os.ErrClosed
	}
	return windows.ResizePseudoConsole(t.con, coord(cols, rows))
}

func (t *conTTY) closeConsole() {
	t.mu.Lock()
	con := t.con
	t.con = 0
	t.mu.Unlock()
	if con != 0 {
		windows.ClosePseudoConsole(con)
	}
}

func (t *conTTY) Kill() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.job != 0 {
		windows.TerminateJobObject(t.job, 1)
	}
}

func (t *conTTY) Wait() { <-t.ended }

func (t *conTTY) Close() error {
	t.mu.Lock()
	if t.job != 0 {
		windows.CloseHandle(t.job)
		t.job = 0
	}
	t.mu.Unlock()
	t.out.Close()
	t.in.Close()
	t.closeConsole()
	return nil
}

func (t *conTTY) Foreground() string {
	return strings.TrimSuffix(strings.ToLower(filepath.Base(shellPath())), ".exe")
}

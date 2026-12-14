package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const serviceName = "labhub-agent"

// privateDir makes a folder that only Windows itself and administrators may open.
func privateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return icacls(dir, "/inheritance:r", "/grant:r", "*S-1-5-18:(OI)(CI)F", "*S-1-5-32-544:(OI)(CI)F")
}

func icacls(args ...string) error {
	out, err := exec.Command(filepath.Join(os.Getenv("SystemRoot"), "System32", "icacls.exe"), args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("icacls: %v: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// installService makes the agent start with Windows.
func installService(args []string) {
	fs := flag.NewFlagSet("install-service", flag.ExitOnError)
	cfgPath := fs.String("config", defaultConfigPath(), "agent config written by 'labhub-agent enroll'")
	limited := fs.Bool("limited", false, "run as an account of its own instead of with full access")
	fs.Parse(args)
	if _, err := loadConfig(*cfgPath); err != nil {
		log.Fatalf("%v: run 'labhub-agent enroll' first", err)
	}
	cfgAbs, err := filepath.Abs(*cfgPath)
	if err != nil {
		log.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		log.Fatal(err)
	}
	if err := removeService(); err != nil {
		log.Fatal(err)
	}
	m, err := mgr.Connect()
	if err != nil {
		log.Fatalf("run this as administrator: %v", err)
	}
	defer m.Disconnect()
	c := mgr.Config{DisplayName: "labhub agent", Description: "Connects this computer to your labhub.", StartType: mgr.StartAutomatic}
	if *limited {
		c.ServiceStartName = `NT SERVICE\` + serviceName
	}
	var s *mgr.Service
	for range 20 { // Windows may still be busy removing the old one
		s, err = m.CreateService(serviceName, exe, c, "service", "-config", cfgAbs)
		if !errors.Is(err, windows.ERROR_SERVICE_MARKED_FOR_DELETE) {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if err != nil {
		log.Fatalf("install the service: %v", err)
	}
	defer s.Close()
	again := mgr.RecoveryAction{Type: mgr.ServiceRestart, Delay: 5 * time.Second}
	if err := s.SetRecoveryActions([]mgr.RecoveryAction{again, again, again}, 86400); err != nil {
		log.Printf("set it to restart after a crash: %v", err)
	}
	if *limited {
		if err := icacls(filepath.Dir(cfgAbs), "/grant", `NT SERVICE\`+serviceName+":(OI)(CI)M"); err != nil {
			log.Fatal(err)
		}
	}
	if err := s.Start(); err != nil {
		log.Fatalf("start the service: %v", err)
	}
	fmt.Println("labhub agent is now a Windows service. It starts with Windows.")
}

// removeService stops and removes the service, if there is one.
func removeService() error {
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("run this as administrator: %w", err)
	}
	defer m.Disconnect()
	s, err := m.OpenService(serviceName)
	if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
		return nil
	}
	if err != nil {
		return err
	}
	defer s.Close()
	if err := stopService(s, 30*time.Second); err != nil {
		return err
	}
	return s.Delete()
}

// serviceMain is what Windows starts.
func serviceMain(args []string) {
	fs := flag.NewFlagSet("service", flag.ExitOnError)
	cfgPath := fs.String("config", defaultConfigPath(), "")
	fs.Parse(args)
	err := svc.Run(serviceName, minder{*cfgPath})
	if errors.Is(err, windows.ERROR_FAILED_SERVICE_CONTROLLER_CONNECT) { // started by hand, to see what happens
		supervise(context.Background(), *cfgPath)
	} else if err != nil {
		log.Fatal(err)
	}
}

type minder struct{ cfg string }

func (m minder) Execute(_ []string, req <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { supervise(ctx, m.cfg); close(done) }()
	status <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for r := range req {
		switch r.Cmd {
		case svc.Interrogate:
			status <- r.CurrentStatus
		case svc.Stop, svc.Shutdown:
			status <- svc.Status{State: svc.StopPending}
			cancel()
			<-done
			return false, 0
		}
	}
	cancel()
	return false, 0
}

// supervise keeps an agent running: the newest that works.
func supervise(ctx context.Context, cfg string) {
	for ctx.Err() == nil {
		code, err := runAgent(ctx, cfg)
		if ctx.Err() != nil {
			return
		}
		if code == exitUpdated {
			continue
		}
		log.Printf("the agent ended: code %d, %v", code, err)
		select {
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
		}
	}
}

// pickAgent chooses the updated program, unless it has failed to connect a few times running.
func pickAgent() (prog string, updated bool) {
	if !fileExists(newerPath()) {
		return selfPath(), false
	}
	n, _ := strconv.Atoi(strings.TrimSpace(readFile(triesPath())))
	if n >= updateTries {
		os.Remove(newerPath())
		os.Remove(triesPath())
		return selfPath(), false
	}
	os.WriteFile(triesPath(), []byte(strconv.Itoa(n+1)), 0o600)
	return newerPath(), true
}

func runAgent(ctx context.Context, cfg string) (int, error) {
	prog, updated := pickAgent()
	job, err := killJob() // it must not outlive the service
	if err != nil {
		return -1, err
	}
	defer windows.CloseHandle(job)
	cmd := exec.Command(prog, "-config", cfg)
	cmd.Env = append(os.Environ(), supervisedEnv+"=1")
	if updated {
		cmd.Env = append(cmd.Env, baseEnv+"="+selfPath())
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	logPath := filepath.Join(filepath.Dir(cfg), "agent.log")
	if fi, err := os.Stat(logPath); err == nil && fi.Size() > 1<<20 {
		os.Rename(logPath, logPath+".old")
	}
	if f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		defer f.Close()
		cmd.Stdout, cmd.Stderr = f, f
	}
	if err := cmd.Start(); err != nil {
		return -1, err
	}
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err == nil {
		err = windows.AssignProcessToJobObject(job, h)
		windows.CloseHandle(h)
	}
	if err != nil {
		cmd.Process.Kill()
		cmd.Wait()
		return -1, err
	}
	stop := context.AfterFunc(ctx, func() { cmd.Process.Kill() })
	defer stop()
	err = cmd.Wait()
	return cmd.ProcessState.ExitCode(), err
}

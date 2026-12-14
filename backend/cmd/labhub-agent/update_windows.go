package main

import (
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"runtime"
)

// On Windows a service starts the agent and minds it (service_windows.go): to
// change to another version, the agent ends and the service starts that one.

const (
	agentProgram  = "labhub-agent.exe"
	agentKind     = "windows-" + runtime.GOARCH
	supervisedEnv = "LABHUB_AGENT_SUPERVISED"
	exitUpdated   = 42
)

func selfPath() string { p, _ := os.Executable(); return p }

// installDir is only writable for administrators.
func installDir() string { return filepath.Join(os.Getenv("ProgramFiles"), "labhub") }

// updateDir also holds the agent's secret; only the agent and administrators may look inside.
func updateDir() string { return filepath.Join(installDir(), "data") }

func defaultConfigPath() string { return filepath.Join(updateDir(), "agent.json") }

func canUpdate() bool { return os.Getenv(supervisedEnv) != "" }

func startNewer() {}

func handOver(string) {
	log.Print("restarting as the new version")
	os.Exit(exitUpdated)
}

// placeNewer: Windows won't replace a program that is running, but lets it be renamed.
func placeNewer(tmp string) error {
	old := newerPath() + ".old"
	if err := os.Remove(old); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Rename(newerPath(), old); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return os.Rename(tmp, newerPath())
}

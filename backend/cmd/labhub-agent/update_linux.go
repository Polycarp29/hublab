package main

import (
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
)

const agentProgram = "labhub-agent"

const agentKind = runtime.GOARCH // what to ask the hub for

func selfPath() string { return "/proc/self/exe" }

func updateDir() string {
	if os.Getuid() == 0 {
		return "/var/lib/labhub-agent"
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".local", "share", "labhub-agent")
}

// startNewer hands over to the newer program, if there is one that works.
func startNewer() {
	if os.Getenv(baseEnv) != "" || updateDir() == "" {
		return
	}
	if _, err := os.Stat(newerPath()); err != nil {
		return
	}
	n, _ := strconv.Atoi(strings.TrimSpace(readFile(triesPath())))
	if n >= updateTries {
		log.Print("the last update didn't work: going back to the installed version")
		os.Remove(newerPath())
		os.Remove(triesPath())
		return
	}
	os.WriteFile(triesPath(), []byte(strconv.Itoa(n+1)), 0o600)
	handOver(installedPath())
}

// handOver replaces this process with the newer program. It only returns if that fails.
func handOver(base string) {
	env := append(os.Environ(), baseEnv+"="+base)
	err := syscall.Exec(newerPath(), append([]string{newerPath()}, os.Args[1:]...), env)
	log.Printf("could not start the update: %v", err)
	os.Remove(newerPath())
}

func canUpdate() bool { return true }

func placeNewer(tmp string) error { return os.Rename(tmp, newerPath()) }

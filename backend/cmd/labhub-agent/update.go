package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// The agent keeps itself the same as the one its hub hands out. The installed
// program usually can't be replaced (root owns it), so the newer one is kept
// in the agent user's home, and the installed one starts it. If that one
// doesn't manage to connect a few times running, it is thrown away again.

const baseEnv = "LABHUB_AGENT_BASE" // the installed program, when a newer one is running

const updateTries = 3

func newerPath() string { return filepath.Join(updateDir(), agentProgram) }
func triesPath() string { return filepath.Join(updateDir(), "starts") }

// installedPath is the program people should run, e.g. with sudo.
func installedPath() string {
	if p := os.Getenv(baseEnv); p != "" {
		return p
	}
	p, _ := os.Executable()
	return p
}

var ownSum = sync.OnceValue(func() string {
	f, err := os.Open(selfPath())
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
})

// startedWell: this version connected and stayed, so it is worth keeping.
func startedWell() { os.Remove(triesPath()) }

var updating struct {
	sync.Mutex
	busy   bool
	failed string // a version not to try again
}

// update waits for a quiet moment (unless forced), then changes to the hub's version.
func (a *agent) update(sum string, force bool) {
	if len(sum) != 64 || sum == ownSum() || updateDir() == "" {
		return
	}
	u := &updating
	u.Lock()
	if (u.busy || u.failed == sum) && !force {
		u.Unlock()
		return
	}
	u.busy = true
	u.Unlock()
	defer func() { u.Lock(); u.busy = false; u.Unlock() }()

	for !force && !a.idle() {
		select {
		case <-a.ctx.Done():
			return
		case <-time.After(20 * time.Second):
		}
	}
	log.Print("updating")
	if err := a.fetchNewer(sum); err != nil {
		log.Printf("update failed: %v", err)
		u.Lock()
		u.failed = sum
		u.Unlock()
		return
	}
	if !force && !a.idle() { // someone came meanwhile; it is used at the next start
		go a.update(sum, false)
		return
	}
	platformStop()
	os.WriteFile(triesPath(), []byte("1"), 0o600)
	handOver(installedPath())
}

// idle: nothing would be cut short.
func (a *agent) idle() bool {
	return terms.count() == 0 && !platformBusy() && len(a.fsSlots) == 0 && a.shells() == 0
}

func (a *agent) shells() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.sessions)
}

func (a *agent) fetchNewer(sum string) error {
	if err := os.MkdirAll(updateDir(), 0o700); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(a.ctx, 10*time.Minute)
	defer cancel()
	url := strings.TrimSuffix(a.transferURL, "/agent/v1/transfer/") + "/api/v1/agent/download/" + agentKind
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := hubClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	f, err := os.CreateTemp(updateDir(), "new-*"+filepath.Ext(agentProgram))
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, 200<<20))
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if hex.EncodeToString(h.Sum(nil)) != sum {
		return errors.New("what arrived isn't what the hub promised")
	}
	if err := os.Chmod(f.Name(), 0o700); err != nil {
		return err
	}
	if out, err := exec.CommandContext(ctx, f.Name(), "version").Output(); err != nil || !strings.HasPrefix(string(out), "labhub-agent ") {
		return fmt.Errorf("it doesn't run here: %v", err)
	}
	return placeNewer(f.Name())
}

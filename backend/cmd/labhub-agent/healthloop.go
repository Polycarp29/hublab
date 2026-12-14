package main

import (
	"context"
	"labhub/internal/proto"
	"os"
	"os/exec"
	"sync"
	"time"
)

// Things that change slowly, or cost more to find out. They are looked up
// aside, so that they never hold up the regular measurements.

var health struct {
	sync.Mutex
	busy       bool
	at, slowAt time.Time
	h          *proto.Health
}

const (
	healthEvery = 30 * time.Second
	slowEvery   = 30 * time.Minute
)

// currentHealth is the latest there is; nil at first.
func currentHealth() *proto.Health {
	s := &health
	s.Lock()
	defer s.Unlock()
	if !s.busy && time.Since(s.at) > healthEvery {
		s.busy = true
		old, slow := s.h, time.Since(s.slowAt) > slowEvery
		go func() {
			h := lookHealth(old, slow)
			s.Lock()
			s.h, s.at, s.busy = h, time.Now(), false
			if slow {
				s.slowAt = s.at
			}
			s.Unlock()
		}()
	}
	return s.h
}

// output runs a program that may take a while, in plain English.
func output(limit time.Duration, name string, args ...string) (string, error) {
	p, err := exec.LookPath(name)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, p, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	cmd.WaitDelay = time.Second
	b, err := cmd.CombinedOutput()
	return string(b), err
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

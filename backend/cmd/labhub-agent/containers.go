//go:build linux

package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"

	"labhub/internal/proto"
)

// Containers, through the docker or podman program.

var (
	errContainersDown = errors.New("Docker is installed, but isn't running")
)

var containerName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

func engine() string { return findProgram("docker", "podman") }

// runEngine runs it as whoever we are.
func runEngine(limit time.Duration, args ...string) (string, error) {
	p := engine()
	if p == "" {
		return "", errNoContainers
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	out, err := exec.CommandContext(ctx, p, args...).CombinedOutput()
	if ctx.Err() != nil {
		return "", errors.New("it is taking too long; check again in a while")
	}
	if err != nil {
		msg := strings.TrimSpace(string(out))
		switch {
		case strings.Contains(msg, "permission denied"):
			return "", errNotMine
		case strings.Contains(msg, "Cannot connect to the Docker daemon"):
			return "", errContainersDown
		case msg != "":
			line, _, _ := strings.Cut(msg, "\n")
			return "", errors.New(strings.TrimPrefix(line, "Error response from daemon: "))
		}
		return "", err
	}
	return string(out), nil
}

// containerArgs checks a request and turns it into docker's arguments.
func containerArgs(action, name string) ([]string, error) {
	if action == "list" {
		return []string{"ps", "-a", "--no-trunc", "--format", "{{json .}}"}, nil
	}
	if action == "stats" {
		return []string{"stats", "--no-stream", "--format", "{{json .}}"}, nil
	}
	if !containerName.MatchString(name) {
		return nil, errors.New("that isn't the name of a container")
	}
	switch {
	case slices.Contains([]string{"start", "stop", "restart"}, action):
		return []string{action, name}, nil
	case action == "logs":
		return []string{"logs", "--tail", "400", "--timestamps", name}, nil
	}
	return nil, errors.New("that isn't something labhub can do")
}

func containers(action, name string) (string, error) {
	args, err := containerArgs(action, name)
	if err != nil {
		return "", err
	}
	out, err := runEngine(90*time.Second, args...)
	if errors.Is(err, errNotMine) && os.Getuid() != 0 {
		return helper(100*time.Second, "container", action, name)
	}
	return out, err
}

func listContainers() ([]proto.Container, error) {
	text, err := containers("list", "-")
	if err != nil {
		return nil, err
	}
	return parseContainers(text), nil
}

func parseContainers(text string) []proto.Container {
	out := []proto.Container{}
	for line := range strings.Lines(text) {
		var c struct{ ID, Image, State, Status, Ports string }
		var names struct{ Names any }
		if json.Unmarshal([]byte(line), &c) != nil || json.Unmarshal([]byte(line), &names) != nil {
			// podman gives other shapes for some of these
			var alt struct{ ID, Id, Image, State, Status string }
			if json.Unmarshal([]byte(line), &alt) != nil {
				continue
			}
			c.ID, c.Image, c.State, c.Status = alt.ID+alt.Id, alt.Image, alt.State, alt.Status
		}
		name := c.ID
		switch n := names.Names.(type) {
		case string:
			name, _, _ = strings.Cut(n, ",")
		case []any:
			if len(n) > 0 {
				name, _ = n[0].(string)
			}
		}
		if len(c.Ports) > 200 {
			c.Ports = c.Ports[:200] + "…"
		}
		out = append(out, proto.Container{Name: name, Image: c.Image, State: c.State, Status: c.Status, Ports: c.Ports})
	}
	slices.SortFunc(out, func(a, b proto.Container) int { return strings.Compare(a.Name, b.Name) })
	return out
}

var ansi = regexp.MustCompile("\x1b\\[[0-9;?]*[A-Za-z]")

func containerLogs(name string) (string, error) {
	s, err := containers("logs", name)
	s = plain(s)
	// The hub takes at most 1 MB in one message, after encoding.
	if most := 250 << 10; len(s) > most {
		s = strings.ToValidUTF8(s[len(s)-most:], "")
	}
	return s, err
}

//go:build linux

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"labhub/internal/proto"
)

// Deployed apps live in a folder only the agent's user can open:
//
//	~/.labhub/apps/ID/releases/RUN-COMMIT   the code of each version
//	~/.labhub/apps/ID/current               a link to the one in use
//	~/.labhub/apps/ID/env/RUN.env           its settings
//	~/.labhub/apps/ID/shared                what is kept between versions
//
// The hub's deploy script (runner/app.go) does the work. Here is what it needs
// beyond a shell.

func appsDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".labhub")
}

// private reports whether a path is in there, also through links.
func private(path string) bool {
	dir := appsDir()
	if dir == "" {
		return false
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	// Resolve as much of it as exists.
	rest := ""
	for p := filepath.Clean(path); ; p = filepath.Dir(p) {
		if real, err := filepath.EvalSymlinks(p); err == nil {
			p = filepath.Join(real, rest)
			return p == dir || strings.HasPrefix(p, dir+"/")
		}
		if p == "/" || p == "." {
			return false
		}
		rest = filepath.Join(filepath.Base(p), rest)
	}
}

// mayBrowse checks the paths of a file operation.
func mayBrowse(req proto.FSReq) error {
	switch req.Op {
	case proto.FSList, proto.FSGet, proto.FSPut, proto.FSMkdir, proto.FSRename, proto.FSDelete, proto.FSUsage:
		if req.Path != "" && private(req.Path) || req.Op == proto.FSRename && private(req.To) {
			return errPrivate
		}
	case proto.FSTree, proto.FSHash, proto.FSSyncGet, proto.FSSyncPut:
		if private(req.Path) || req.To != "" && private(filepath.Join(req.Path, req.To)) {
			return errPrivate
		}
	}
	return nil
}

var gitRef = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,150}$`)

func git(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			line, _, _ := strings.Cut(strings.TrimSpace(string(ee.Stderr)), "\n")
			switch {
			case strings.Contains(line, "not a git repository"):
				return "", errors.New("that folder isn't a git project: run “git init” and commit your code there first")
			case strings.Contains(line, "dubious ownership"):
				return "", errors.New("that folder belongs to another user, so git won't read it")
			case line != "":
				return "", errors.New(strings.TrimPrefix(line, "fatal: "))
			}
		}
		if errors.Is(err, exec.ErrNotFound) {
			return "", errors.New("git isn't installed on this server")
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// gitInfo tells what would be deployed from a folder. ref "" = what is checked out.
func gitInfo(dir, ref string) (*proto.GitInfo, error) {
	if fi, err := os.Stat(dir); err != nil {
		return nil, err
	} else if !fi.IsDir() {
		return nil, errors.New("not a folder")
	}
	if ref == "" {
		ref = "HEAD"
	}
	if !gitRef.MatchString(ref) || strings.Contains(ref, "..") {
		return nil, errors.New("that isn't the name of a branch")
	}
	top, err := git(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return nil, err
	}
	if a, err := filepath.EvalSymlinks(dir); err == nil && a != top {
		return nil, fmt.Errorf("choose the project's own folder, %s", top)
	}
	c, err := git(dir, "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}")
	if err != nil {
		if ref == "HEAD" {
			return nil, errors.New("nothing has been committed there yet")
		}
		return nil, fmt.Errorf("there is no branch or version %q there", ref)
	}
	g := &proto.GitInfo{Commit: c}
	g.Subject, _ = git(dir, "log", "-1", "--format=%s", c)
	g.Branch, _ = git(dir, "symbolic-ref", "--short", "-q", "HEAD")
	if s, err := git(dir, "status", "--porcelain"); err == nil && s != "" {
		g.Changed = len(strings.Split(s, "\n"))
	}
	return g, nil
}

var fullCommit = regexp.MustCompile(`^[0-9a-f]{40}$`)

// sendCode streams a version's code, without its history.
func (a *agent) sendCode(dir, commit, transfer string) error {
	if !fullCommit.MatchString(commit) {
		return errors.New("that isn't a version")
	}
	cmd := exec.CommandContext(a.ctx, "git", "-C", dir, "archive", "--format=tar.gz", commit)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	// A git that fails halfway must not look like a complete file.
	body := &untilExit{Reader: out, wait: cmd.Wait}
	resp, err := a.transferHTTP("POST", transfer, io.NopCloser(body), -1)
	if err != nil {
		cmd.Process.Kill()
		body.finish()
		return err
	}
	return resp.Body.Close()
}

type untilExit struct {
	io.Reader
	wait func() error
	done bool
	err  error
}

func (u *untilExit) finish() error {
	if !u.done {
		u.done, u.err = true, u.wait()
	}
	return u.err
}

func (u *untilExit) Read(p []byte) (int, error) {
	n, err := u.Reader.Read(p)
	if err == io.EOF {
		if werr := u.finish(); werr != nil {
			return n, fmt.Errorf("git: %w", werr)
		}
	}
	return n, err
}

var appUnit = regexp.MustCompile(`^([0-9]{1,18})/([0-9]{1,18})$`)

// receiveCode saves code that is about to be deployed: unit is APP/RUN.
func (a *agent) receiveCode(unit, transfer string) error {
	m := appUnit.FindStringSubmatch(unit)
	if m == nil || appsDir() == "" {
		return errors.New("that isn't an app")
	}
	dir := filepath.Join(appsDir(), "apps", m[1])
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// Also if someone made it before.
	for _, d := range []string{appsDir(), filepath.Dir(dir), dir} {
		if err := os.Chmod(d, 0o700); err != nil {
			return err
		}
	}
	path := filepath.Join(dir, "code-"+m[2]+".tar.gz")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	resp, err := a.transferHTTP("GET", transfer, nil, 0)
	if err == nil {
		_, err = io.Copy(f, resp.Body)
		resp.Body.Close()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(path)
	}
	return err
}

// binds reads "docker compose config --format json" and prints which folders
// of the code in dir the app writes to: "keep PATH" for those that hold only
// data, "warn PATH" for those with code in them.
func binds(in io.Reader, out io.Writer, dir string) error {
	var c struct {
		Services map[string]struct {
			Volumes []struct {
				Type, Source string
				ReadOnly     bool `json:"read_only"`
			}
		}
	}
	if err := json.NewDecoder(in).Decode(&c); err != nil {
		return err
	}
	dir = filepath.Clean(dir)
	seen := map[string]bool{}
	for _, s := range c.Services {
		for _, v := range s.Volumes {
			rel, err := filepath.Rel(dir, v.Source)
			if v.Type != "bind" || v.ReadOnly || err != nil || !filepath.IsLocal(rel) || rel == "." || seen[rel] {
				continue
			}
			seen[rel] = true
			fi, err := os.Stat(v.Source)
			switch {
			case errors.Is(err, os.ErrNotExist):
				fmt.Fprintln(out, "keep", rel)
			case err == nil && fi.IsDir() && onlyPlaceholders(v.Source):
				fmt.Fprintln(out, "keep", rel)
			case err == nil && fi.IsDir():
				fmt.Fprintln(out, "warn", rel)
			}
		}
	}
	return nil
}

func onlyPlaceholders(dir string) bool {
	entries, err := os.ReadDir(dir)
	for _, e := range entries {
		switch e.Name() {
		case ".gitkeep", ".gitignore", ".keep", "README.md":
		default:
			return false
		}
	}
	return err == nil
}

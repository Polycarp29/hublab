package runner

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"labhub/internal/agentgw"
	"labhub/internal/proto"
	"labhub/internal/store"
)

// Where a project's code comes from.
const (
	FromPlace  = ""       // it is already on the server, as a git checkout
	FromFolder = "folder" // a git project on this or another server, such as someone's laptop
	FromRepo   = "repo"   // a git address
)

var projectName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,60}$`)
var repoURL = regexp.MustCompile(`^(https://|ssh://|git@)[A-Za-z0-9@:._~/+-]{3,300}$`)
var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

func (d *Deploy) checkApp() error {
	switch d.Source {
	case FromFolder:
		if !strings.HasPrefix(d.Folder, "/") || path.Clean(d.Folder) != d.Folder || d.Folder == "/" || strings.ContainsAny(d.Folder, "\x00\n") || d.FromServer == "" {
			return errors.New("choose the project's folder")
		}
	case FromRepo:
		if !repoURL.MatchString(d.Repo) {
			return errors.New("the address must look like https://github.com/me/project.git or git@github.com:me/project.git")
		}
	default:
		return errors.New("say where the code comes from")
	}
	if d.Project != "" && !projectName.MatchString(d.Project) {
		return errors.New("the Docker project name: small letters, digits, - and _")
	}
	var keep []string
	for _, k := range d.Keep {
		k = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(k), "./"))
		if k = strings.TrimSuffix(k, "/"); k == "" {
			continue
		}
		if !filepath.IsLocal(k) || path.Clean(k) != k || k == "." || k == ".env" || len(k) > 200 || strings.ContainsAny(k, "\x00\n") {
			return fmt.Errorf("%q isn't a folder inside the project", k)
		}
		keep = append(keep, k)
	}
	if len(keep) > 30 {
		return errors.New("that is too many folders to keep")
	}
	d.Keep = keep
	return nil
}

// CheckEnv reports what is wrong with an app's settings (KEY=value lines).
func CheckEnv(text string) error {
	if len(text) > 64<<10 || strings.ContainsRune(text, 0) {
		return errors.New("that is too long")
	}
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, _, ok := strings.Cut(strings.TrimPrefix(line, "export "), "=")
		if !ok || !envName.MatchString(strings.TrimSpace(k)) {
			return fmt.Errorf("line %d should look like NAME=value", i+1)
		}
	}
	return nil
}

func eachEnv(text string, f func(k, v string)) {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if k, v, ok := strings.Cut(strings.TrimPrefix(line, "export "), "="); ok && !strings.HasPrefix(line, "#") {
			f(strings.TrimSpace(k), strings.Trim(strings.TrimSpace(v), `"'`))
		}
	}
}

// EnvNames lists what is set, without the values.
func EnvNames(text string) []string {
	out := []string{}
	eachEnv(text, func(k, _ string) { out = append(out, k) })
	return out
}

// mask hides an app's secrets in what it prints.
func mask(out, env string) string {
	eachEnv(env, func(_, v string) {
		if len(v) >= 6 && v != "localhost" && v != "production" && v != "development" {
			out = strings.ReplaceAll(out, v, "••••••")
		}
	})
	return out
}

func about(job int64) string { return fmt.Sprintf("app %d", job) }

// Env is a job's settings.
func (m *Manager) Env(j *store.Job) (string, error) { return m.box.Open(j.Env, about(j.ID)) }

func (m *Manager) SetEnv(ctx context.Context, j *store.Job, text string) error {
	var sealed []byte
	if strings.TrimSpace(text) != "" {
		sealed = m.box.Seal(text, about(j.ID))
	}
	return m.st.SetJobEnv(ctx, j.ID, sealed)
}

// Look tells what a folder on a server would deploy.
func (m *Manager) Look(ctx context.Context, server, folder, ref string) (*proto.GitInfo, error) {
	if err := m.ready(server); err != nil {
		return nil, fmt.Errorf("%s: %w", server, err)
	}
	if err := m.gw.Supports(server, proto.FeatureApps); err != nil {
		return nil, fmt.Errorf("%s: %w", server, err)
	}
	b, err := m.gw.FS(ctx, server, proto.FSReq{Op: proto.FSGitInfo, Path: folder, Unit: ref})
	if err != nil {
		var fe *agentgw.FSError
		if errors.As(err, &fe) {
			return nil, fmt.Errorf("%s on %s: %s", folder, server, fe.Msg)
		}
		return nil, fmt.Errorf("%s: %w", server, err)
	}
	var g proto.GitInfo
	if json.Unmarshal(b, &g) != nil || !commitID.MatchString(g.Commit) {
		return nil, errors.New("the server sent something that makes no sense")
	}
	return &g, nil
}

// sendCode copies a version of the code from one server to another.
func (m *Manager) sendCode(ctx context.Context, from, folder, commit, to, unit string) (int64, error) {
	pr, pw := io.Pipe()
	count := &counter{r: pr}
	saved := make(chan error, 1)
	started := false
	err := m.gw.Fetch(ctx, from, proto.FSReq{Op: proto.FSGitArchive, Path: folder, Unit: commit}, func(int64) io.Writer {
		started = true
		go func() {
			err := m.gw.Push(ctx, to, proto.FSReq{Op: proto.FSAppPut, Unit: unit}, -1, count)
			pr.CloseWithError(err)
			saved <- err
		}()
		return pw
	})
	if !started {
		return 0, err
	}
	pw.CloseWithError(err)
	if serr := <-saved; serr != nil && err == nil {
		err = serr
	}
	return count.n, err
}

type counter struct {
	r io.Reader
	n int64
}

func (c *counter) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

// prepareApp gets an app's code onto its server and returns the script that does the rest.
func (m *Manager) prepareApp(ctx context.Context, j *store.Job, d Deploy, r *run, to string, quiet bool, env string) (string, error) {
	if err := m.ready(r.Server); err != nil {
		return "", err
	}
	if err := m.gw.Supports(r.Server, proto.FeatureApps); err != nil {
		return "", err
	}
	commit := to
	if d.Source == FromFolder && !(to != "" && m.hasVersion(ctx, j.ID, r.Server, to)) {
		ref := d.Branch
		if to != "" {
			ref = to
		}
		g, err := m.Look(ctx, d.FromServer, d.Folder, ref)
		if err != nil {
			return "", err
		}
		commit = g.Commit
		r.print("== Sending the code from %s\n%s %s\n", d.FromServer, commit[:7], g.Subject)
		if g.Changed > 0 && to == "" {
			r.print("Not included: %d changed files that aren't committed.\n", g.Changed)
		}
		n, err := m.sendCode(ctx, d.FromServer, d.Folder, commit, r.Server, fmt.Sprintf("%d/%d", j.ID, r.ID))
		if err != nil {
			return "", fmt.Errorf("could not send the code: %w", err)
		}
		r.print("Sent %.1f MB.\n", float64(n)/1e6)
	}
	return d.appScript(j.ID, r.ID, commit, quiet, env), nil
}

// hasVersion: an app's server still has that version's code, so the laptop it came from may be off.
func (m *Manager) hasVersion(ctx context.Context, job int64, server, commit string) bool {
	state, err := m.carryOut(ctx, &run{Run: store.Run{Server: server}}, fmt.Sprintf("ls -d \"$HOME/.labhub/apps/%d/releases/\"*-%s/ >/dev/null", job, commit[:12]))
	return err == nil && state.Exit == 0
}

func (r *run) print(format string, args ...any) {
	r.mu.Lock()
	r.out += fmt.Sprintf(format, args...)
	r.mu.Unlock()
}

func (d Deploy) project(job int64) string {
	if d.Project != "" {
		return d.Project
	}
	return fmt.Sprintf("labhub-app-%d", job)
}

func (d Deploy) appScript(job, run int64, commit string, onlyNew bool, env string) string {
	flag := func(b bool) string {
		if b {
			return "1"
		}
		return ""
	}
	command := strings.TrimSpace(d.Command)
	docker := command == "" || strings.Contains(command, "docker")
	if command == "" {
		command = "docker compose up -d --build"
	}
	if d.Source == FromFolder {
		onlyNew = false // the hub has seen to that
	}
	return fmt.Sprintf("APP=%d\nRUN=%d\nCOMMIT=%s\nREPO=%s\nBRANCH=%s\nHEALTH=%s\nUNDO=%s\nONLYNEW=%s\nDOCKER=%s\nKEEP=%s\nENV64=%s\nexport COMPOSE_PROJECT_NAME=%s\n",
		job, run, quote(commit), quote(map[bool]string{true: d.Repo}[d.Source == FromRepo]), quote(d.Branch), quote(d.Health), flag(d.Undo), flag(onlyNew), flag(docker), quote(strings.Join(d.Keep, "\n")),
		quote(base64.StdEncoding.EncodeToString([]byte(env))), quote(d.project(job))) +
		"build() ( set -e\ncd \"$1\"\n" + command + "\n)\n" + appScript
}

const appScript = `
say() { printf '\n== %s\n' "$*"; }
fail() { printf '\nlabhub: %s\n' "$*"; exit 1; }
healthy() {
  [ -n "$HEALTH" ] || return 0
  say "Checking $HEALTH"
  for i in $(seq 1 30); do
    if curl -fsSL -m 5 -o /dev/null "$HEALTH" 2>/dev/null; then echo "It answers."; return 0; fi
    sleep 2
  done
  echo "It didn't answer within a minute:"; curl -sSL -m 5 -o /dev/null -w 'HTTP status %{http_code}\n' "$HEALTH"
  return 1
}
# what an app keeps between its versions
keep() {
  case "$1" in ''|/*|..|../*|*/..|*/../*) return 0;; esac
  local from="$rel/$1" to="$BASE/shared/$1"
  [ -L "$from" ] && return 0
  if [ ! -e "$to" ]; then
    mkdir -p "$(dirname "$to")"
    if [ -e "$from" ]; then cp -a "$from" "$to"; else mkdir -p "$to"; fi
  fi
  mkdir -p "$(dirname "$from")" && rm -rf "$from" && ln -s "$to" "$from"
  echo "Kept between versions: $1"
}
main() {
  BASE="$HOME/.labhub/apps/$APP"
  umask 077; mkdir -p "$BASE/releases" "$BASE/shared" "$BASE/env"; umask 022
  chmod 700 "$HOME/.labhub" "$HOME/.labhub/apps" "$BASE" "$BASE/env" || fail "could not make a private folder for the app."
  code="$BASE/code-$RUN.tar.gz"
  trap 'rm -rf "$code" "$BASE/fetch-$RUN"' EXIT
  [ -z "$HEALTH" ] || command -v curl >/dev/null || fail "curl isn't installed on this server, so the address can't be checked."
  if [ -n "$DOCKER" ]; then
    command -v docker >/dev/null || fail "Docker isn't installed on this server."
    docker info >/dev/null 2>&1 || fail "labhub may not use Docker on this server. Run there once: sudo usermod -aG docker $(id -un) && sudo systemctl restart labhub-agent"
    docker compose version >/dev/null 2>&1 || fail "Docker's “compose” part isn't installed on this server."
  fi
  old=$(readlink "$BASE/current" 2>/dev/null); oldc=
  [ -z "$old" ] || oldc=$(cat "$old.commit" 2>/dev/null)

  # an earlier version that is still here
  rel=
  if [ -n "$COMMIT" ]; then for r in "$BASE"/releases/*-"$(printf %.12s "$COMMIT")"; do [ -d "$r" ] && rel=$r; done; fi
  if [ -n "$rel" ] && [ ! -e "$code" ]; then say "Using the copy that is already here"
  else
    if [ -n "$REPO" ]; then
      command -v git >/dev/null || fail "git isn't installed on this server."
      if [ -n "$ONLYNEW" ]; then
        new=$(git ls-remote "$REPO" "${BRANCH:-HEAD}" </dev/null 2>/dev/null | head -1 | cut -f1)
        if [ -z "$new" ] || [ "$new" = "$(cat "$BASE/tried" 2>/dev/null)" ]; then exit 90; fi
      fi
      say "Getting the code"
      if [ -n "$COMMIT" ]; then
        git clone -q "$REPO" "$BASE/fetch-$RUN" </dev/null && git -C "$BASE/fetch-$RUN" -c advice.detachedHead=false checkout -q "$COMMIT" || fail "could not get that version."
      else
        git clone -q --depth 1 ${BRANCH:+-b "$BRANCH"} "$REPO" "$BASE/fetch-$RUN" </dev/null || fail "could not get the code. Can $(id -un) reach $REPO from this server?"
        COMMIT=$(git -C "$BASE/fetch-$RUN" rev-parse HEAD)
      fi
      git -C "$BASE/fetch-$RUN" log -1 --format='%h %s'
      git -C "$BASE/fetch-$RUN" archive --format=tar.gz HEAD > "$code" || fail "could not unpack the code."
    fi
    [ -s "$code" ] || fail "the code didn't arrive."
    rel="$BASE/releases/$RUN-$(printf %.12s "$COMMIT")"
    mkdir -p "$rel" && tar -xzf "$code" -C "$rel" --no-same-owner || fail "could not unpack the code. Is the disk full?"
    echo "$COMMIT" > "$rel.commit"
  fi
  echo "$COMMIT" > "$BASE/tried"
  echo "labhub-commits ${oldc:-0000000000000000000000000000000000000000} $COMMIT"

  if [ -n "$ENV64" ]; then
    (umask 077; printf %s "$ENV64" | base64 -d > "$BASE/env/$RUN.env") && rm -rf "$rel/.env" && ln -s "$BASE/env/$RUN.env" "$rel/.env" || fail "could not save the app's settings."
    echo "Settings added ($(grep -c '^[A-Za-z_]' "$BASE/env/$RUN.env") of them)."
  elif [ ! -e "$rel/.env" ]; then rm -f "$rel/.env"; fi
  while IFS= read -r k; do [ -z "$k" ] || keep "$k"; done <<KEEPLIST
$KEEP
KEEPLIST
  if [ -n "$DOCKER" ] && [ -x "$LABHUB_BIN" ]; then
    while read -r what k; do
      if [ "$what" = keep ]; then keep "$k"
      elif [ "$what" = warn ]; then echo "Note: the app can write to $k, which is part of its code. What it writes there doesn't carry over to the next version. If that matters, add $k to what is kept between versions."; fi
    done <<BINDS
$(cd "$rel" && docker compose config --format json 2>/dev/null | "$LABHUB_BIN" binds "$rel" 2>/dev/null)
BINDS
  fi

  say "Building and starting"
  if build "$rel" </dev/null && healthy; then
    ln -sfn "$rel" "$BASE/current.new" && mv -T "$BASE/current.new" "$BASE/current"
    # the newest five stay, and the one in use
    ls -1dt "$BASE"/releases/*/ | tail -n +6 | while IFS= read -r r; do r=${r%/}; [ "$r" = "$rel" ] || rm -rf "$r" "$r.commit"; done
    ls -1t "$BASE"/env/*.env 2>/dev/null | tail -n +11 | while IFS= read -r e; do rm -f "$e"; done
    say "Done: $(printf %.7s "$COMMIT") is live"; exit 0
  fi
  if [ -z "$UNDO" ] || [ -z "$old" ] || [ ! -d "$old" ] || [ "$old" = "$rel" ]; then fail "it didn't work."; fi
  say "That didn't work. Going back to $(printf %.7s "$oldc")"
  if build "$old" </dev/null && healthy; then printf '\nlabhub: the new version did not work; the previous one is running again.\n'; exit 91; fi
  fail "the previous version doesn't work now either. It needs a look."
}
main
`

// TakeDown stops an app and removes its code from the server. Its data stays:
// Docker's volumes, and what it kept between versions.
func (m *Manager) TakeDown(ctx context.Context, j *store.Job) error {
	var d Deploy
	if err := json.Unmarshal([]byte(j.Spec), &d); err != nil {
		return err
	}
	if d.Source == FromPlace {
		return errors.New("this project was already on the server; labhub won't remove it")
	}
	server := Servers(j)[0]
	script := fmt.Sprintf("APP=%d\nexport COMPOSE_PROJECT_NAME=%s\n", j.ID, quote(d.project(j.ID))) + `
main() {
  BASE="$HOME/.labhub/apps/$APP"
  if [ -d "$BASE/current/" ] && command -v docker >/dev/null; then (cd "$BASE/current/" && docker compose down </dev/null) || { echo "labhub: it could not be stopped."; exit 1; }; fi
  rm -rf "$BASE/releases" "$BASE/env" "$BASE/current" "$BASE/tried" "$BASE"/code-*.tar.gz
  rmdir "$BASE/shared" "$BASE" 2>/dev/null
  exit 0
}
main
`
	r := &run{Run: store.Run{Server: server}}
	state, err := m.carryOut(ctx, r, script)
	if err == nil && state.Exit != 0 {
		line := strings.TrimSpace(r.out)
		err = errors.New(line[max(0, len(line)-300):])
	}
	return err
}

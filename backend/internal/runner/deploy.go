package runner

import (
	"errors"
	"net/url"
	"path"
	"regexp"
	"strings"
)

// Deploy is the spec of a "deploy" job.
type Deploy struct {
	Folder  string `json:"folder"`  // the project, a git checkout
	Branch  string `json:"branch"`  // "" = the one it is on
	Command string `json:"command"` // "" = docker compose up -d --build
	Health  string `json:"health"`  // address to try afterwards, from the server; may be empty
	Undo    bool   `json:"undo"`    // go back if it doesn't work
	Auto    bool   `json:"auto"`    // when there is something new

	// An app of which labhub keeps the code itself (see app.go). Folder is then on FromServer.
	Source     string   `json:"source"`
	FromServer string   `json:"from_server"`
	Repo       string   `json:"repo"`
	Project    string   `json:"project"` // Docker project name; "" = one of its own
	Keep       []string `json:"keep"`    // folders that stay between versions
}

// Script is the spec of a "script" job.
type Script struct {
	Text string `json:"text"`
}

var branchName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,150}$`)
var commitID = regexp.MustCompile(`^[0-9a-f]{40}$`)

func (d *Deploy) Check() error {
	d.Folder = strings.TrimSpace(d.Folder)
	if d.Source != FromPlace {
		if err := d.checkApp(); err != nil {
			return err
		}
	} else if !strings.HasPrefix(d.Folder, "/") || path.Clean(d.Folder) != d.Folder || d.Folder == "/" || strings.ContainsAny(d.Folder, "\x00\n") {
		return errors.New("choose the project's folder")
	}
	if d.Branch != "" && (!branchName.MatchString(d.Branch) || strings.Contains(d.Branch, "..")) {
		return errors.New("that isn't the name of a branch")
	}
	if len(d.Command) > 4000 || strings.ContainsRune(d.Command, 0) {
		return errors.New("the command is too long")
	}
	if d.Health != "" {
		u, err := url.Parse(d.Health)
		if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" || len(d.Health) > 500 || strings.ContainsAny(d.Health, " \n\t") {
			return errors.New("the address to check must start with http:// or https://")
		}
	}
	return nil
}

// quote makes a value safe to put in a shell script.
func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// exit codes of the deploy script
const (
	exitNothing = 90 // nothing new
	exitUndone  = 91 // it didn't work; the previous version is back
)

// script to deploy. to is a commit to go back to, or "". onlyNew stops if there is nothing to do.
func (d Deploy) script(to string, onlyNew bool) string {
	flag := func(b bool) string {
		if b {
			return "1"
		}
		return ""
	}
	command := strings.TrimSpace(d.Command)
	if command == "" {
		command = "docker compose up -d --build"
	}
	// All in one function, so that nothing in it can eat the rest of the script from stdin.
	return "FOLDER=" + quote(d.Folder) + "\nBRANCH=" + quote(d.Branch) + "\nHEALTH=" + quote(d.Health) + "\nUNDO=" + flag(d.Undo) + "\nTO=" + quote(to) + "\nONLYNEW=" + flag(onlyNew) +
		"\nbuild() ( set -e\ncd \"$FOLDER\"\n" + command + "\n)\n" + deployScript
}

const deployScript = `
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
main() {
  command -v git >/dev/null || fail "git isn't installed on this server."
  [ -z "$HEALTH" ] || command -v curl >/dev/null || fail "curl isn't installed on this server, so the address can't be checked."
  cd "$FOLDER" 2>/dev/null || fail "there is no folder $FOLDER, or labhub may not open it."
  git rev-parse --git-dir >/dev/null 2>&1 || fail "$FOLDER isn't a git project, or labhub may not read it: $(git rev-parse --git-dir 2>&1 | head -1)"
  on=$(git symbolic-ref --short -q HEAD) || fail "the project isn't on a branch. Run 'git checkout main' there first."
  [ -z "$BRANCH" ] || [ "$on" = "$BRANCH" ] || fail "the project is on branch $on, not $BRANCH. Run 'git checkout $BRANCH' there first."
  old=$(git rev-parse HEAD)
  [ -n "$ONLYNEW" ] || say "Getting the latest code ($on)"
  git fetch -q origin "$on" </dev/null || fail "could not get the code. Can $(id -un) reach the repository from this server?"
  new=$(git rev-parse FETCH_HEAD)
  if [ -n "$ONLYNEW" ]; then
    # nothing new, or it was tried already
    if [ "$old" = "$new" ] || [ "$(cat "$(git rev-parse --git-dir)/labhub-tried" 2>/dev/null)" = "$new" ]; then exit 90; fi
  fi
  [ -z "$(git status --porcelain --untracked-files=no)" ] || { git status --short --untracked-files=no | head -10; fail "files were changed on the server. Commit or undo those first, so nothing is lost."; }
  if [ -n "$TO" ]; then
    git cat-file -e "$TO^{commit}" 2>/dev/null || fail "that version is no longer there."
    git merge-base --is-ancestor "$old" "$new" || fail "this project has commits that were never pushed. Going back would lose them."
    new=$TO
  else
    git merge-base --is-ancestor "$old" "$new" || fail "the code on the server and in the repository have gone different ways. Sort that out in a terminal first."
  fi
  echo "labhub-commits $old $new"
  echo "$new" > "$(git rev-parse --git-dir)/labhub-tried"
  if [ "$old" = "$new" ]; then echo "Already the latest: $(git log -1 --format='%h %s')"
  else
    [ -n "$TO" ] || git log --oneline --no-decorate -15 "$old..$new"
    git reset -q --hard "$new" || fail "could not change to that version."
  fi
  git submodule update -q --init --recursive </dev/null 2>/dev/null
  say "Building and starting"
  if build </dev/null && healthy; then say "Done: $(git log -1 --format='%h %s')"; exit 0; fi
  if [ -z "$UNDO" ] || [ "$old" = "$new" ]; then fail "it didn't work."; fi
  say "That didn't work. Going back to $(git log -1 --format='%h %s' "$old")"
  git reset -q --hard "$old"
  if build </dev/null && healthy; then printf '\nlabhub: the new version did not work; the previous one is running again.\n'; exit 91; fi
  fail "the previous version doesn't work now either. It needs a look."
}
main
`

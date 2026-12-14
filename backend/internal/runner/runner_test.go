package runner

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDue(t *testing.T) {
	at := func(s string) time.Time {
		x, err := time.ParseInLocation("2006-01-02 15:04", s, time.Local)
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	for _, c := range []struct {
		s, last, now string
		want         bool
	}{
		{"", "2026-01-01 00:00", "2026-01-09 00:00", false},
		{"every:15", "2026-01-01 00:00", "2026-01-01 00:14", false},
		{"every:15", "2026-01-01 00:00", "2026-01-01 00:15", true},
		{"daily:02:30", "2026-01-01 12:00", "2026-01-02 02:29", false},
		{"daily:02:30", "2026-01-01 12:00", "2026-01-02 02:30", true},
		{"daily:02:30", "2026-01-02 02:30", "2026-01-02 02:31", false},
		{"daily:02:30", "2026-01-01 02:31", "2026-01-03 09:00", true}, // missed while off
		{"weekly:1:08:00", "2026-01-05 08:01", "2026-01-11 23:00", false},
		{"weekly:1:08:00", "2026-01-05 08:01", "2026-01-12 08:00", true}, // a Monday
	} {
		if got := due(c.s, at(c.last), at(c.now)); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
	for s, ok := range map[string]bool{"": true, "every:5": true, "every:1": false, "every:x": false, "daily:25:00": false, "daily:": false, "weekly:7:08:00": false, "weekly:0:08:00": true, "hourly": false} {
		if (CheckSchedule(s) == nil) != ok {
			t.Errorf("%q", s)
		}
	}
}

func TestDeployCheck(t *testing.T) {
	for _, d := range []Deploy{{Folder: ""}, {Folder: "/"}, {Folder: "x"}, {Folder: "/a/../b"}, {Folder: "/a", Branch: "-x"}, {Folder: "/a", Branch: "a..b"}, {Folder: "/a", Health: "file:///etc/passwd"}, {Folder: "/a", Health: "http://x y"}} {
		if d.Check() == nil {
			t.Errorf("%+v", d)
		}
	}
}

// The script itself, on real repositories.
func TestDeployScript(t *testing.T) {
	for _, p := range []string{"git", "bash"} {
		if _, err := exec.LookPath(p); err != nil {
			t.Skip(p)
		}
	}
	base := t.TempDir()
	env := append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t", "GIT_CONFIG_GLOBAL=/dev/null", "HOME="+base)
	sh := func(s string) string {
		c := exec.Command("bash", "-ec", s)
		c.Dir, c.Env = base, env
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", s, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	sh(`git init -q -b main dev && cd dev && echo 1 > v && git add v && git commit -qm one && cd .. && git clone -q --bare dev hub.git && cd dev && git remote add origin ../hub.git && cd .. && git clone -q hub.git "it's live"`)
	live := filepath.Join(base, "it's live")
	push := func(v string) string {
		return sh(`cd dev && echo ` + v + ` > v && git commit -qam ` + v + ` && git push -q origin main && git rev-parse HEAD`)
	}
	d := Deploy{Folder: live, Branch: "main", Undo: true, Command: `cat v > ../running; grep -qv bad v`}
	run := func(d Deploy, to string, only bool) (int, string) {
		c := exec.Command("bash", "-s")
		c.Env, c.Stdin = env, strings.NewReader(d.script(to, only))
		out, _ := c.CombinedOutput()
		return c.ProcessState.ExitCode(), string(out)
	}
	running := func() string { return sh(`cat running`) }
	one := sh(`cd dev && git rev-parse HEAD`)

	if code, out := run(d, "", true); code != exitNothing {
		t.Fatalf("nothing new: %d\n%s", code, out)
	}
	two := push("2")
	code, out := run(d, "", true)
	if c := commits.FindStringSubmatch(out); code != 0 || running() != "2" || c == nil || c[1] != one || c[2] != two {
		t.Fatalf("deploy: %d\n%s", code, out)
	}
	bad := push("bad")
	if code, out := run(d, "", false); code != exitUndone || running() != "2" || sh(`cd "it's live" && git rev-parse HEAD`) != two {
		t.Fatalf("undo: %d\n%s", code, out)
	}
	if code, _ := run(d, "", true); code != exitNothing {
		t.Fatal("tried a version that failed again by itself")
	}
	noUndo := d
	noUndo.Undo = false
	if code, out := run(noUndo, "", false); code != 1 || sh(`cd "it's live" && git rev-parse HEAD`) != bad {
		t.Fatalf("no undo: %d\n%s", code, out)
	}
	if code, out := run(d, one, false); code != 0 || running() != "1" {
		t.Fatalf("back: %d\n%s", code, out)
	}
	// work that isn't in the repository is never lost
	sh(`echo mine > "it's live/v"`)
	if code, out := run(d, "", false); code != 1 || !strings.Contains(out, "were changed on the server") || sh(`cat "it's live/v"`) != "mine" {
		t.Fatalf("changed files: %d\n%s", code, out)
	}
	sh(`cd "it's live" && git commit -qam local`)
	for _, to := range []string{"", one} {
		if code, out := run(d, to, false); code != 1 || sh(`cat "it's live/v"`) != "mine" {
			t.Fatalf("unpushed commit: %d\n%s", code, out)
		}
	}
	if code, out := run(Deploy{Folder: base + "/nope"}, "", false); code != 1 || !strings.Contains(out, "there is no folder") {
		t.Fatalf("%d %s", code, out)
	}
	other := d
	other.Branch = "dev"
	if code, out := run(other, "", false); code != 1 || !strings.Contains(out, "is on branch main") {
		t.Fatalf("%d %s", code, out)
	}
}

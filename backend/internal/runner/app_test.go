package runner

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestAppCheck(t *testing.T) {
	ok := Deploy{Source: FromRepo, Repo: "git@github.com:me/x.git"}
	if err := ok.Check(); err != nil {
		t.Fatal(err)
	}
	for _, d := range []Deploy{{Source: "x"}, {Source: FromFolder, Folder: "/a"}, {Source: FromRepo, Repo: "--upload-pack=x"}, {Source: FromRepo, Repo: "https://a b"}, {Source: FromRepo, Repo: "ext::sh -c x"},
		{Source: FromRepo, Repo: ok.Repo, Project: "-x"}, {Source: FromRepo, Repo: ok.Repo, Keep: []string{"../x"}}, {Source: FromRepo, Repo: ok.Repo, Keep: []string{"/etc"}}, {Source: FromRepo, Repo: ok.Repo, Keep: []string{".env"}}} {
		if d.Check() == nil {
			t.Errorf("%+v", d)
		}
	}
	for s, want := range map[string]bool{"": true, "A=1\n# x\n\nexport B_2='y z'": true, "A": false, "1A=2": false, "A B=1": false} {
		if (CheckEnv(s) == nil) != want {
			t.Errorf("%q", s)
		}
	}
	if got := mask("pw is hunter22, mode production", "PW=\"hunter22\"\nM=production\nS=ab"); got != "pw is ••••••, mode production" {
		t.Error(got)
	}
}

func TestAppScript(t *testing.T) {
	for _, p := range []string{"git", "bash", "tar", "base64"} {
		if _, err := exec.LookPath(p); err != nil {
			t.Skip(p)
		}
	}
	home := t.TempDir()
	env := append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t", "GIT_CONFIG_GLOBAL=/dev/null", "HOME="+home)
	sh := func(s string) string {
		c := exec.Command("bash", "-ec", s)
		c.Dir, c.Env = home, env
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", s, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	sh(`git init -q -b main dev && cd dev && mkdir up && echo seed > up/first && echo 1 > v && echo FROM=git > .env && git add . && git commit -qm one && cd .. && git clone -q --bare dev hub.git && cd dev && git remote add origin ../hub.git`)
	push := func(v string) string {
		return sh(`cd dev && echo ` + v + ` > v && git commit -qam ` + v + ` && git push -q origin main && git rev-parse HEAD`)
	}
	one := sh(`cd dev && git rev-parse HEAD`)
	d := Deploy{Source: FromRepo, Repo: filepath.Join(home, "hub.git"), Undo: true, Keep: []string{"up"}, Command: `cat v .env > "$HOME/running"; echo x >> up/log; ! grep -q bad v`}
	n := int64(0)
	run := func(to, vars string, only bool) (int, string) {
		n++
		c := exec.Command("bash", "-s")
		c.Env, c.Stdin = env, strings.NewReader(d.appScript(7, n, to, only, vars))
		out, _ := c.CombinedOutput()
		return c.ProcessState.ExitCode(), string(out)
	}
	running := func() string { return strings.ReplaceAll(sh(`cat running`), "\n", " ") }
	base := filepath.Join(home, ".labhub", "apps", "7")

	code, out := run("", "SECRET=it's\nB=2", false)
	if c := commits.FindStringSubmatch(out); code != 0 || running() != "1 SECRET=it's B=2" || c == nil || c[2] != one || strings.Contains(out, "it's") {
		t.Fatalf("first: %d %q\n%s", code, running(), out)
	}
	if got := sh(`cd ` + base + ` && stat -c %a . && stat -L -c %a current/v && stat -L -c %a current/.env && test ! -e current/.git && cat current/up/first current/up/log`); got != "700\n644\n600\nseed\nx" {
		t.Fatalf("layout: %q", got)
	}
	if code, _ := run("", "", true); code != exitNothing {
		t.Fatal("nothing new", code)
	}
	two := push("2")
	if code, out := run("", "A=2", true); code != 0 || running() != "2 A=2" || sh(`wc -l < `+base+`/current/up/log`) != "2" {
		t.Fatalf("second: %d %q\n%s", code, running(), out)
	}
	push("bad")
	if code, out := run("", "A=3", false); code != exitUndone || running() != "2 A=2" || sh(`cat $(readlink `+base+`/current).commit`) != two {
		t.Fatalf("undo: %d %q\n%s", code, running(), out)
	}
	if code, out := run(one, "A=4", false); code != 0 || running() != "1 A=4" || !strings.Contains(out, "already here") {
		t.Fatalf("back: %d %q\n%s", code, running(), out)
	}
	for _, v := range []string{"4", "5", "6", "7", "8", "9"} {
		push(v)
		if code, out := run("", "", false); code != 0 || running() != v+" FROM=git" {
			t.Fatalf("%s: %d %q\n%s", v, code, running(), out)
		}
	}
	if got := sh(`ls -d ` + base + `/releases/*/ | wc -l`); got != "5" {
		t.Fatalf("kept %s releases", got)
	}
	if code, out := run(one, "", false); code != 0 || running() != "1 FROM=git" { // no longer there: fetched again
		t.Fatalf("back again: %d %q\n%s", code, running(), out)
	}
	if got := sh(`cat ` + base + `/current/up/first; ls ` + base); !strings.HasPrefix(got, "seed") || strings.Contains(got, "code-") || strings.Contains(got, "fetch-") {
		t.Fatal(got)
	}
}

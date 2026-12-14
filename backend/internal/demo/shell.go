package demo

import (
	"fmt"
	"path"
	"strings"
	"time"
	"unicode/utf8"
)

// shell looks a little like PowerShell. It runs nothing at all.
type shell struct {
	pc   *pc
	out  func(string)
	dir  string
	line string
	esc  int // 1 after ESC, 2 inside a sequence
}

func newShell(p *pc, out func(string)) *shell {
	s := &shell{pc: p, out: out, dir: home}
	out("PowerShell on demo-pc\r\n\x1b[33mThis is a demo: it runs nothing. Type help for what it knows.\x1b[0m\r\n\r\n")
	s.prompt()
	return s
}

func windowsPath(p string) string {
	p = strings.ReplaceAll(strings.TrimPrefix(p, "/"), "/", `\`)
	if strings.HasSuffix(p, ":") {
		p += `\`
	}
	return p
}

func (s *shell) prompt() { s.out("PS " + windowsPath(s.dir) + "> ") }

// input takes what was typed; true = it wants to end.
func (s *shell) input(text string) bool {
	for _, r := range text {
		switch {
		case s.esc == 1:
			s.esc = 0
			if r == '[' || r == 'O' {
				s.esc = 2
			}
		case s.esc == 2:
			if r >= '@' && r <= '~' {
				s.esc = 0
			}
		case r == 0x1b:
			s.esc = 1
		case r == '\r':
			s.out("\r\n")
			line := strings.TrimSpace(s.line)
			s.line = ""
			if strings.EqualFold(line, "exit") {
				return true
			}
			s.run(line)
			s.prompt()
		case r == 0x7f || r == '\b':
			if s.line != "" {
				_, n := utf8.DecodeLastRuneInString(s.line)
				s.line = s.line[:len(s.line)-n]
				s.out("\b \b")
			}
		case r == 3: // Ctrl+C
			s.line = ""
			s.out("^C\r\n")
			s.prompt()
		case r >= ' ' && len(s.line) < 500:
			s.line += string(r)
			s.out(string(r))
		}
	}
	return false
}

func (s *shell) at(arg string) string {
	arg = strings.Trim(strings.ReplaceAll(arg, `\`, "/"), `"'`)
	if len(arg) >= 2 && arg[1] == ':' {
		return path.Clean("/" + strings.ToUpper(arg[:1]) + arg[1:])
	}
	return path.Clean(path.Join(s.dir, arg))
}

func (s *shell) run(line string) {
	say := func(f string, a ...any) { s.out(strings.ReplaceAll(fmt.Sprintf(f, a...), "\n", "\r\n") + "\r\n") }
	cmd, arg, _ := strings.Cut(line, " ")
	arg = strings.TrimSpace(arg)
	switch strings.ToLower(cmd) {
	case "":
	case "help":
		say("dir, cd, type, echo, cls, date, hostname, whoami, Get-Process, Get-Service, exit")
	case "dir", "ls", "get-childitem":
		l, err := s.pc.list(s.at(arg))
		if err != nil {
			say("\x1b[91mCannot find path '%s'.\x1b[0m", windowsPath(s.at(arg)))
			return
		}
		say("\n\x1b[92mMode   LastWriteTime           Length Name\n----   -------------           ------ ----\x1b[0m")
		for _, e := range l.Entries {
			mode, size := "-a---", fmt.Sprint(e.Size)
			if e.Type == "dir" {
				mode, size = "d----", ""
			}
			say("%-6s %-20s %9s %s", mode, time.Unix(e.MTime, 0).Format("02/01/2006 15:04"), size, e.Name)
		}
		say("")
	case "cd", "set-location":
		to := s.at(arg)
		if to == "/" {
			to = s.dir[:3]
		}
		if _, err := s.pc.list(to); err != nil {
			say("\x1b[91mCannot find path '%s'.\x1b[0m", windowsPath(to))
			return
		}
		s.dir = to
	case "type", "cat", "get-content":
		b, err := s.pc.read(s.at(arg))
		if err != nil {
			say("\x1b[91mCannot find that file.\x1b[0m")
			return
		}
		say("%s", strings.ReplaceAll(string(b[:min(len(b), 8000)]), "\r\n", "\n"))
	case "echo", "write-host":
		say("%s", strings.Trim(arg, `"'`))
	case "cls", "clear":
		s.out("\x1b[2J\x1b[H")
	case "date", "get-date":
		say("%s", time.Now().Format("Monday, 2 January 2006 15:04:05"))
	case "hostname":
		say("DEMO-PC")
	case "whoami":
		say(`nt authority\system`)
	case "pwd", "get-location":
		say("%s", windowsPath(s.dir))
	case "ps", "get-process":
		say("\x1b[92m   Id  WS(M) ProcessName\n   --  ----- -----------\x1b[0m")
		for _, t := range s.pc.taskList().Tasks {
			say("%5d %6d %s", t.PID, t.Mem>>20, strings.TrimSuffix(t.Name, ".exe"))
		}
	case "get-service":
		say("\x1b[92mStatus   Name               DisplayName\n------   ----               -----------\x1b[0m")
		for _, v := range s.pc.serviceList() {
			state := "Stopped"
			if v.Sub == "running" {
				state = "Running"
			}
			say("%-8s %-18s %s", state, v.Name, v.Desc)
		}
	default:
		say("\x1b[91m%s: the demo doesn't know this one. Type help.\x1b[0m", cmd)
	}
}

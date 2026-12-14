package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"labhub/internal/proto"
)

var features = []string{proto.FeatureFiles, proto.FeatureSync, proto.FeatureDesktop, proto.FeatureServices, proto.FeatureRanges, proto.FeatureControl, proto.FeatureTerms, proto.FeatureContainers, proto.FeatureTLS, proto.FeatureStorage, proto.FeatureRuns, proto.FeatureApps}

const platform = "" // what the hub calls it; "" = Linux

func platformCommand(name string, args []string) bool {
	switch name {
	case "binds":
		if len(args) != 1 || binds(os.Stdin, os.Stdout, args[0]) != nil {
			os.Exit(1)
		}
	case "control":
		controlMain(args)
	case "allow-control":
		allowControl(args)
	default:
		return false
	}
	return true
}

func platformFlags() {
	flag.DurationVar(&desk.idleAfter, "desktop-idle", 30*time.Minute, "stop the remote desktop after this long with nobody connected")
}

func platformStop() { desk.stop() }

func platformBusy() bool { return scriptsRunning() || desk.socket() != "" }

func agentUser() string { return userName(uint32(os.Getuid())) }

func uptime() uint64 {
	f := strings.Fields(readFile("/proc/uptime"))
	if len(f) == 0 {
		return 0
	}
	v, _ := strconv.ParseFloat(f[0], 64)
	return uint64(v)
}

func privateDir(dir string) error { return os.MkdirAll(dir, 0o700) }

// ---- files ----

const keepsModes = true

func hiddenFile(fs.FileInfo) bool { return false } // their names start with a dot

func platformError(error) (string, int, bool) { return "", 0, false }

func homePath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "/"
	}
	return home
}

func localPath(p string) (string, error) {
	if !filepath.IsAbs(p) {
		return "", errors.New("the path must start with /")
	}
	return filepath.Clean(p), nil
}

func wirePath(p string) string { return p }

func listRoot(proto.FSReq) *proto.FSListing { return nil }

func syncName(rel string) (string, error) { return rel, nil }

// platformFS does what only Linux servers can; done = it was one of those.
func (a *agent) platformFS(req proto.FSReq) (out any, err error, done bool) {
	out, err = a.linuxFS(req)
	return out, err, out != errNotHere
}

var errNotHere any = new(int)

func (a *agent) linuxFS(req proto.FSReq) (any, error) {
	switch req.Op {
	case proto.FSContainers:
		return listContainers()
	case proto.FSContainerStats:
		return containerStats()
	case proto.FSContainerDo:
		_, err := containers(req.Action, req.Unit)
		return nil, err
	case proto.FSContainerLogs:
		return containerLogs(req.Unit)
	case proto.FSGitInfo:
		if !filepath.IsAbs(req.Path) {
			return nil, errors.New("the path must start with /")
		}
		return gitInfo(filepath.Clean(req.Path), req.Unit)
	case proto.FSGitArchive:
		if !filepath.IsAbs(req.Path) {
			return nil, errors.New("the path must start with /")
		}
		return nil, a.sendCode(filepath.Clean(req.Path), req.Unit, req.Transfer)
	case proto.FSAppPut:
		return nil, a.receiveCode(req.Unit, req.Transfer)
	case proto.FSRunStart:
		return nil, startScript(req.Unit, req.Script)
	case proto.FSRunLook:
		return lookScript(req.Unit, req.Offset)
	case proto.FSRunStop:
		s, err := findScript(req.Unit)
		if err == nil {
			s.stop("stopped")
		}
		return nil, err
	case proto.FSStorage:
		return storageReport(req.Overwrite), nil
	case proto.FSClear:
		return nil, clearLeftover(req.Unit)
	case proto.FSUsage:
		if !filepath.IsAbs(req.Path) {
			return nil, errors.New("the path must start with /")
		}
		return usage(filepath.Clean(req.Path), req.Overwrite)
	case proto.FSControl:
		return control(), nil
	case proto.FSTasks:
		return listTasks(), nil
	case proto.FSTaskEnd:
		return a.endTask(req)
	case proto.FSServiceDo:
		return nil, controlService(req)
	case proto.FSServices:
		list, err := listServices()
		if err != nil {
			return nil, errors.New("this server has no systemd services to show")
		}
		return list, nil
	case proto.FSDesktopStart:
		return nil, desk.start(req.Keep)
	case proto.FSDesktopOpen:
		return nil, a.openDesktop(req.Transfer)
	case proto.FSDesktopKeep:
		desk.setKeep(req.Keep)
		return nil, nil
	case proto.FSDesktopStop:
		desk.stop()
		return nil, nil
	}
	return errNotHere, nil
}

// ---- service ----

func defaultConfigPath() string {
	if os.Geteuid() == 0 {
		return "/etc/labhub/agent.json"
	}
	if dir, err := os.UserConfigDir(); err == nil {
		return filepath.Join(dir, "labhub", "agent.json")
	}
	return "agent.json"
}

// installService registers the agent with systemd so it keeps running after
// the terminal closes and starts again after a reboot. As root it installs a
// system service; as a normal user, a systemd --user service (no root needed).
func installService(args []string) {
	fs := flag.NewFlagSet("install-service", flag.ExitOnError)
	cfgPath := fs.String("config", defaultConfigPath(), "agent config written by 'labhub-agent enroll'")
	fs.Parse(args)

	if _, err := os.Stat(*cfgPath); err != nil {
		log.Fatalf("no config at %s: run 'labhub-agent enroll' first", *cfgPath)
	}
	cfgAbs, _ := filepath.Abs(*cfgPath)
	exe, err := os.Executable()
	if err != nil {
		log.Fatal(err)
	}
	exe, _ = filepath.EvalSymlinks(exe)

	root := os.Geteuid() == 0
	unitDir := "/etc/systemd/system"
	wantedBy := "multi-user.target"
	ctl := []string{"systemctl"}
	if !root {
		dir, err := os.UserConfigDir()
		if err != nil {
			log.Fatal(err)
		}
		unitDir = filepath.Join(dir, "systemd", "user")
		wantedBy = "default.target"
		ctl = []string{"systemctl", "--user"}
	}
	unit := fmt.Sprintf(`[Unit]
Description=labhub agent
After=network-online.target
Wants=network-online.target

[Service]
ExecStart=%s -config %s
Restart=always
RestartSec=5

[Install]
WantedBy=%s
`, exe, cfgAbs, wantedBy)

	if err := os.MkdirAll(unitDir, 0o755); err != nil {
		log.Fatal(err)
	}
	unitPath := filepath.Join(unitDir, "labhub-agent.service")
	if err := os.WriteFile(unitPath, []byte(unit), 0o644); err != nil {
		log.Fatal(err)
	}
	for _, cmd := range [][]string{append(ctl, "daemon-reload"), append(ctl, "enable", "labhub-agent"), append(ctl, "restart", "labhub-agent")} {
		c := exec.Command(cmd[0], cmd[1:]...)
		c.Stdout, c.Stderr = os.Stdout, os.Stderr
		if err := c.Run(); err != nil {
			log.Fatalf("%s: %v", strings.Join(cmd, " "), err)
		}
	}
	fmt.Printf("labhub agent is now a %s service (%s).\n", map[bool]string{true: "system", false: "user"}[root], unitPath)
	fmt.Printf("It keeps running after you close this terminal. Logs: %s status labhub-agent\n", strings.Join(ctl, " "))
	if !root {
		fmt.Println("To keep it running after you log out and start it at boot, run once:")
		fmt.Printf("  sudo loginctl enable-linger %s\n", os.Getenv("USER"))
	}
}

// nics lists the physical network cards, so the hub can wake this server later.
// Bridges, VPNs and containers have no "device" entry and are skipped.
func nics() []proto.NIC {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []proto.NIC
	for _, i := range ifs {
		dir := filepath.Join("/sys/class/net", i.Name)
		if _, err := os.Stat(filepath.Join(dir, "device")); err != nil || len(i.HardwareAddr) != 6 {
			continue
		}
		_, err := os.Stat(filepath.Join(dir, "wireless"))
		out = append(out, proto.NIC{Name: i.Name, MAC: i.HardwareAddr.String(), Wireless: err == nil})
	}
	return out
}

func osName() string {
	f, err := os.Open("/etc/os-release")
	if err != nil {
		return runtime.GOOS
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if v, ok := strings.CutPrefix(sc.Text(), "PRETTY_NAME="); ok {
			return strings.Trim(v, `"`)
		}
	}
	return runtime.GOOS
}

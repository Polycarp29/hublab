//go:build linux

package main

import (
	"bufio"
	"cmp"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"log"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"labhub/internal/proto"
)

func lookHealth(old *proto.Health, slow bool) (h *proto.Health) {
	h = &proto.Health{Updates: -1, Security: -1, FailedLogins: -1, Gateway: -1}
	defer func() {
		if r := recover(); r != nil { // some odd computer; go without
			log.Printf("health: %v", r)
		}
	}()
	if old != nil {
		h.Updates, h.Security, h.Smart = old.Updates, old.Security, old.Smart
	}
	h.Power = power()
	_, err := os.Stat("/run/reboot-required")
	h.Reboot = err == nil
	h.Users = loggedIn()
	h.FailedLogins = failedLogins()
	h.Ports = openPorts()
	h.GPUs = gpus()
	h.ReadOnly = readOnlyDisks()
	h.Gateway = gatewayDelay()
	h.Wifi = wifi()
	h.PressureMem, h.PressureIO = pressure("memory"), pressure("io")
	if slow {
		h.Updates, h.Security = updates()
		h.Smart = smart()
	}
	return h
}

// ---- power ----

func power() *proto.Power {
	p := &proto.Power{Battery: -1, Minutes: -1}
	found, mains := false, false
	dirs, _ := filepath.Glob("/sys/class/power_supply/*")
	for _, d := range dirs {
		get := func(f string) string { return strings.TrimSpace(readFile(filepath.Join(d, f))) }
		num := func(f string) float64 { n, _ := strconv.ParseFloat(get(f), 64); return n }
		if get("scope") == "Device" {
			continue // a mouse, say
		}
		switch get("type") {
		case "Mains", "USB":
			if get("type") == "Mains" {
				mains = true
			}
			p.Mains = p.Mains || get("online") == "1"
		case "Battery", "UPS":
			if get("present") == "0" {
				continue
			}
			found = true
			if n, err := strconv.Atoi(get("capacity")); err == nil {
				p.Battery = n
			}
			status := get("status")
			if status == "Discharging" {
				left, rate := num("energy_now"), num("power_now")
				if rate == 0 {
					left, rate = num("charge_now"), num("current_now")
				}
				if rate > 0 {
					p.Minutes = min(int(left/rate*60), 6000)
				}
			} else if !mains {
				p.Mains = true
			}
		}
	}
	if !found {
		return nil // on mains only: nothing to tell
	}
	return p
}

// ---- people ----

var whoLine = regexp.MustCompile(`^(\S+)\s+(\S+)\s+.*?(?:\(([^)]*)\))?$`)

// loggedIn asks systemd; "who" no longer knows on newer systems.
func loggedIn() []proto.Login {
	out := []proto.Login{}
	if list, err := output(5*time.Second, "loginctl", "list-sessions", "--no-legend", "--no-pager"); err == nil {
		args := []string{"show-session", "-p", "Name", "-p", "Class", "-p", "RemoteHost", "-p", "State"}
		n := len(args)
		for line := range strings.Lines(list) {
			if f := strings.Fields(line); len(f) > 2 && len(args)-n < 20 {
				args = append(args, f[0])
			}
		}
		if len(args) == n {
			return out
		}
		text, _ := output(5*time.Second, "loginctl", args...) // an error if one has just ended
		return parseSessions(text)
	}
	text, err := output(5*time.Second, "who")
	if err != nil {
		return out
	}
	for line := range strings.Lines(text) {
		if m := whoLine.FindStringSubmatch(strings.TrimSpace(line)); m != nil && len(out) < 20 {
			out = append(out, proto.Login{User: m[1], From: m[3]})
		}
	}
	return out
}

// parseSessions reads blocks of NAME=value, one for each session.
func parseSessions(text string) []proto.Login {
	out := []proto.Login{}
	for block := range strings.SplitSeq(text, "\n\n") {
		v := map[string]string{}
		for line := range strings.Lines(block) {
			if k, x, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
				v[k] = x
			}
		}
		if class := v["Class"]; v["Name"] != "" && (class == "user" || class == "user-early") && v["State"] != "closing" {
			out = append(out, proto.Login{User: v["Name"], From: v["RemoteHost"]})
		}
	}
	return out
}

var failedLine = regexp.MustCompile(`Failed password|Invalid user|authentication failure`)

// failedLogins counts failed sign-ins of the last day; -1 = may not know.
func failedLogins() int {
	text, err := output(10*time.Second, "journalctl", "--since", "-24h", "-n", "20000", "-o", "cat", "-q", "--no-pager", "-t", "sshd", "-t", "sshd-session", "-t", "login", "-t", "gdm-password]")
	if err != nil {
		return -1
	}
	if os.Getuid() != 0 { // others only see their own messages, unless they are in one of these groups
		ok := false
		gids, _ := os.Getgroups()
		for _, g := range gids {
			switch groupName(g) {
			case "adm", "systemd-journal", "wheel":
				ok = true
			}
		}
		if !ok {
			return -1
		}
	}
	n := 0
	for line := range strings.Lines(text) {
		if strings.Contains(line, "Failed password") || strings.Contains(line, "gdm-password") && failedLine.MatchString(line) {
			n++
		}
	}
	return n
}

var groups = sync.OnceValue(func() map[int]string {
	m := map[int]string{}
	for line := range strings.Lines(readFile("/etc/group")) {
		f := strings.Split(line, ":")
		if len(f) >= 3 {
			if id, err := strconv.Atoi(f[2]); err == nil {
				m[id] = f[0]
			}
		}
	}
	return m
})

func groupName(id int) string { return groups()[id] }

// ---- ports ----

func openPorts() []proto.Port {
	type key = portKey
	found := map[key]string{} // socket inode
	for _, f := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		sc := bufio.NewScanner(strings.NewReader(readFile(f)))
		for sc.Scan() {
			c := strings.Fields(sc.Text())
			if len(c) < 10 || c[3] != "0A" { // listening
				continue
			}
			addr, port, ok := strings.Cut(c[1], ":")
			n, err := strconv.ParseUint(port, 16, 16)
			if !ok || err != nil {
				continue
			}
			found[key{int(n), !loopback(addr)}] = c[9]
		}
	}
	owner := map[string]string{}
	for _, p := range snapshot() {
		fds, _ := filepath.Glob("/proc/" + strconv.Itoa(p.pid) + "/fd/*") // only our own, unless root
		for _, fd := range fds {
			if l, err := os.Readlink(fd); err == nil {
				if in, ok := strings.CutPrefix(l, "socket:["); ok {
					owner[strings.TrimSuffix(in, "]")] = p.name
				}
			}
		}
	}
	shared := map[key]string{}
	if text, err := runEngine(10*time.Second, "ps", "--format", "json"); err == nil { // only if this user may
		shared = containerPorts(parseContainers(text))
	}
	out := []proto.Port{}
	for k, inode := range found {
		if !k.all {
			if _, also := found[key{k.port, true}]; also {
				continue
			}
		}
		out = append(out, proto.Port{Port: k.port, Open: k.all, Program: cmp.Or(shared[k], owner[inode])})
	}
	slices.SortFunc(out, func(a, b proto.Port) int {
		if a.Open != b.Open {
			if a.Open {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.Port, b.Port)
	})
	return out[:min(len(out), 80)]
}

type portKey struct {
	port int
	all  bool
}

var sharedPort = regexp.MustCompile(`([0-9a-f.:\[\]]+):(\d+)(?:-(\d+))?->[\d-]+/tcp`)

// containerPorts says which container each port leads to.
func containerPorts(list []proto.Container) map[portKey]string {
	out := map[portKey]string{}
	for _, c := range list {
		for _, m := range sharedPort.FindAllStringSubmatch(c.Ports, -1) {
			from, _ := strconv.Atoi(m[2])
			to, _ := strconv.Atoi(m[3])
			ip := net.ParseIP(strings.Trim(m[1], "[]"))
			for p := from; p <= max(from, min(to, from+100)); p++ {
				out[portKey{p, ip == nil || !ip.IsLoopback()}] = c.Name + " (container)"
			}
		}
	}
	return out
}

// loopback reads the kernel's way of writing addresses: 32-bit words, each in the machine's byte order.
func loopback(s string) bool {
	b, err := hex.DecodeString(s)
	if err != nil || len(b)%4 != 0 {
		return false
	}
	for i := 0; i < len(b); i += 4 {
		binary.BigEndian.PutUint32(b[i:], binary.NativeEndian.Uint32(b[i:]))
	}
	return net.IP(b).IsLoopback()
}

// ---- hardware ----

func gpus() []proto.GPU {
	out := []proto.GPU{}
	text, err := output(8*time.Second, "nvidia-smi", "--query-gpu=name,utilization.gpu,memory.used,memory.total,temperature.gpu", "--format=csv,noheader,nounits")
	if err == nil {
		for line := range strings.Lines(text) {
			f := strings.Split(strings.TrimSpace(line), ", ")
			if len(f) != 5 {
				continue
			}
			n := func(i int) float64 { v, _ := strconv.ParseFloat(f[i], 64); return v }
			out = append(out, proto.GPU{Name: f[0], Load: n(1), MemUsed: uint64(n(2)) << 20, MemTotal: uint64(n(3)) << 20, Temp: n(4)})
		}
	}
	cards, _ := filepath.Glob("/sys/class/drm/card[0-9]/device/gpu_busy_percent") // AMD
	for _, c := range cards {
		d := filepath.Dir(c)
		n := func(f string) float64 {
			v, _ := strconv.ParseFloat(strings.TrimSpace(readFile(filepath.Join(d, f))), 64)
			return v
		}
		out = append(out, proto.GPU{Name: "AMD graphics", Load: n("gpu_busy_percent"), MemUsed: uint64(n("mem_info_vram_used")), MemTotal: uint64(n("mem_info_vram_total"))})
	}
	return out
}

// smart asks the disks how they are. Only root may, with smartmontools installed.
func smart() []proto.DiskHealth {
	out := []proto.DiskHealth{}
	if os.Getuid() != 0 {
		return out
	}
	text, err := output(10*time.Second, "smartctl", "--scan-open", "-j")
	if err != nil && text == "" {
		return out
	}
	var scan struct {
		Devices []struct{ Name, Type string }
	}
	json.Unmarshal([]byte(text), &scan)
	for _, d := range scan.Devices {
		text, _ := output(20*time.Second, "smartctl", "-H", "-A", "-i", "-j", "-d", d.Type, d.Name)
		var s struct {
			ModelName   string `json:"model_name"`
			SmartStatus *struct {
				Passed bool
			} `json:"smart_status"`
			Temperature struct{ Current float64 }
			NVMe        struct {
				Used int `json:"percentage_used"`
			} `json:"nvme_smart_health_information_log"`
			PowerOnTime struct{ Hours int } `json:"power_on_time"`
		}
		if json.Unmarshal([]byte(text), &s) != nil || s.SmartStatus == nil {
			continue
		}
		out = append(out, proto.DiskHealth{Device: strings.TrimPrefix(d.Name, "/dev/"), Model: s.ModelName, OK: s.SmartStatus.Passed, Temp: s.Temperature.Current, Worn: s.NVMe.Used, Hours: s.PowerOnTime.Hours})
	}
	return out
}

// readOnlyDisks lists filesystems that Linux has stopped writing to, as it does when a disk fails.
func readOnlyDisks() []string {
	out := []string{}
	for line := range strings.Lines(readFile("/proc/mounts")) {
		f := strings.Fields(line)
		if len(f) < 4 || !strings.HasPrefix(f[0], "/dev/") || strings.HasPrefix(f[0], "/dev/loop") {
			continue
		}
		switch f[2] {
		case "ext4", "ext3", "xfs", "btrfs":
			opts := strings.Split(f[3], ",")
			if slices.Contains(opts, "ro") && slices.ContainsFunc([]string{"/", "/home", "/var", "/srv", "/mnt", "/data"}, func(p string) bool { return f[1] == p || p != "/" && strings.HasPrefix(f[1], p+"/") }) && !strings.Contains(f[1], "/docker/") && !strings.Contains(f[1], "/containers/") {
				out = append(out, unescapeMount(f[1]))
			}
		}
	}
	return out
}

// inodes is how much of a filesystem's room for files (not bytes) is used, in percent.
func inodes(st syscall.Statfs_t) float64 {
	if st.Files == 0 {
		return 0 // btrfs and others don't have a limit
	}
	return 100 * float64(st.Files-st.Ffree) / float64(st.Files)
}

// ---- network ----

// gatewayDelay is the round trip to the router in milliseconds; -1 = no answer or no way to ask.
func gatewayDelay() float64 {
	var gw string
	for line := range strings.Lines(readFile("/proc/net/route")) {
		f := strings.Fields(line)
		if len(f) > 2 && f[1] == "00000000" && f[2] != "00000000" {
			if b, err := hex.DecodeString(f[2]); err == nil && len(b) == 4 {
				ip := make(net.IP, 4)
				binary.BigEndian.PutUint32(ip, binary.NativeEndian.Uint32(b))
				gw = ip.String()
				break
			}
		}
	}
	if gw == "" {
		return -1
	}
	text, err := output(4*time.Second, "ping", "-n", "-q", "-c", "2", "-i", "0.3", "-W", "1", gw)
	m := regexp.MustCompile(`= [\d.]+/([\d.]+)/`).FindStringSubmatch(text)
	if err != nil || m == nil {
		return -1
	}
	v, _ := strconv.ParseFloat(m[1], 64)
	return v
}

// wifi is the signal in dBm, or 0 without Wi-Fi.
func wifi() float64 {
	for line := range strings.Lines(readFile("/proc/net/wireless")) {
		f := strings.Fields(line)
		if len(f) > 3 && strings.HasSuffix(f[0], ":") {
			v, _ := strconv.ParseFloat(strings.TrimSuffix(f[3], "."), 64)
			return v
		}
	}
	return 0
}

// pressure is how much of the last minute something had to wait for memory or disks, in percent.
func pressure(what string) float64 {
	m := regexp.MustCompile(`(?m)^some .*avg60=([\d.]+)`).FindStringSubmatch(readFile("/proc/pressure/" + what))
	if m == nil {
		return 0
	}
	v, _ := strconv.ParseFloat(m[1], 64)
	return v
}

// ---- updates ----

// updates counts what could be updated, and how much of that is for security; -1 = not known.
func updates() (all, security int) {
	if p := "/usr/lib/update-notifier/apt-check"; fileExists(p) {
		text, _ := output(2*time.Minute, p)
		a, s, ok := strings.Cut(strings.TrimSpace(text), ";")
		n, err := strconv.Atoi(a)
		m, err2 := strconv.Atoi(s)
		if ok && err == nil && err2 == nil {
			return n, m
		}
	}
	if fileExists("/usr/bin/apt-get") {
		text, err := output(2*time.Minute, "apt-get", "-s", "-q", "-o", "Debug::NoLocking=1", "upgrade")
		if err != nil {
			return -1, -1
		}
		for line := range strings.Lines(text) {
			if strings.HasPrefix(line, "Inst ") {
				all++
				if strings.Contains(strings.ToLower(line), "-security") {
					security++
				}
			}
		}
		return all, security
	}
	if fileExists("/usr/bin/dnf") {
		text, _ := output(2*time.Minute, "dnf", "-q", "-C", "check-update") // ends with an error if there are any
		for line := range strings.Lines(text) {
			if f := strings.Fields(line); len(f) == 3 && strings.Contains(f[0], ".") {
				all++
			}
		}
		return all, -1
	}
	return -1, -1
}

// ---- containers ----

var statUsed = regexp.MustCompile(`^([0-9.]+)\s*([KMGT]?)i?B`)

// containerStats is what each running container uses.
func containerStats() ([]proto.ContainerUse, error) {
	text, err := containers("stats", "-")
	if err != nil {
		return nil, err
	}
	out := []proto.ContainerUse{}
	for line := range strings.Lines(text) {
		var c struct{ Name, CPUPerc, MemUsage string }
		if json.Unmarshal([]byte(line), &c) != nil {
			continue
		}
		u := proto.ContainerUse{Name: c.Name}
		u.CPU, _ = strconv.ParseFloat(strings.TrimSuffix(c.CPUPerc, "%"), 64)
		if m := statUsed.FindStringSubmatch(c.MemUsage); m != nil {
			v, _ := strconv.ParseFloat(m[1], 64)
			u.Mem = uint64(v * map[string]float64{"": 1, "K": 1 << 10, "M": 1 << 20, "G": 1 << 30, "T": 1 << 40}[m[2]])
		}
		out = append(out, u)
	}
	return out, nil
}

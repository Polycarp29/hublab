package main

import (
	"cmp"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"labhub/internal/proto"
)

// sampler measures the machine. CPU, network and disk speeds are the
// difference between two samples.
type sampler struct {
	mu       sync.Mutex
	at       time.Time
	cpus     []cpuTicks // [0] is the whole machine, then one per core
	procs    map[int]uint64
	net      [2]uint64 // bytes received, sent
	disk     [2]uint64 // bytes read, written
	info     proto.Info
	svcAt    time.Time
	services *proto.ServiceCount
}

type cpuTicks struct{ busy, total uint64 }

var stats sampler

// sample fills in the measurements of info.
func (s *sampler) sample(info *proto.Info) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.at.IsZero() {
		s.measure()
		time.Sleep(500 * time.Millisecond)
	}
	if time.Since(s.at) >= 400*time.Millisecond {
		s.measure()
	}
	info.CPU, info.MemUsed, info.MemTotal, info.Detail = s.info.CPU, s.info.MemUsed, s.info.MemTotal, s.info.Detail
}

func (s *sampler) measure() {
	now := time.Now()
	secs := now.Sub(s.at).Seconds()
	first := s.at.IsZero()
	rate := func(new, old uint64) float64 {
		if first || new < old || secs <= 0 {
			return 0
		}
		return float64(new-old) / secs
	}
	d := &proto.Detail{CPUModel: cpuModel(), Temp: cpuTemp(), Cores: []float64{}}

	cpus := readCPUs()
	var total uint64 // of all cores since the last sample
	for i, c := range cpus {
		pct := 0.0
		if i < len(s.cpus) && c.total > s.cpus[i].total && c.busy >= s.cpus[i].busy {
			dt := c.total - s.cpus[i].total
			pct = min(100, 100*float64(c.busy-s.cpus[i].busy)/float64(dt))
			if i == 0 {
				total = dt
			}
		}
		if i == 0 {
			s.info.CPU = pct
		} else {
			d.Cores = append(d.Cores, float64(int(pct+.5)))
		}
	}
	s.cpus = cpus

	if f := strings.Fields(readFile("/proc/loadavg")); len(f) >= 3 {
		for i := range d.Load {
			d.Load[i], _ = strconv.ParseFloat(f[i], 64)
		}
	}

	m := memory()
	s.info.MemTotal = m["MemTotal"]
	s.info.MemUsed = m["MemTotal"] - min(m["MemAvailable"], m["MemTotal"])
	d.MemCache = min(m["Cached"]+m["Buffers"]+m["SReclaimable"], m["MemAvailable"])
	d.SwapTotal = m["SwapTotal"]
	d.SwapUsed = m["SwapTotal"] - min(m["SwapFree"], m["SwapTotal"])

	d.Disks = disks()
	net, disk := netBytes(), diskBytes()
	d.NetRx, d.NetTx = rate(net[0], s.net[0]), rate(net[1], s.net[1])
	d.DiskRead, d.DiskWrite = rate(disk[0], s.disk[0]), rate(disk[1], s.disk[1])
	s.net, s.disk = net, disk

	d.TopCPU, d.TopMem, d.Procs, s.procs = topProcs(s.procs, total)

	if s.svcAt.IsZero() || now.Sub(s.svcAt) > 30*time.Second {
		s.svcAt, s.services = now, countServices()
	}
	d.Services = s.services

	s.info.Detail, s.at = d, now
}

func readFile(path string) string {
	b, _ := os.ReadFile(path)
	return string(b)
}

func readCPUs() []cpuTicks {
	var out []cpuTicks
	for line := range strings.Lines(readFile("/proc/stat")) {
		f := strings.Fields(line)
		if len(f) < 9 || !strings.HasPrefix(f[0], "cpu") {
			continue
		}
		var c cpuTicks
		for i, v := range f[1:9] { // user nice system idle iowait irq softirq steal
			n, _ := strconv.ParseUint(v, 10, 64)
			c.total += n
			if i != 3 && i != 4 {
				c.busy += n
			}
		}
		out = append(out, c)
	}
	return out
}

var cpuModel = sync.OnceValue(func() string {
	for line := range strings.Lines(readFile("/proc/cpuinfo")) {
		k, v, _ := strings.Cut(line, ":")
		if k = strings.TrimSpace(k); k == "model name" || k == "Model" {
			return strings.TrimSpace(v)
		}
	}
	return ""
})

// cpuTemp is the hottest CPU sensor in °C, or 0 if there is none.
func cpuTemp() float64 {
	hot := 0.0
	read := func(file string) {
		n, err := strconv.ParseFloat(strings.TrimSpace(readFile(file)), 64)
		if n /= 1000; err == nil && n > hot && n < 150 {
			hot = n
		}
	}
	dirs, _ := filepath.Glob("/sys/class/hwmon/hwmon*")
	for _, d := range dirs {
		switch strings.TrimSpace(readFile(d + "/name")) {
		case "coretemp", "k10temp", "zenpower", "cpu_thermal":
			files, _ := filepath.Glob(d + "/temp*_input")
			for _, f := range files {
				read(f)
			}
		}
	}
	if hot == 0 {
		zones, _ := filepath.Glob("/sys/class/thermal/thermal_zone*")
		for _, z := range zones {
			switch strings.TrimSpace(readFile(z + "/type")) {
			case "x86_pkg_temp", "cpu-thermal", "cpu_thermal":
				read(z + "/temp")
			}
		}
	}
	return hot
}

// memory is /proc/meminfo in bytes.
func memory() map[string]uint64 {
	out := map[string]uint64{}
	for line := range strings.Lines(readFile("/proc/meminfo")) {
		f := strings.Fields(line)
		if len(f) >= 2 {
			n, _ := strconv.ParseUint(f[1], 10, 64)
			out[strings.TrimSuffix(f[0], ":")] = n * 1024
		}
	}
	return out
}

// disks lists local filesystems. Network ones are left out: asking one whose
// server is off could block forever.
func disks() []proto.Disk {
	seen := map[string]int{}
	out := []proto.Disk{}
	for line := range strings.Lines(readFile("/proc/mounts")) {
		f := strings.Fields(line)
		if len(f) < 3 {
			continue
		}
		src, at, fs := f[0], unescapeMount(f[1]), f[2]
		local := strings.HasPrefix(src, "/dev/") && !strings.HasPrefix(src, "/dev/loop") && fs != "iso9660" && !strings.HasPrefix(fs, "fuse")
		pool := fs == "zfs" && !strings.Contains(src, "/")
		if !local && !pool || strings.HasPrefix(at, "/boot") {
			continue
		}
		if i, ok := seen[src]; ok { // mounted twice, e.g. for a container
			if len(at) < len(out[i].Path) {
				out[i].Path = at
			}
			continue
		}
		var st syscall.Statfs_t
		if fi, err := os.Stat(at); err != nil || !fi.IsDir() || syscall.Statfs(at, &st) != nil || st.Blocks == 0 {
			continue
		}
		size := uint64(st.Bsize)
		used := (st.Blocks - st.Bfree) * size
		seen[src] = len(out)
		// Like df, leave out the space reserved for root.
		out = append(out, proto.Disk{Path: at, Used: used, Total: used + st.Bavail*size})
	}
	slices.SortFunc(out, func(a, b proto.Disk) int { return cmp.Compare(a.Path, b.Path) })
	return out[:min(len(out), 12)]
}

func unescapeMount(s string) string {
	return strings.NewReplacer(`\040`, " ", `\011`, "\t", `\134`, `\`).Replace(s)
}

func netBytes() (out [2]uint64) {
	for _, n := range nics() {
		for i, f := range []string{"rx_bytes", "tx_bytes"} {
			v, _ := strconv.ParseUint(strings.TrimSpace(readFile("/sys/class/net/"+n.Name+"/statistics/"+f)), 10, 64)
			out[i] += v
		}
	}
	return out
}

func diskBytes() (out [2]uint64) {
	for line := range strings.Lines(readFile("/proc/diskstats")) {
		f := strings.Fields(line)
		if len(f) < 10 {
			continue
		}
		// Whole physical disks only: their partitions would count twice.
		if _, err := os.Stat("/sys/block/" + f[2] + "/device"); err != nil {
			continue
		}
		for i, col := range []int{5, 9} {
			v, _ := strconv.ParseUint(f[col], 10, 64)
			out[i] += v * 512
		}
	}
	return out
}

// topProcs finds the busiest programs; copies of one program count together.
// total is the CPU time of the whole machine since the previous sample.
func topProcs(before map[int]uint64, total uint64) (byCPU, byMem []proto.Proc, count int, now map[int]uint64) {
	now = map[int]uint64{}
	page := uint64(os.Getpagesize())
	group := map[string]*proto.Proc{}
	byCPU = []proto.Proc{}
	entries, _ := os.ReadDir("/proc")
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		st := readFile("/proc/" + e.Name() + "/stat")
		a, b := strings.IndexByte(st, '('), strings.LastIndexByte(st, ')')
		if a < 0 || b < a {
			continue // it has ended
		}
		f := strings.Fields(st[b+1:])
		if len(f) < 22 {
			continue
		}
		count++
		ut, _ := strconv.ParseUint(f[11], 10, 64)
		kt, _ := strconv.ParseUint(f[12], 10, 64)
		rss, _ := strconv.ParseUint(f[21], 10, 64)
		now[pid] = ut + kt
		if rss == 0 {
			continue // part of the kernel
		}
		name := st[a+1 : b]
		p := group[name]
		if p == nil {
			p = &proto.Proc{Name: name}
			group[name] = p
		}
		p.Count++
		p.Mem += rss * page
		if old, ok := before[pid]; ok && total > 0 && ut+kt > old {
			p.CPU += 100 * float64(ut+kt-old) / float64(total)
		}
	}
	for _, p := range group {
		p.CPU = min(100, float64(int(p.CPU*10+.5))/10)
		byCPU = append(byCPU, *p)
	}
	byMem = slices.Clone(byCPU)
	slices.SortFunc(byCPU, func(a, b proto.Proc) int { return cmp.Or(cmp.Compare(b.CPU, a.CPU), cmp.Compare(a.Name, b.Name)) })
	slices.SortFunc(byMem, func(a, b proto.Proc) int { return cmp.Or(cmp.Compare(b.Mem, a.Mem), cmp.Compare(a.Name, b.Name)) })
	return byCPU[:min(len(byCPU), 6)], byMem[:min(len(byMem), 6)], count, now
}

// listServices asks systemd for its services, the computer's own and, if the
// agent runs as a person rather than a system account, that person's too.
func listServices() ([]proto.Service, error) {
	out, err := systemctl(false)
	if err != nil {
		return nil, err
	}
	if mine, err := systemctl(true); err == nil {
		out = append(out, mine...)
	}
	return out, nil
}

func systemctl(user bool) ([]proto.Service, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	args := []string{"list-units", "--type=service", "--all", "--plain", "--no-legend", "--no-pager", "--full"}
	if user {
		args = append([]string{"--user"}, args...)
	}
	cmd := exec.CommandContext(ctx, "systemctl", args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	b, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	return parseUnits(string(b), user), nil
}

func parseUnits(text string, user bool) []proto.Service {
	out := []proto.Service{}
	for line := range strings.Lines(text) {
		f := strings.Fields(strings.TrimLeft(line, "●○×↻* "))
		if len(f) < 4 || f[1] == "not-found" || f[1] == "masked" {
			continue
		}
		out = append(out, proto.Service{Name: strings.TrimSuffix(f[0], ".service"), Active: f[2], Sub: f[3], Desc: strings.Join(f[4:], " "), User: user})
	}
	return out
}

func countServices() *proto.ServiceCount {
	list, err := listServices()
	if err != nil {
		return nil // no systemd
	}
	c := &proto.ServiceCount{Failed: []string{}}
	for _, s := range list {
		switch {
		case s.Active == "failed":
			c.FailedCount++
			if len(c.Failed) < 10 {
				c.Failed = append(c.Failed, s.Name)
			}
		case s.Sub == "running":
			c.Running++
		}
	}
	return c
}

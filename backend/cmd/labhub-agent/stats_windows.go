package main

import (
	"cmp"
	"slices"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"labhub/internal/proto"
)

var (
	kernel32           = windows.NewLazySystemDLL("kernel32.dll")
	psapi              = windows.NewLazySystemDLL("psapi.dll")
	globalMemoryStatus = kernel32.NewProc("GlobalMemoryStatusEx")
	systemPower        = kernel32.NewProc("GetSystemPowerStatus")
	performanceInfo    = psapi.NewProc("GetPerformanceInfo")
)

// sampler measures the machine, as on Linux: speeds are the difference between two samples.
type sampler struct {
	mu       sync.Mutex
	at       time.Time
	cpus     []cpuTicks
	procs    map[[2]uint64]uint64
	net      [2]uint64
	disk     [2]uint64
	info     proto.Info
	svcAt    time.Time
	services *proto.ServiceCount
}

type cpuTicks struct{ busy, total uint64 }

var stats sampler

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
	secs, first := now.Sub(s.at).Seconds(), s.at.IsZero()
	rate := func(new, old uint64) float64 {
		if first || new < old || secs <= 0 {
			return 0
		}
		return float64(new-old) / secs
	}
	d := &proto.Detail{CPUModel: cpuModel(), Cores: []float64{}}

	cpus := readCPUs()
	var busy, total uint64
	for i, c := range cpus {
		pct := 0.0
		if i < len(s.cpus) && c.total > s.cpus[i].total && c.busy >= s.cpus[i].busy {
			b, t := c.busy-s.cpus[i].busy, c.total-s.cpus[i].total
			busy, total = busy+b, total+t
			pct = min(100, 100*float64(b)/float64(t))
		}
		d.Cores = append(d.Cores, float64(int(pct+.5)))
	}
	s.cpus = cpus
	s.info.CPU = 0
	if total > 0 {
		s.info.CPU = min(100, 100*float64(busy)/float64(total))
	}

	memory(&s.info, d)
	d.Disks = disks()
	n := netBytes()
	d.NetRx, d.NetTx = rate(n[0], s.net[0]), rate(n[1], s.net[1])
	k := diskBytes()
	d.DiskRead, d.DiskWrite = rate(k[0], s.disk[0]), rate(k[1], s.disk[1])
	s.net, s.disk = n, k

	d.TopCPU, d.TopMem, d.Procs, s.procs = topProcs(s.procs, total)
	if time.Since(s.svcAt) > 30*time.Second {
		s.services, s.svcAt = countServices(), now
	}
	d.Services = s.services
	d.Health = currentHealth()
	s.info.Detail, s.at = d, now
}

var cpuModel = sync.OnceValue(func() string {
	return regString(`HARDWARE\DESCRIPTION\System\CentralProcessor\0`, "ProcessorNameString")
})

func cpuCount() int {
	return max(1, int(windows.GetActiveProcessorCount(windows.ALL_PROCESSOR_GROUPS)))
}

// readCPUs is each thread's time, in 100 ns.
func readCPUs() []cpuTicks {
	// The time in the kernel counts idling too.
	type row struct {
		idle, kernel, user, dpc, interrupt int64
		interrupts                         uint32
	}
	rows := make([]row, 64)
	size := uint32(unsafe.Sizeof(rows[0]))
	var got uint32
	if windows.NtQuerySystemInformation(windows.SystemProcessorPerformanceInformation, unsafe.Pointer(&rows[0]), size*uint32(len(rows)), &got) != nil {
		return nil
	}
	var out []cpuTicks
	for _, r := range rows[:min(len(rows), int(got/size))] {
		t := uint64(r.kernel + r.user)
		out = append(out, cpuTicks{busy: t - min(t, uint64(r.idle)), total: t})
	}
	return out
}

func memory(info *proto.Info, d *proto.Detail) {
	var m struct {
		length, load                                                                 uint32
		total, free, pageTotal, pageFree, virtualTotal, virtualFree, extendedVirtual uint64
	}
	m.length = uint32(unsafe.Sizeof(m))
	if r, _, _ := globalMemoryStatus.Call(uintptr(unsafe.Pointer(&m))); r == 0 {
		return
	}
	info.MemTotal, info.MemUsed = m.total, m.total-m.free
	var p struct {
		size                                                                      uint32
		commit, limit, peak, physical, free, cache, kernel, paged, nonpaged, page uintptr
		handles, processes, threads                                               uint32
	}
	p.size = uint32(unsafe.Sizeof(p))
	if r, _, _ := performanceInfo.Call(uintptr(unsafe.Pointer(&p)), uintptr(p.size)); r != 0 {
		d.MemCache = min(uint64(p.cache)*uint64(p.page), m.free) // part of what is free
	}
	// The page files, one after another.
	type pageFile struct {
		next, total, used, peak uint32
		name                    windows.NTUnicodeString
	}
	const systemPageFileInformation = 18
	b, err := ntBlock(systemPageFileInformation)
	page := uint64(windows.Getpagesize())
	for at := 0; err == nil && at+int(unsafe.Sizeof(pageFile{})) <= len(b); {
		f := (*pageFile)(unsafe.Pointer(&b[at]))
		d.SwapTotal += uint64(f.total) * page
		d.SwapUsed += uint64(f.used) * page
		if f.next == 0 {
			break
		}
		at += int(f.next)
	}
}

func disks() []proto.Disk {
	out := []proto.Disk{}
	for _, drive := range drives(windows.DRIVE_FIXED) {
		root, _ := windows.UTF16PtrFromString(drive + `\`)
		var mine, total, free uint64
		if windows.GetDiskFreeSpaceEx(root, &mine, &total, &free) != nil || total == 0 {
			continue
		}
		out = append(out, proto.Disk{Path: drive, Used: total - free, Total: total})
	}
	return out[:min(len(out), 12)]
}

func netBytes() (out [2]uint64) {
	for _, a := range adapters() {
		if row, ok := cardRow(a.IfIndex); ok {
			out[0] += row.InOctets
			out[1] += row.OutOctets
		}
	}
	return out
}

func diskBytes() (out [2]uint64) {
	const ioctlDiskPerformance = 0x70020
	type perf struct {
		read, written, readTime, writeTime, idle int64
		reads, writes, queue, splits             uint32
		query                                    int64
		number                                   uint32
		name                                     [8]uint16
	}
	for _, drive := range drives(windows.DRIVE_FIXED) {
		p, _ := windows.UTF16PtrFromString(`\\.\` + drive)
		h, err := windows.CreateFile(p, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
		if err != nil {
			continue
		}
		var v perf
		var n uint32
		if windows.DeviceIoControl(h, ioctlDiskPerformance, nil, 0, (*byte)(unsafe.Pointer(&v)), uint32(unsafe.Sizeof(v)), &n, nil) == nil {
			out[0] += uint64(v.read)
			out[1] += uint64(v.written)
		}
		windows.CloseHandle(h)
	}
	return out
}

func topProcs(before map[[2]uint64]uint64, total uint64) (byCPU, byMem []proto.Proc, count int, now map[[2]uint64]uint64) {
	list, _ := snapshot()
	now = make(map[[2]uint64]uint64, len(list))
	group := map[string]*proto.Proc{}
	byCPU = []proto.Proc{}
	for _, p := range list {
		key := [2]uint64{uint64(p.pid), p.start}
		now[key] = p.ticks
		g := group[p.name]
		if g == nil {
			g = &proto.Proc{Name: p.name}
			group[p.name] = g
		}
		g.Count++
		g.Mem += p.mem
		if old, ok := before[key]; ok && total > 0 && p.ticks > old {
			g.CPU += 100 * float64(p.ticks-old) / float64(total)
		}
	}
	for _, p := range group {
		p.CPU = min(100, float64(int(p.CPU*10+.5))/10)
		byCPU = append(byCPU, *p)
	}
	byMem = slices.Clone(byCPU)
	slices.SortFunc(byCPU, func(a, b proto.Proc) int { return cmp.Or(cmp.Compare(b.CPU, a.CPU), cmp.Compare(a.Name, b.Name)) })
	slices.SortFunc(byMem, func(a, b proto.Proc) int { return cmp.Or(cmp.Compare(b.Mem, a.Mem), cmp.Compare(a.Name, b.Name)) })
	return byCPU[:min(len(byCPU), 6)], byMem[:min(len(byMem), 6)], len(list), now
}

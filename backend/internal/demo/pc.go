package demo

import (
	"cmp"
	"errors"
	"io/fs"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"labhub/internal/proto"
)

const (
	home     = "/C:/Users/Demo"
	maxFile  = 5 << 20
	maxTotal = 20 << 20
	gb       = 1 << 30
)

var (
	errNotEmpty = errors.New("the folder isn't empty")
	errGone     = errors.New("that program has already ended")
	errKept     = errors.New("labhub won't touch this: the server or labhub itself depends on it")
	control     = proto.Control{User: "SYSTEM", All: true, Agent: `C:\Program Files\labhub\labhub-agent.exe`}
)

type file struct {
	dir bool
	b   []byte
	at  time.Time
}

type pc struct {
	mu       sync.Mutex
	started  time.Time
	files    map[string]*file
	tasks    []proto.Task
	services []proto.Service
	events   []proto.Event
}

func newPC() *pc {
	now := time.Now()
	p := &pc{started: now.Add(-76 * time.Hour), files: map[string]*file{}}
	for _, d := range []string{"/C:", "/C:/Program Files", "/C:/Users", home, home + "/Desktop", home + "/Documents", home + "/Downloads", home + "/Music", home + "/Pictures", home + "/Videos", home + "/Documents/Invoices", "/C:/Windows", "/D:", "/D:/Backups", "/D:/Scans"} {
		p.files[d] = &file{dir: true, at: now.Add(-40 * 24 * time.Hour)}
	}
	for name, text := range map[string]string{
		home + "/Desktop/Read me.txt":                "This is a demo. Nothing here is real, so feel free to change or delete anything.\r\n\r\nTo take the demo away again, open Monitor and press Remove.\r\n",
		home + "/Documents/Things to do.txt":         "Order toner for the printer\r\nMove old scans to the server\r\nCall about the Friday backup\r\n",
		home + "/Documents/Stock.csv":                "Item,In stock,To order\r\nRouters,14,6\r\nPatch cables,120,0\r\nSwitches,3,5\r\n",
		home + "/Documents/Invoices/Invoice 1042.md": "# Invoice 1042\n\nMade up for the demo.\n",
		home + "/Documents/Invoices/Invoice 1043.md": "# Invoice 1043\n\nMade up for the demo.\n",
		home + "/Downloads/setup notes.txt":          "Nothing to set up.\r\n",
		"/D:/Backups/last backup.log":                "Backup finished. 1,204 files, 0 errors.\r\n",
	} {
		p.files[name] = &file{b: []byte(text), at: now.Add(-time.Duration(len(text)) * time.Hour)}
	}
	for i, t := range []proto.Task{{Name: "chrome.exe", User: "Demo", CPU: 6.2, Mem: 1840 << 20}, {Name: "ms-teams.exe", User: "Demo", CPU: 2.4, Mem: 640 << 20}, {Name: "excel.exe", User: "Demo", CPU: 1.1, Mem: 312 << 20}, {Name: "MsMpEng.exe", User: "SYSTEM", CPU: .3, Mem: 206 << 20, Protected: true}, {Name: "explorer.exe", User: "Demo", CPU: .4, Mem: 148 << 20}, {Name: "notepad.exe", User: "Demo", Mem: 24 << 20}, {Name: "spoolsv.exe", User: "SYSTEM", Mem: 18 << 20}, {Name: "labhub-agent.exe", User: "SYSTEM", CPU: .1, Mem: 14 << 20, Protected: true}, {Name: "svchost.exe", User: "SYSTEM", CPU: .2, Mem: 90 << 20, Protected: true}, {Name: "lsass.exe", User: "SYSTEM", Mem: 22 << 20, Protected: true}} {
		t.PID, t.Start, t.Mine = 1200+i*412, uint64(p.started.UnixMilli()), true
		p.tasks = append(p.tasks, t)
	}
	for _, s := range [][4]string{{"Spooler", "Print Spooler", "running", "auto"}, {"wuauserv", "Windows Update", "running", "manual"}, {"TermService", "Remote Desktop Services", "running", "auto"}, {"WSearch", "Windows Search", "running", "auto"}, {"MSSQL$SQLEXPRESS", "SQL Server (SQLEXPRESS)", "running", "auto"}, {"bthserv", "Bluetooth Support Service", "dead", "manual"}, {"Fax", "Fax", "dead", "manual"}, {"RemoteRegistry", "Remote Registry", "dead", "disabled"}, {"Dhcp", "DHCP Client", "running", "auto"}, {"Dnscache", "DNS Client", "running", "auto"}, {"mpssvc", "Windows Defender Firewall", "running", "auto"}, {"labhub-agent", "labhub agent", "running", "auto"}} {
		active := "active"
		if s[2] == "dead" {
			active = "inactive"
		}
		p.services = append(p.services, proto.Service{Name: s[0], Desc: s[1], Sub: s[2], Active: active, Start: s[3]})
	}
	p.events = []proto.Event{{Time: now.Add(-50 * time.Minute).Unix(), Log: "Application", Source: "Application Error", Text: "EXCEL.EXE stopped working"}, {Time: now.Add(-26 * time.Hour).Unix(), Log: "System", Source: "Service Control Manager", Text: "The Print Spooler service ended unexpectedly"}, {Time: now.Add(-76 * time.Hour).Unix(), Log: "System", Source: "Kernel-Power", Text: "The system restarted without shutting down properly first", Critical: true}}
	return p
}

func (p *pc) info() *proto.Info {
	p.mu.Lock()
	defer p.mu.Unlock()
	d := &proto.Detail{CPUModel: "Demo processor", Cores: []float64{}, Disks: []proto.Disk{{Path: "C:", Used: 328 * gb, Total: 476 * gb}, {Path: "D:", Used: 782 * gb, Total: 931 * gb}},
		MemCache: 3 * gb, SwapUsed: gb * 6 / 5, SwapTotal: 4 * gb, NetRx: jitter(520e3, 400e3), NetTx: jitter(80e3, 60e3), DiskRead: jitter(2e6, 2e6), DiskWrite: jitter(9e5, 8e5), Procs: 180 + len(p.tasks)}
	cpu := 0.0
	for range 8 {
		c := float64(int(jitter(13, 11)))
		d.Cores = append(d.Cores, c)
		cpu += c / 8
	}
	for _, t := range p.tasks {
		d.TopCPU = append(d.TopCPU, proto.Proc{Name: t.Name, Count: 1, CPU: t.CPU, Mem: t.Mem})
	}
	d.TopMem = slices.Clone(d.TopCPU)
	slices.SortFunc(d.TopCPU, func(a, b proto.Proc) int { return cmp.Compare(b.CPU, a.CPU) })
	slices.SortFunc(d.TopMem, func(a, b proto.Proc) int { return cmp.Compare(b.Mem, a.Mem) })
	d.TopCPU, d.TopMem = d.TopCPU[:min(len(d.TopCPU), 6)], d.TopMem[:min(len(d.TopMem), 6)]
	d.Services = &proto.ServiceCount{Failed: []string{}}
	for _, s := range p.services {
		if s.Sub == "running" {
			d.Services.Running++
		}
	}
	d.Health = &proto.Health{Updates: 4, Security: 2, Reboot: true, Users: []proto.Login{{User: "Demo"}}, GPUs: []proto.GPU{}, ReadOnly: []string{}, Gateway: jitter(3, 1),
		Ports:   []proto.Port{{Port: 135, Open: true, Program: "Windows"}, {Port: 445, Open: true, Program: "Windows"}, {Port: 3389, Open: true, Program: "Windows"}, {Port: 1433, Program: "sqlservr"}},
		Smart:   []proto.DiskHealth{{Device: "Demo SSD 500GB", Model: "SSD", OK: true, Temp: 38, Worn: 4, Hours: 6210}, {Device: "Demo HDD 1TB", Model: "HDD", OK: true, Temp: 34, Hours: 14980}},
		Windows: &proto.Windows{Antivirus: "Microsoft Defender", AntivirusOn: 1, Firewall: 1, Events: p.events}}
	used := uint64(jitter(7.4*gb, .3*gb))
	return &proto.Info{Hostname: "DEMO-PC", OS: "Windows 11 Pro (demo)", Arch: "demo", Platform: "windows", Version: proto.Version, User: "SYSTEM", CPU: cpu, MemUsed: used, MemTotal: 16 * gb,
		Uptime: uint64(time.Since(p.started).Seconds()), Detail: d, Features: []string{proto.FeatureFiles, proto.FeatureServices, proto.FeatureRanges, proto.FeatureControl, proto.FeatureTerms}}
}

// ---- programs and services ----

func (p *pc) taskList() *proto.TaskList {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := &proto.TaskList{Control: control, Tasks: slices.Clone(p.tasks)}
	for i := range out.Tasks {
		t := &out.Tasks[i]
		t.CPU = float64(int(jitter(t.CPU, t.CPU/3)*10)) / 10
	}
	return out
}

func (p *pc) endTask(pid int) (*proto.TaskEnd, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	i := slices.IndexFunc(p.tasks, func(t proto.Task) bool { return t.PID == pid })
	if i < 0 {
		return nil, errGone
	}
	if p.tasks[i].Protected {
		return nil, errKept
	}
	p.tasks = slices.Delete(p.tasks, i, i+1)
	return &proto.TaskEnd{Gone: true}, nil
}

func (p *pc) serviceList() []proto.Service {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.services)
}

func (p *pc) serviceDo(name, action string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	i := slices.IndexFunc(p.services, func(s proto.Service) bool { return strings.EqualFold(s.Name, name) })
	if i < 0 {
		return errors.New("there is no such service")
	}
	s := &p.services[i]
	if slices.Contains([]string{"Dhcp", "Dnscache", "mpssvc", "labhub-agent"}, s.Name) && action != "start" {
		return errKept
	}
	if s.Start == "disabled" {
		return errors.New("it is disabled in Windows")
	}
	if action == "stop" {
		s.Active, s.Sub = "inactive", "dead"
	} else {
		s.Active, s.Sub = "active", "running"
	}
	return nil
}

// ---- files ----

func (p *pc) list(dir string) (*proto.FSListing, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if f := p.files[dir]; dir != "/" && (f == nil || !f.dir) {
		return nil, fs.ErrNotExist
	}
	out := &proto.FSListing{Path: dir, Entries: []proto.FSEntry{}}
	for name, f := range p.files {
		if path.Dir(name) != dir {
			continue
		}
		e := proto.FSEntry{Name: path.Base(name), Type: "file", Size: int64(len(f.b)), MTime: f.at.Unix(), Mode: "-rw-rw-rw-"}
		if f.dir {
			e.Type, e.Mode = "dir", "drwxrwxrwx"
		}
		out.Entries = append(out.Entries, e)
	}
	slices.SortFunc(out.Entries, func(a, b proto.FSEntry) int { return cmp.Compare(a.Name, b.Name) })
	return out, nil
}

func (p *pc) read(name string) ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	f := p.files[name]
	if f == nil {
		return nil, fs.ErrNotExist
	}
	if f.dir {
		return nil, errors.New("not a regular file")
	}
	return f.b, nil // never changed, only replaced
}

func (p *pc) mayPut(name string, overwrite bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.mayPutLocked(name, overwrite)
}

func (p *pc) mayPutLocked(name string, overwrite bool) error {
	if up := p.files[path.Dir(name)]; up == nil || !up.dir {
		return fs.ErrNotExist
	}
	if strings.ContainsAny(strings.TrimPrefix(path.Base(name), "/"), `\:*?"<>|`) || len(name) > 400 {
		return errors.New("Windows doesn't allow that name")
	}
	if f := p.files[name]; f != nil && (!overwrite || f.dir) {
		return fs.ErrExist
	}
	return nil
}

func (p *pc) put(name string, b []byte, dir, overwrite bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.mayPutLocked(name, overwrite); err != nil {
		return err
	}
	total := len(b)
	for n, f := range p.files {
		if n != name {
			total += len(f.b)
		}
	}
	if total > maxTotal || len(p.files) >= 2000 {
		return errors.New("the demo is full: delete something first")
	}
	p.files[name] = &file{dir: dir, b: b, at: time.Now()}
	return nil
}

func isDrive(name string) bool { return path.Dir(name) == "/" }

func (p *pc) rename(from, to string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	f := p.files[from]
	if f == nil || isDrive(from) {
		return fs.ErrNotExist
	}
	if strings.HasPrefix(to, from+"/") {
		return errors.New("a folder can't go inside itself")
	}
	if err := p.mayPutLocked(to, false); err != nil {
		return err
	}
	moved := map[string]*file{}
	for n, x := range p.files {
		if n == from || strings.HasPrefix(n, from+"/") {
			moved[to+n[len(from):]] = x
			delete(p.files, n)
		}
	}
	for n, x := range moved {
		p.files[n] = x
	}
	return nil
}

func (p *pc) remove(name string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.files[name] == nil {
		return fs.ErrNotExist
	}
	if isDrive(name) {
		return errKept
	}
	for n := range p.files {
		if strings.HasPrefix(n, name+"/") {
			return errNotEmpty
		}
	}
	delete(p.files, name)
	return nil
}

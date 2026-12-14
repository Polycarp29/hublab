package main

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"labhub/internal/proto"
)

// ---- programs ----

type procStat struct {
	pid     uint32
	name    string
	start   uint64 // in ms: browsers can't hold the full number
	ticks   uint64 // CPU time used, in 100 ns
	mem     uint64
	session uint32
}

// ntBlock asks Windows for a table whose size is not known beforehand. The memory is aligned.
func ntBlock(class int32) ([]byte, error) {
	size := uint32(256 << 10)
	for range 8 {
		words := make([]uint64, size/8)
		var need uint32
		err := windows.NtQuerySystemInformation(class, unsafe.Pointer(&words[0]), size, &need)
		if err == nil {
			return unsafe.Slice((*byte)(unsafe.Pointer(&words[0])), min(need, size)), nil
		}
		if !errors.Is(err, windows.STATUS_INFO_LENGTH_MISMATCH) && !errors.Is(err, windows.STATUS_BUFFER_TOO_SMALL) {
			return nil, err
		}
		size = (max(size*2, need+64<<10) + 7) &^ 7
	}
	return nil, errors.New("Windows keeps changing its list")
}

func snapshot() ([]procStat, error) {
	b, err := ntBlock(windows.SystemProcessInformation)
	if err != nil {
		return nil, err
	}
	var out []procStat
	for at := 0; at+int(unsafe.Sizeof(windows.SYSTEM_PROCESS_INFORMATION{})) <= len(b); {
		p := (*windows.SYSTEM_PROCESS_INFORMATION)(unsafe.Pointer(&b[at]))
		if p.UniqueProcessID != 0 { // 0 is idling
			out = append(out, procStat{pid: uint32(p.UniqueProcessID), name: p.ImageName.String(), start: uint64(p.CreateTime) / 10000, ticks: uint64(p.KernelTime + p.UserTime), mem: uint64(p.WorkingSetSize), session: p.SessionID})
		}
		if p.NextEntryOffset == 0 {
			break
		}
		at += int(p.NextEntryOffset)
	}
	return out, nil
}

var procUsers struct {
	sync.Mutex
	m map[[2]uint64]string
}

// procUser is who a program runs as, or "" if we may not know.
func procUser(p procStat) string {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, p.pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	var tok windows.Token
	if windows.OpenProcessToken(h, windows.TOKEN_QUERY, &tok) != nil {
		return ""
	}
	defer tok.Close()
	u, err := tok.GetTokenUser()
	if err != nil {
		return ""
	}
	name, _, _, err := u.User.Sid.LookupAccount("")
	if err != nil {
		return ""
	}
	return name
}

// Ending one of these stops Windows itself, or locks labhub out.
var vital = []string{"system", "registry", "secure system", "memory compression", "smss.exe", "csrss.exe", "wininit.exe", "winlogon.exe", "services.exe", "lsass.exe", "lsaiso.exe", "svchost.exe", "fontdrvhost.exe", "dwm.exe", "tailscaled.exe", agentProgram}

func protected(p procStat) bool {
	return p.pid <= 4 || int(p.pid) == os.Getpid() || int(p.pid) == os.Getppid() || p.name == "" || slices.Contains(vital, strings.ToLower(p.name))
}

var taskSample struct {
	sync.Mutex
	at    time.Time
	ticks map[[2]uint64]uint64 // by pid and start time
}

func listTasks() (*proto.TaskList, error) {
	s := &taskSample
	s.Lock()
	defer s.Unlock()
	keep := func(list []procStat) {
		s.ticks, s.at = make(map[[2]uint64]uint64, len(list)), time.Now()
		for _, p := range list {
			s.ticks[[2]uint64{uint64(p.pid), p.start}] = p.ticks
		}
	}
	if time.Since(s.at) > 30*time.Second {
		list, err := snapshot()
		if err != nil {
			return nil, err
		}
		keep(list)
		time.Sleep(400 * time.Millisecond)
	}
	list, err := snapshot()
	if err != nil {
		return nil, err
	}
	room := time.Since(s.at).Seconds() * 1e7 * float64(cpuCount())
	c := control()
	out := &proto.TaskList{Control: c, Tasks: make([]proto.Task, 0, len(list))}
	u := &procUsers
	u.Lock()
	users := make(map[[2]uint64]string, len(list))
	for _, p := range list {
		key := [2]uint64{uint64(p.pid), p.start}
		who, ok := u.m[key]
		if !ok {
			who = procUser(p)
		}
		users[key] = who
		t := proto.Task{PID: int(p.pid), Start: p.start, Name: p.name, User: who, Mine: c.All || strings.EqualFold(who, c.User), Mem: p.mem, Protected: protected(p)}
		if old, ok := s.ticks[key]; ok && p.ticks > old && room > 0 {
			t.CPU = min(100, float64(int(float64(p.ticks-old)/room*1000+.5))/10)
		}
		out.Tasks = append(out.Tasks, t)
	}
	u.m = users
	u.Unlock()
	slices.SortFunc(out.Tasks, func(a, b proto.Task) int { return cmp.Or(cmp.Compare(b.CPU, a.CPU), cmp.Compare(b.Mem, a.Mem)) })
	out.Tasks = out.Tasks[:min(len(out.Tasks), 3000)]
	if time.Since(s.at) > time.Second {
		keep(list)
	}
	return out, nil
}

// endTask ends a program at once: one without a window can't be asked.
func endTask(req proto.FSReq) (*proto.TaskEnd, error) {
	list, err := snapshot()
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(list, func(p procStat) bool { return int(p.pid) == req.PID && p.start == req.Start })
	if i < 0 {
		return nil, errChanged
	}
	if protected(list[i]) {
		return nil, errProtected
	}
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(req.PID))
	if err != nil {
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return nil, errNotMine
		}
		return nil, errChanged
	}
	defer windows.CloseHandle(h)
	// While we hold it, its number can't go to another program.
	var start, x, y, z windows.Filetime
	if err := windows.GetProcessTimes(h, &start, &x, &y, &z); err != nil {
		return nil, err
	}
	if (uint64(start.HighDateTime)<<32|uint64(start.LowDateTime))/10000 != req.Start {
		return nil, errChanged
	}
	if err := windows.TerminateProcess(h, 1); err != nil {
		if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
			return nil, errNotMine
		}
		return nil, err
	}
	ev, _ := windows.WaitForSingleObject(h, 3000)
	return &proto.TaskEnd{Gone: ev == windows.WAIT_OBJECT_0}, nil
}

var elevated = sync.OnceValue(func() bool {
	if agentUser() == "SYSTEM" {
		return true
	}
	return windows.GetCurrentProcessToken().IsElevated()
})

func control() proto.Control {
	return proto.Control{User: agentUser(), All: elevated(), Agent: installedPath()}
}

// ---- services ----

func scm(access uint32) (windows.Handle, error) {
	return windows.OpenSCManager(nil, nil, access)
}

var startKinds struct {
	sync.Mutex
	at time.Time
	m  map[string]uint32
}

func listServices() ([]proto.Service, error) {
	h, err := scm(windows.SC_MANAGER_CONNECT | windows.SC_MANAGER_ENUMERATE_SERVICE)
	if err != nil {
		return nil, err
	}
	defer windows.CloseServiceHandle(h)
	var words []uint64
	var size, need, count uint32
	for range 6 {
		var p *byte
		if size > 0 {
			words = make([]uint64, size/8+1)
			p = (*byte)(unsafe.Pointer(&words[0]))
		}
		err = windows.EnumServicesStatusEx(h, windows.SC_ENUM_PROCESS_INFO, windows.SERVICE_WIN32, windows.SERVICE_STATE_ALL, p, size, &need, &count, nil, nil)
		if !errors.Is(err, windows.ERROR_MORE_DATA) {
			break
		}
		size += need + 4096
	}
	if err != nil {
		return nil, err
	}
	out := make([]proto.Service, 0, count)
	if count == 0 {
		return out, nil
	}
	k := &startKinds
	k.Lock()
	defer k.Unlock()
	if time.Since(k.at) > time.Minute {
		k.m, k.at = map[string]uint32{}, time.Now()
	}
	for _, s := range unsafe.Slice((*windows.ENUM_SERVICE_STATUS_PROCESS)(unsafe.Pointer(&words[0])), count) {
		v := proto.Service{Name: windows.UTF16PtrToString(s.ServiceName), Desc: windows.UTF16PtrToString(s.DisplayName)}
		kind, ok := k.m[v.Name]
		if !ok {
			kind = startKind(h, s.ServiceName)
			k.m[v.Name] = kind
		}
		switch kind {
		case windows.SERVICE_AUTO_START:
			v.Start = "auto"
		case windows.SERVICE_DEMAND_START:
			v.Start = "manual"
		case windows.SERVICE_DISABLED:
			v.Start = "disabled"
		}
		p := s.ServiceStatusProcess
		switch p.CurrentState {
		case windows.SERVICE_RUNNING:
			v.Active, v.Sub = "active", "running"
		case windows.SERVICE_START_PENDING, windows.SERVICE_CONTINUE_PENDING:
			v.Active, v.Sub = "activating", "starting"
		case windows.SERVICE_STOP_PENDING:
			v.Active, v.Sub = "deactivating", "stopping"
		case windows.SERVICE_PAUSED, windows.SERVICE_PAUSE_PENDING:
			v.Active, v.Sub = "active", "paused"
		default:
			v.Active, v.Sub = "inactive", "dead"
			// 1077: not started since the computer was.
			if e := p.Win32ExitCode; v.Start == "auto" && e != 0 && e != uint32(windows.ERROR_SERVICE_NEVER_STARTED) {
				v.Active, v.Sub = "failed", "failed"
			}
		}
		out = append(out, v)
	}
	return out, nil
}

func startKind(scm windows.Handle, name *uint16) uint32 {
	h, err := windows.OpenService(scm, name, windows.SERVICE_QUERY_CONFIG)
	if err != nil {
		return 99
	}
	defer windows.CloseServiceHandle(h)
	words := make([]uint64, 1024) // Windows never needs more than 8 KB
	c := (*windows.QUERY_SERVICE_CONFIG)(unsafe.Pointer(&words[0]))
	var need uint32
	if windows.QueryServiceConfig(h, c, 8192, &need) != nil {
		return 99
	}
	return c.StartType
}

func countServices() *proto.ServiceCount {
	list, err := listServices()
	if err != nil {
		return nil
	}
	c := &proto.ServiceCount{Failed: []string{}}
	for _, s := range list {
		switch {
		case s.Active == "failed":
			c.FailedCount++
			if len(c.Failed) < 10 {
				c.Failed = append(c.Failed, cmp.Or(s.Desc, s.Name))
			}
		case s.Sub == "running":
			c.Running++
		}
	}
	return c
}

var unitName = regexp.MustCompile(`^[^\x00-\x1f/\\]{1,256}$`)

// Windows, the network or labhub would go with these.
var vitalServices = []string{serviceName, "rpcss", "rpceptmapper", "dcomlaunch", "lsm", "samss", "plugplay", "power", "profsvc", "eventlog", "brokerinfrastructure", "systemeventsbroker", "schedule", "cryptsvc", "keyiso", "vaultsvc",
	"dhcp", "dnscache", "nsi", "netprofm", "nlasvc", "wlansvc", "dot3svc", "bfe", "mpssvc", "tailscale"}

func unitAllowed(name, action string) error {
	if !unitName.MatchString(name) || !slices.Contains([]string{"start", "stop", "restart"}, action) {
		return errors.New("that isn't something labhub can do")
	}
	if action != "start" && slices.Contains(vitalServices, strings.ToLower(name)) {
		return errProtected
	}
	return nil
}

func controlService(req proto.FSReq) error {
	if err := unitAllowed(req.Unit, req.Action); err != nil {
		return err
	}
	access := uint32(windows.SERVICE_QUERY_STATUS | windows.SERVICE_ENUMERATE_DEPENDENTS)
	if req.Action != "stop" {
		access |= windows.SERVICE_START
	}
	if req.Action != "start" {
		access |= windows.SERVICE_STOP
	}
	mh, err := scm(windows.SC_MANAGER_CONNECT)
	if err != nil {
		return err
	}
	defer windows.CloseServiceHandle(mh)
	name, err := windows.UTF16PtrFromString(req.Unit)
	if err != nil {
		return err
	}
	h, err := windows.OpenService(mh, name, access)
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return errNotMine
	}
	if err != nil {
		return serviceErr(err)
	}
	s := &mgr.Service{Name: req.Unit, Handle: h}
	defer s.Close()
	if req.Action != "start" {
		if err := stopService(s, 60*time.Second); err != nil {
			return err
		}
	}
	if req.Action == "stop" {
		return nil
	}
	if err := s.Start(); err != nil && !errors.Is(err, windows.ERROR_SERVICE_ALREADY_RUNNING) {
		return serviceErr(err)
	}
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(300 * time.Millisecond) {
		st, err := s.Query()
		if err != nil {
			return err
		}
		switch {
		case st.State == svc.Running:
			return nil
		case st.State == svc.Stopped && st.Win32ExitCode != 0:
			return fmt.Errorf("it stopped again at once: %w", windows.Errno(st.Win32ExitCode))
		case st.State == svc.Stopped:
			return nil // it had nothing to do
		}
	}
	return errors.New("it is taking too long; check again in a while")
}

func serviceErr(err error) error {
	switch {
	case errors.Is(err, windows.ERROR_SERVICE_DISABLED):
		return errors.New("it is disabled in Windows")
	case errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST):
		return errors.New("there is no such service")
	case errors.Is(err, windows.ERROR_INVALID_SERVICE_CONTROL), errors.Is(err, windows.ERROR_SERVICE_CANNOT_ACCEPT_CTRL):
		return errors.New("Windows doesn't let this one be stopped now")
	}
	return err
}

func stopService(s *mgr.Service, limit time.Duration) error {
	st, err := s.Query()
	if err != nil {
		return err
	}
	if st.State != svc.Stopped {
		if deps, err := s.ListDependentServices(svc.Active); err == nil && len(deps) > 0 {
			return fmt.Errorf("stop what depends on it first: %s", strings.Join(deps, ", "))
		}
		if _, err := s.Control(svc.Stop); err != nil && !errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE) {
			return serviceErr(err)
		}
	}
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		if st, err = s.Query(); err != nil {
			return err
		}
		if st.State == svc.Stopped {
			return nil
		}
	}
	return errors.New("it is taking too long to stop; check again in a while")
}

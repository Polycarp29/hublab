package main

import (
	"cmp"
	"encoding/binary"
	"encoding/json"
	"log"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"labhub/internal/proto"
)

var (
	iphlpapi  = windows.NewLazySystemDLL("iphlpapi.dll")
	tcpTable  = iphlpapi.NewProc("GetExtendedTcpTable")
	icmpOpen  = iphlpapi.NewProc("IcmpCreateFile")
	icmpClose = iphlpapi.NewProc("IcmpCloseHandle")
	icmpSend  = iphlpapi.NewProc("IcmpSendEcho")
	wtsapi32  = windows.NewLazySystemDLL("wtsapi32.dll")
	wtsQuery  = wtsapi32.NewProc("WTSQuerySessionInformationW")
)

func lookHealth(old *proto.Health, slow bool) (h *proto.Health) {
	h = &proto.Health{Updates: -1, Security: -1, FailedLogins: -1, Gateway: -1, Smart: []proto.DiskHealth{}, GPUs: []proto.GPU{}, ReadOnly: []string{},
		Windows: &proto.Windows{AntivirusOn: -1, ListAge: -1, Firewall: -1, Events: []proto.Event{}}}
	defer func() {
		if r := recover(); r != nil {
			log.Printf("health: %v", r)
		}
	}()
	if old != nil {
		h.Updates, h.Security, h.FailedLogins, h.Smart = old.Updates, old.Security, old.FailedLogins, old.Smart
		if old.Windows != nil {
			*h.Windows = *old.Windows
		}
	}
	h.Power = power()
	const cv = `SOFTWARE\Microsoft\Windows\CurrentVersion\`
	h.Reboot = regExists(cv+`Component Based Servicing\RebootPending`) || regExists(cv+`WindowsUpdate\Auto Update\RebootRequired`)
	h.Users = loggedIn()
	h.Ports = openPorts()
	h.Gateway = gatewayDelay()
	h.Windows.Firewall = firewall()
	if slow {
		askPowerShell(h)
	}
	return h
}

func power() *proto.Power {
	var s struct {
		ac, flag, percent, saver byte
		life, full               uint32
	}
	r, _, _ := systemPower.Call(uintptr(unsafe.Pointer(&s)))
	if r == 0 || s.flag == 255 || s.flag&128 != 0 { // unknown, or no battery
		return nil
	}
	p := &proto.Power{Mains: s.ac != 0, Battery: -1, Minutes: -1}
	if s.percent <= 100 {
		p.Battery = int(s.percent)
	}
	if !p.Mains && s.life != 0xFFFFFFFF {
		p.Minutes = int(s.life / 60)
	}
	return p
}

// loggedIn lists who has a session, at the computer or over Remote Desktop.
func loggedIn() []proto.Login {
	out := []proto.Login{}
	var first *windows.WTS_SESSION_INFO
	var n uint32
	if windows.WTSEnumerateSessions(0, 0, 1, &first, &n) != nil {
		return out
	}
	defer windows.WTSFreeMemory(uintptr(unsafe.Pointer(first)))
	ask := func(id uint32, what uintptr) string {
		var p *uint16
		var size uint32
		r, _, _ := wtsQuery.Call(0, uintptr(id), what, uintptr(unsafe.Pointer(&p)), uintptr(unsafe.Pointer(&size)))
		if r == 0 || p == nil {
			return ""
		}
		defer windows.WTSFreeMemory(uintptr(unsafe.Pointer(p)))
		return windows.UTF16PtrToString(p)
	}
	for _, s := range unsafe.Slice(first, n) {
		const userName, clientName = 5, 10
		if u := ask(s.SessionID, userName); u != "" && len(out) < 20 {
			out = append(out, proto.Login{User: u, From: ask(s.SessionID, clientName)})
		}
	}
	return out
}

func openPorts() []proto.Port {
	type key struct {
		port int
		all  bool
	}
	found := map[key]uint32{}
	table := func(family uintptr) []byte {
		const listeners = 3
		size := uint32(16 << 10)
		for range 5 {
			b := make([]byte, size)
			r, _, _ := tcpTable.Call(uintptr(unsafe.Pointer(&b[0])), uintptr(unsafe.Pointer(&size)), 0, family, listeners, 0)
			if r == 0 {
				return b
			}
			if r != uintptr(windows.ERROR_INSUFFICIENT_BUFFER) {
				break
			}
		}
		return nil
	}
	add := func(b []byte, row, addr, addrLen, port, pid int) {
		if len(b) < 4 {
			return
		}
		n := int(binary.LittleEndian.Uint32(b))
		for i := range n {
			at := 4 + i*row
			if at+row > len(b) {
				return
			}
			r := b[at:]
			ip := net.IP(r[addr : addr+addrLen])
			found[key{int(binary.BigEndian.Uint16(r[port:])), !ip.IsLoopback()}] = binary.LittleEndian.Uint32(r[pid:])
		}
	}
	add(table(windows.AF_INET), 24, 4, 4, 8, 20)
	add(table(windows.AF_INET6), 56, 0, 16, 20, 52)
	names := map[uint32]string{}
	if list, err := snapshot(); err == nil {
		for _, p := range list {
			names[p.pid] = strings.TrimSuffix(p.name, ".exe")
		}
	}
	out := []proto.Port{}
	for k, pid := range found {
		if !k.all {
			if _, also := found[key{k.port, true}]; also {
				continue
			}
		}
		name := names[pid]
		if name == "svchost" || name == "System" {
			name = "Windows"
		}
		out = append(out, proto.Port{Port: k.port, Open: k.all, Program: name})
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

// gatewayDelay is the round trip to the router in milliseconds.
func gatewayDelay() float64 {
	var gw net.IP
	best := uint32(0xFFFFFFFF)
	for _, a := range adapters() {
		if a.OperStatus != windows.IfOperStatusUp {
			continue
		}
		for g := a.FirstGatewayAddress; g != nil; g = g.Next {
			if ip := g.Address.IP().To4(); ip != nil && a.Ipv4Metric < best {
				gw, best = slices.Clone(ip), a.Ipv4Metric
			}
		}
	}
	if gw == nil {
		return -1
	}
	h, _, _ := icmpOpen.Call()
	if windows.Handle(h) == windows.InvalidHandle || h == 0 {
		return -1
	}
	defer icmpClose.Call(h)
	data := []byte("labhub")
	reply := make([]uint64, 32)
	start := time.Now()
	n, _, _ := icmpSend.Call(h, uintptr(binary.LittleEndian.Uint32(gw)), uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)), 0, uintptr(unsafe.Pointer(&reply[0])), uintptr(len(reply)*8), 1000)
	took := time.Since(start)
	if n == 0 || uint32(reply[0]>>32) != 0 { // the address, then the status
		return -1
	}
	return float64(took.Microseconds()) / 1000 // Windows itself only knows whole ones
}

func firewall() int {
	on := 1
	for _, p := range []string{"StandardProfile", "PublicProfile", "DomainProfile"} {
		n, ok := regNumber(`SYSTEM\CurrentControlSet\Services\SharedAccess\Parameters\FirewallPolicy\`+p, "EnableFirewall")
		if !ok {
			return -1
		}
		if n == 0 {
			on = 0
		}
	}
	return on
}

// What only PowerShell can tell in a reasonable way. It looks, and changes nothing.
const healthScript = `
$ErrorActionPreference='SilentlyContinue'; $ProgressPreference='SilentlyContinue'
[Console]::OutputEncoding=New-Object Text.UTF8Encoding $false
$r=@{updates=-1;security=-1;failed=-1;antivirus='';antivirus_on=-1;list_age=-1;disks=@();events=@()}
try {
  $m=Get-MpComputerStatus -ErrorAction Stop
  if ($m.AMRunningMode -eq 'Normal' -or $m.AntivirusEnabled) {
    $r.antivirus='Microsoft Defender'; $r.antivirus_on=[int]([bool]($m.AntivirusEnabled -and $m.RealTimeProtectionEnabled)); $r.list_age=[int]$m.AntivirusSignatureAge
  }
} catch {}
try {
  foreach ($a in @(Get-CimInstance -Namespace root/SecurityCenter2 -ClassName AntiVirusProduct -ErrorAction Stop)) {
    if ($a.displayName -notmatch 'Defender' -and ($a.productState -band 0x1000)) {
      $r.antivirus=[string]$a.displayName; $r.antivirus_on=1; $r.list_age=$(if ($a.productState -band 0x10) {30} else {0})
    }
  }
} catch {}
try {
  foreach ($d in @(Get-PhysicalDisk -ErrorAction Stop)) {
    $c=$d | Get-StorageReliabilityCounter
    $r.disks+=@{device=[string]$d.FriendlyName;model=[string]$d.MediaType;ok=($d.HealthStatus -ne 'Unhealthy' -and $d.HealthStatus -ne 2);temp=[double]$c.Temperature;worn=[int]$c.Wear;hours=[int]$c.PowerOnHours}
  }
} catch {}
try { $r.failed=@(Get-WinEvent -FilterHashtable @{LogName='Security';Id=4625;StartTime=(Get-Date).AddDays(-1)} -MaxEvents 5000 -ErrorAction Stop).Count }
catch { if ($_.FullyQualifiedErrorId -like 'NoMatchingEventsFound*') { $r.failed=0 } }
try {
  $epoch=[datetime]'1970-01-01'
  foreach ($e in @(Get-WinEvent -FilterHashtable @{LogName='System','Application';Level=1,2;StartTime=(Get-Date).AddDays(-7)} -MaxEvents 12 -ErrorAction Stop)) {
    $t=([string]$e.Message -split "[\r\n]")[0]; if ($t.Length -gt 200) { $t=$t.Substring(0,200) }
    $r.events+=@{time=[long]($e.TimeCreated.ToUniversalTime()-$epoch).TotalSeconds;log=[string]$e.LogName;source=[string]$e.ProviderName;text=$t;critical=($e.Level -eq 1)}
  }
} catch {}
try {
  $u=(New-Object -ComObject Microsoft.Update.Session).CreateUpdateSearcher().Search("IsInstalled=0 and IsHidden=0 and Type='Software'").Updates
  $r.updates=[int]$u.Count; $n=0
  foreach ($x in $u) { foreach ($c in $x.Categories) { if ($c.CategoryID -eq '0fa1201d-4330-4fa8-8ae9-b877473b6441') { $n++; break } } }
  $r.security=$n
} catch {}
ConvertTo-Json -InputObject $r -Depth 4 -Compress
`

func askPowerShell(h *proto.Health) {
	ps := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	text, err := output(5*time.Minute, ps, "-NoProfile", "-NonInteractive", "-Command", healthScript)
	if err != nil {
		log.Printf("health: PowerShell: %v", err)
		return
	}
	parseHealth(text, h)
}

func parseHealth(text string, h *proto.Health) {
	i := strings.IndexByte(text, '{')
	if i < 0 {
		return
	}
	var r struct {
		Updates, Security, Failed int
		Antivirus                 string
		AntivirusOn               int `json:"antivirus_on"`
		ListAge                   int `json:"list_age"`
		Disks                     []proto.DiskHealth
		Events                    []proto.Event
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(text[i:])), &r); err != nil {
		log.Printf("health: %v", err)
		return
	}
	h.Updates, h.Security, h.FailedLogins = r.Updates, r.Security, r.Failed
	h.Windows.Antivirus, h.Windows.AntivirusOn, h.Windows.ListAge = r.Antivirus, r.AntivirusOn, r.ListAge
	h.Smart = append([]proto.DiskHealth{}, r.Disks...)
	h.Windows.Events = append([]proto.Event{}, r.Events...)
}

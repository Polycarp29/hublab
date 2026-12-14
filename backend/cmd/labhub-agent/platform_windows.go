package main

import (
	"errors"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/user"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"labhub/internal/proto"
)

var features = []string{proto.FeatureFiles, proto.FeatureSync, proto.FeatureServices, proto.FeatureRanges, proto.FeatureControl, proto.FeatureTerms, proto.FeatureTLS}

const platform = "windows"

func platformCommand(name string, args []string) bool {
	switch name {
	case "service":
		serviceMain(args)
	case "uninstall-service":
		if err := removeService(); err != nil {
			log.Fatal(err)
		}
	default:
		return false
	}
	return true
}

func platformFlags() {}

func platformStop() {}

func platformBusy() bool { return false }

var agentUser = sync.OnceValue(func() string {
	u, err := user.Current()
	if err != nil {
		return ""
	}
	if u.Uid == "S-1-5-18" {
		return "SYSTEM"
	}
	return u.Username[strings.LastIndexByte(u.Username, '\\')+1:]
})

func uptime() uint64 { return uint64(windows.DurationSinceBoot().Seconds()) }

// regString reads a text from HKEY_LOCAL_MACHINE, or "".
func regString(key, name string) string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, key, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	s, kind, err := k.GetStringValue(name)
	if err != nil {
		return ""
	}
	if kind == registry.EXPAND_SZ {
		if x, err := registry.ExpandString(s); err == nil {
			s = x
		}
	}
	return strings.TrimSpace(s)
}

func regNumber(key, name string) (uint64, bool) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, key, registry.QUERY_VALUE)
	if err != nil {
		return 0, false
	}
	defer k.Close()
	n, _, err := k.GetIntegerValue(name)
	return n, err == nil
}

func regExists(key string) bool {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, key, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	k.Close()
	return true
}

const ntKey = `SOFTWARE\Microsoft\Windows NT\CurrentVersion`

var osName = sync.OnceValue(func() string {
	name := regString(ntKey, "ProductName")
	if name == "" {
		return "Windows"
	}
	// Windows 11 still calls itself 10 here.
	if v := windows.RtlGetVersion(); v.BuildNumber >= 22000 {
		name = strings.Replace(name, "Windows 10", "Windows 11", 1)
	}
	if v := regString(ntKey, "DisplayVersion"); v != "" {
		name += " " + v
	}
	return name
})

// ---- network cards ----

// adapters lists the network cards that Windows has.
func adapters() []*windows.IpAdapterAddresses {
	size := uint32(32 << 10)
	for range 4 {
		buf := make([]uint64, size/8+1) // aligned
		first := (*windows.IpAdapterAddresses)(unsafe.Pointer(&buf[0]))
		err := windows.GetAdaptersAddresses(windows.AF_UNSPEC, windows.GAA_FLAG_INCLUDE_GATEWAYS|windows.GAA_FLAG_SKIP_ANYCAST|windows.GAA_FLAG_SKIP_MULTICAST, 0, first, &size)
		if errors.Is(err, windows.ERROR_BUFFER_OVERFLOW) {
			continue
		}
		if err != nil {
			return nil
		}
		var out []*windows.IpAdapterAddresses
		for a := first; a != nil; a = a.Next {
			out = append(out, a)
		}
		return out
	}
	return nil
}

const (
	ifEthernet = 6
	ifWifi     = 71
)

// cardRow is a real network card's numbers; ok = it is one, not a VPN or the like.
func cardRow(index uint32) (windows.MibIfRow2, bool) {
	row := windows.MibIfRow2{InterfaceIndex: index}
	if windows.GetIfEntry2Ex(windows.MibIfEntryNormal, &row) != nil {
		return row, false
	}
	return row, row.InterfaceAndOperStatusFlags&1 != 0 && (row.Type == ifEthernet || row.Type == ifWifi)
}

func nics() []proto.NIC {
	var out []proto.NIC
	for _, a := range adapters() {
		row, ok := cardRow(a.IfIndex)
		if !ok || a.PhysicalAddressLength != 6 {
			continue
		}
		out = append(out, proto.NIC{Name: windows.UTF16PtrToString(a.FriendlyName), MAC: net.HardwareAddr(a.PhysicalAddress[:6]).String(), Wireless: row.Type == ifWifi})
	}
	return out
}

// ---- files ----
//
// The hub and the web app know paths that start with /. The drives are folders
// in there: /C:/Users is C:\Users.

const keepsModes = false

func hiddenFile(fi fs.FileInfo) bool {
	d, ok := fi.Sys().(*syscall.Win32FileAttributeData)
	return ok && d.FileAttributes&windows.FILE_ATTRIBUTE_HIDDEN != 0
}

var errName = errors.New("Windows doesn't allow that name")

// checkName refuses names Windows would take for something else.
func checkName(s string) error {
	if s == "" || strings.ContainsAny(s, `\/:*?"<>|`) || strings.HasSuffix(s, ".") || strings.HasSuffix(s, " ") || !filepath.IsLocal(s) {
		return errName
	}
	for _, r := range s {
		if r < 32 {
			return errName
		}
	}
	return nil
}

func isDrive(s string) bool {
	return len(s) == 2 && s[1] == ':' && (s[0]|0x20) >= 'a' && (s[0]|0x20) <= 'z'
}

func localPath(p string) (string, error) {
	if !strings.HasPrefix(p, "/") {
		return "", errors.New("the path must start with /")
	}
	drive, rest, _ := strings.Cut(strings.TrimPrefix(path.Clean(p), "/"), "/")
	if !isDrive(drive) {
		return "", errors.New("choose a drive first, such as C:")
	}
	out := strings.ToUpper(drive) + `\`
	if rest == "" {
		return out, nil
	}
	rest, err := syncName(rest)
	if err != nil {
		return "", err
	}
	return out + rest, nil
}

func wirePath(p string) string {
	if strings.HasPrefix(p, `\\`) {
		return "/"
	}
	return "/" + strings.TrimSuffix(filepath.ToSlash(p), "/")
}

// syncName is a relative path in the Windows way.
func syncName(rel string) (string, error) {
	for s := range strings.SplitSeq(rel, "/") {
		if err := checkName(s); err != nil {
			return "", err
		}
	}
	return filepath.FromSlash(rel), nil
}

func drives(kinds ...uint32) []string {
	var out []string
	mask, _ := windows.GetLogicalDrives()
	for i := range 26 {
		if mask&(1<<i) == 0 {
			continue
		}
		d := string(rune('A'+i)) + ":"
		root, _ := windows.UTF16PtrFromString(d + `\`)
		kind := windows.GetDriveType(root)
		for _, k := range kinds {
			if kind == k {
				out = append(out, d)
			}
		}
	}
	return out
}

func listRoot(req proto.FSReq) *proto.FSListing {
	if req.Op != proto.FSList || path.Clean(req.Path) != "/" {
		return nil
	}
	out := &proto.FSListing{Path: "/", Entries: []proto.FSEntry{}}
	for _, d := range drives(windows.DRIVE_FIXED, windows.DRIVE_REMOVABLE, windows.DRIVE_REMOTE, windows.DRIVE_CDROM) {
		out.Entries = append(out.Entries, proto.FSEntry{Name: d, Type: "dir", Mode: "drive"})
	}
	return out
}

// homeDir is where people's files are: those of whoever used the computer last,
// when the agent isn't a person itself.
func homeDir() string {
	if u := agentUser(); u != "SYSTEM" && !strings.HasPrefix(u, "labhub-agent") {
		if home, err := os.UserHomeDir(); err == nil {
			return home
		}
	}
	if sid := regString(`SOFTWARE\Microsoft\Windows\CurrentVersion\Authentication\LogonUI`, "LastLoggedOnUserSID"); sid != "" {
		if p := regString(ntKey+`\ProfileList\`+sid, "ProfileImagePath"); p != "" && canList(p) {
			return p
		}
	}
	if p := filepath.Join(os.Getenv("SystemDrive")+`\`, "Users"); canList(p) {
		return p
	}
	return os.Getenv("SystemDrive") + `\`
}

func canList(dir string) bool {
	f, err := os.Open(dir)
	if err != nil {
		return false
	}
	defer f.Close()
	_, err = f.ReadDir(1)
	return err == nil
}

func homePath() string { return wirePath(homeDir()) }

func mayBrowse(proto.FSReq) error { return nil }

func platformError(err error) (string, int, bool) {
	var e syscall.Errno
	if errors.Is(err, errName) {
		return err.Error(), http.StatusBadRequest, true
	}
	if !errors.As(err, &e) {
		return "", 0, false
	}
	switch e {
	case windows.ERROR_SHARING_VIOLATION, windows.ERROR_LOCK_VIOLATION, windows.ERROR_USER_MAPPED_FILE:
		return "another program has this open", http.StatusConflict, true
	case windows.ERROR_DIR_NOT_EMPTY:
		return "the folder isn't empty", http.StatusConflict, true
	case windows.ERROR_DISK_FULL, windows.ERROR_HANDLE_DISK_FULL:
		return proto.MsgDiskFull, http.StatusBadRequest, true
	case windows.ERROR_NOT_SAME_DEVICE:
		return "can't move between different disks", http.StatusBadRequest, true
	case windows.ERROR_DIRECTORY:
		return "not a folder", http.StatusBadRequest, true
	case windows.ERROR_NOT_READY:
		return "that drive is empty", http.StatusBadRequest, true
	case windows.ERROR_INVALID_NAME:
		return errName.Error(), http.StatusBadRequest, true
	}
	return "", 0, false
}

func (a *agent) platformFS(req proto.FSReq) (out any, err error, done bool) {
	switch req.Op {
	case proto.FSControl:
		return control(), nil, true
	case proto.FSTasks:
		out, err = listTasks()
	case proto.FSTaskEnd:
		out, err = endTask(req)
	case proto.FSServices:
		out, err = listServices()
	case proto.FSServiceDo:
		err = controlService(req)
	default:
		return nil, nil, false
	}
	return out, err, true
}

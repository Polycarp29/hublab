// Package proto defines the messages exchanged between hub and agent.
//
// One WebSocket per agent carries many shell sessions; every message is a
// JSON text frame. Data is []byte, which encoding/json sends as base64.
package proto

import "time"

const (
	TypeHello  = "hello"  // agent -> hub: first message, carries Info
	TypeStats  = "stats"  // agent -> hub: periodic Info refresh
	TypeOpen   = "open"   // hub -> agent: start a PTY for Session
	TypeData   = "data"   // both ways: terminal bytes for Session
	TypeResize = "resize" // hub -> agent: new Cols/Rows for Session
	TypeClose  = "close"  // both ways: Session ended
	TypeFS     = "fs"     // hub -> agent: file operation FS; Session is the request id
	TypeFSDone = "fsdone" // agent -> hub: result of the file operation for Session (JSON in Data, or Error + Code)
	TypeHubs   = "hubs"   // hub -> agent: the addresses to use from now on (saved by the agent)
)

// Keepalive: the hub pings every PingEvery; either side drops a link that has
// been silent for longer than DeadAfter, so power cuts and sleeping laptops
// are noticed within a minute and agents always reconnect.
const (
	PingEvery = 15 * time.Second
	DeadAfter = 45 * time.Second
)

type Msg struct {
	Type    string   `json:"t"`
	Session string   `json:"s,omitempty"`
	Data    []byte   `json:"d,omitempty"`
	Cols    uint16   `json:"c,omitempty"`
	Rows    uint16   `json:"r,omitempty"`
	Info    *Info    `json:"i,omitempty"`
	Error   string   `json:"e,omitempty"`
	Code    int      `json:"n,omitempty"` // HTTP-style status that goes with Error
	FS      *FSReq   `json:"f,omitempty"`
	Hubs    []string `json:"h,omitempty"` // ws(s) URLs of /agent/v1/connect, in preference order
}

type Info struct {
	Hostname string   `json:"hostname"`
	OS       string   `json:"os"`
	Arch     string   `json:"arch"`
	Version  string   `json:"version"`
	CPU      float64  `json:"cpu"`       // percent, 0-100
	MemUsed  uint64   `json:"mem_used"`  // bytes
	MemTotal uint64   `json:"mem_total"` // bytes
	Uptime   uint64   `json:"uptime"`    // seconds
	NICs     []NIC    `json:"nics,omitempty"`
	Detail   *Detail  `json:"detail,omitempty"`
	Features []string `json:"features,omitempty"` // what this agent version can do
}

const (
	FeatureFiles    = "files"
	FeatureSync     = "sync"
	FeatureServices = "services"
	FeatureRanges   = "ranges"  // can send part of a file
	FeatureControl  = "control" // can end programs and control services
	FeatureDesktop  = "desktop"
)

// CodeNotInstalled goes with the error when a server lacks the desktop programs.
const CodeNotInstalled = 412

// HeaderTotal carries the size of the whole file with an FSGet transfer.
const HeaderTotal = "X-Labhub-Total"

// MsgDiskFull is an FS error the hub reacts to: it ends a sync run.
const MsgDiskFull = "the disk is full"

// File operations. get and put move contents over /agent/v1/transfer/{Transfer}.
const (
	FSList   = "list"
	FSMkdir  = "mkdir"
	FSRename = "rename"
	FSDelete = "delete" // a file or an empty folder
	FSGet    = "get"
	FSPut    = "put"

	// Sync. Path is the folder and To the file inside it.
	FSTree    = "tree" // streams TreeEntry JSON lines, ending with End
	FSHash    = "hash" // SHA-256, as a JSON string
	FSSyncGet = "syncget"
	FSSyncPut = "syncput"

	FSServices  = "services"  // []Service
	FSControl   = "control"   // Control
	FSTasks     = "tasks"     // TaskList
	FSTaskEnd   = "taskend"   // PID, Start; Overwrite = force. TaskEnd
	FSServiceDo = "servicedo" // Unit, Action, UserUnit

	// Remote desktop. open carries VNC over a WebSocket on /agent/v1/transfer/{Transfer}.
	FSDesktopStart = "desktop-start"
	FSDesktopOpen  = "desktop-open"
	FSDesktopKeep  = "desktop-keep"
	FSDesktopStop  = "desktop-stop"
)

// Detail is what the overview shows about one server, refreshed with Info.
type Detail struct {
	CPUModel  string        `json:"cpu_model,omitempty"`
	Cores     []float64     `json:"cores"` // percent busy, one per core
	Load      [3]float64    `json:"load"`  // 1, 5 and 15 minutes
	Temp      float64       `json:"temp"`  // CPU, °C; 0 = no sensor
	MemCache  uint64        `json:"mem_cache"`
	SwapUsed  uint64        `json:"swap_used"`
	SwapTotal uint64        `json:"swap_total"`
	Disks     []Disk        `json:"disks"`
	NetRx     float64       `json:"net_rx"` // bytes per second, as are the next three
	NetTx     float64       `json:"net_tx"`
	DiskRead  float64       `json:"disk_read"`
	DiskWrite float64       `json:"disk_write"`
	Procs     int           `json:"procs"`
	TopCPU    []Proc        `json:"top_cpu"`
	TopMem    []Proc        `json:"top_mem"`
	Services  *ServiceCount `json:"services,omitempty"` // nil = no systemd
}

type Disk struct {
	Path  string `json:"path"`
	Used  uint64 `json:"used"`
	Total uint64 `json:"total"`
}

// Proc is every running copy of one program.
type Proc struct {
	Name  string  `json:"name"`
	Count int     `json:"count"`
	CPU   float64 `json:"cpu"` // percent of the whole machine
	Mem   uint64  `json:"mem"` // bytes; shared memory counts in each copy
}

type ServiceCount struct {
	Running     int      `json:"running"`
	FailedCount int      `json:"failed_count"`
	Failed      []string `json:"failed"` // the first few names
}

// Control is what an agent may end or restart.
type Control struct {
	User  string `json:"user"`  // who it runs as
	All   bool   `json:"all"`   // everyone's programs and system services, not just User's
	Agent string `json:"agent"` // where its program is
}

type TaskList struct {
	Control Control `json:"control"`
	Tasks   []Task  `json:"tasks"`
}

type Task struct {
	PID       int     `json:"pid"`
	Start     uint64  `json:"start"` // when it started; with PID, identifies it for good
	Name      string  `json:"name"`
	User      string  `json:"user"`
	Mine      bool    `json:"mine"` // the agent's own user's
	Protected bool    `json:"protected,omitempty"`
	CPU       float64 `json:"cpu"` // percent of the whole machine
	Mem       uint64  `json:"mem"`
}

// TaskEnd answers FSTaskEnd. Gone = it has ended; otherwise it was asked to but is still there.
type TaskEnd struct {
	Gone bool `json:"gone"`
}

type Service struct {
	Name   string `json:"name"`
	Desc   string `json:"desc"`
	Active string `json:"active"` // active, inactive, failed...
	Sub    string `json:"sub"`    // running, exited, dead...
	User   bool   `json:"user"`   // of the agent's user, not the whole computer
}

type FSReq struct {
	Op        string `json:"op"`
	Path      string `json:"path"` // absolute; list with "" = the agent user's home
	To        string `json:"to,omitempty"`
	Overwrite bool   `json:"overwrite,omitempty"`
	Transfer  string `json:"transfer,omitempty"`
	PID       int    `json:"pid,omitempty"`
	Start     uint64 `json:"start,omitempty"`
	Unit      string `json:"unit,omitempty"`
	Action    string `json:"action,omitempty"` // start, stop, restart
	UserUnit  bool   `json:"user_unit,omitempty"`
	Offset    int64  `json:"offset,omitempty"` // get: where to start
	Length    int64  `json:"length,omitempty"` // get: how much to send at most; 0 = the rest
	MTime     int64  `json:"mtime,omitempty"`  // syncput: unix seconds
	Keep      bool   `json:"keep,omitempty"`   // desktop: don't stop it when nobody is connected
	Mode      uint32 `json:"mode,omitempty"`   // syncput: permission bits
}

// TreeEntry is one regular file under a synced folder.
type TreeEntry struct {
	Path    string `json:"p,omitempty"` // relative to the folder
	Size    int64  `json:"s,omitempty"`
	MTime   int64  `json:"m,omitempty"`
	Mode    uint32 `json:"o,omitempty"`
	End     bool   `json:"end,omitempty"`     // last line
	Skipped int64  `json:"skipped,omitempty"` // with End: what couldn't be read
}

// FSListing answers FSList.
type FSListing struct {
	Path      string    `json:"path"`
	Entries   []FSEntry `json:"entries"`
	Truncated bool      `json:"truncated"` // the folder has more than we list
}

type FSEntry struct {
	Name  string `json:"name"`
	Type  string `json:"type"` // dir, file or other; symlinks report their target
	Link  bool   `json:"link,omitempty"`
	Size  int64  `json:"size"`
	MTime int64  `json:"mtime"` // unix seconds
	Mode  string `json:"mode"`
}

// NIC is a physical network card; the hub wakes the server through its MAC.
type NIC struct {
	Name     string `json:"name"`
	MAC      string `json:"mac"`
	Wireless bool   `json:"wireless,omitempty"`
}

const Version = "0.1.0"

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
	TypeClose  = "close"  // both ways: Session ended; for a Term, from the hub: nobody is watching any more
	TypeKill   = "kill"   // hub -> agent: end the Term that Session is watching
	TypeUpdate = "update" // hub -> agent: the agent to use has SHA-256 Build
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
	Term    string   `json:"x,omitempty"` // open: a terminal that outlives its Session
	Owner   string   `json:"o,omitempty"` // open: whose it is
	CA      string   `json:"a,omitempty"` // hubs: who signed the hub's certificate, PEM
	Build   string   `json:"b,omitempty"`
	Force   bool     `json:"g,omitempty"`
	Hubs    []string `json:"h,omitempty"` // ws(s) URLs of /agent/v1/connect, in preference order
}

type Info struct {
	Hostname string   `json:"hostname"`
	OS       string   `json:"os"`
	Arch     string   `json:"arch"`
	Platform string   `json:"platform,omitempty"` // "windows"; "" = Linux
	Version  string   `json:"version"`
	User     string   `json:"user,omitempty"`  // who the agent runs as
	Build    string   `json:"build,omitempty"` // SHA-256 of the agent program
	CPU      float64  `json:"cpu"`             // percent, 0-100
	MemUsed  uint64   `json:"mem_used"`        // bytes
	MemTotal uint64   `json:"mem_total"`       // bytes
	Uptime   uint64   `json:"uptime"`          // seconds
	NICs     []NIC    `json:"nics,omitempty"`
	Detail   *Detail  `json:"detail,omitempty"`
	Features []string `json:"features,omitempty"` // what this agent version can do
}

const (
	FeatureFiles      = "files"
	FeatureSync       = "sync"
	FeatureServices   = "services"
	FeatureRanges     = "ranges"  // can send part of a file
	FeatureControl    = "control" // can end programs and control services
	FeatureContainers = "containers"
	FeatureTLS        = "tls" // takes wss:// hubs with a CA
	FeatureStorage    = "storage"
	FeatureRuns       = "runs" // scripts
	FeatureApps       = "apps"
	FeatureTerms      = "terms"  // terminals that outlive a connection
	FeatureUpdate     = "update" // replaces itself
	FeatureDesktop    = "desktop"
)

// CodeTaken goes with TypeClose when someone opened the same Term elsewhere.
const CodeTaken = 409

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

	FSServices       = "services"       // []Service
	FSContainers     = "containers"     // []Container
	FSContainerDo    = "containerdo"    // Unit, Action
	FSContainerLogs  = "containerlogs"  // Unit; a string
	FSStorage        = "storage"        // Storage; Overwrite = look again
	FSClear          = "clear"          // Unit: a Leftover ID
	FSUsage          = "usage"          // Path; Overwrite = look again. Usage
	FSRunStart       = "runstart"       // Unit: an id, Script
	FSRunLook        = "runlook"        // Unit, Offset: how much was seen. RunState
	FSRunStop        = "runstop"        // Unit
	FSGitInfo        = "gitinfo"        // Path, Unit: branch. GitInfo
	FSGitArchive     = "gitarchive"     // Path, Unit: commit. Streams a tar.gz
	FSAppPut         = "appput"         // Unit: APP/RUN. Takes a tar.gz
	FSContainerStats = "containerstats" // []ContainerUse
	FSTerms          = "terms"          // []Term
	FSControl        = "control"        // Control
	FSTasks          = "tasks"          // TaskList
	FSTaskEnd        = "taskend"        // PID, Start; Overwrite = force. TaskEnd
	FSServiceDo      = "servicedo"      // Unit, Action, UserUnit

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
	Health    *Health       `json:"health,omitempty"`
	Services  *ServiceCount `json:"services,omitempty"` // nil = no systemd
}

type Disk struct {
	Path   string  `json:"path"`
	Used   uint64  `json:"used"`
	Total  uint64  `json:"total"`
	Inodes float64 `json:"inodes,omitempty"` // percent of the files it has room for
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

// GitInfo is what a git project would deploy.
type GitInfo struct {
	Commit  string `json:"commit"`
	Subject string `json:"subject"`
	Branch  string `json:"branch"`
	Changed int    `json:"changed"` // files that aren't committed
}

// RunState is how a script is getting on.
type RunState struct {
	Ended  bool   `json:"ended"`
	Exit   int    `json:"exit"`
	Note   string `json:"note,omitempty"`
	Output string `json:"output"` // since Offset
	Next   int64  `json:"next"`   // the Offset to ask for next
}

// Storage is what can be cleared on a server to make room.
type Storage struct {
	Ready    bool       `json:"ready"` // Items are known
	Busy     bool       `json:"busy"`  // looking (again)
	Items    []Leftover `json:"items"`
	Disks    []Disk     `json:"disks"`
	Clearing string     `json:"clearing"` // the ID of what is being cleared now
	Note     string     `json:"note"`     // how the last one went
	Failed   bool       `json:"failed"`
	Home     string     `json:"home"`
	Control  Control    `json:"control"`
}

type Leftover struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	What     string `json:"what"`
	Size     int64  `json:"size"`
	Locked   bool   `json:"locked,omitempty"`   // needs allow-control
	Personal bool   `json:"personal,omitempty"` // someone's files: never as part of "everything"
}

// Usage is what takes up space in a folder.
type Usage struct {
	Path    string       `json:"path"`
	Ready   bool         `json:"ready"`
	Seen    int64        `json:"seen"` // files so far, until it is ready
	Total   int64        `json:"total"`
	Partial bool         `json:"partial"` // it took too long
	Entries []UsageEntry `json:"entries"` // largest first
	Big     []UsageEntry `json:"big"`     // largest files anywhere below, with full paths
}

type UsageEntry struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	Dir  bool   `json:"dir,omitempty"`
}

// Health is what changes more slowly than the rest of Detail. -1 = not known.
type Health struct {
	Power        *Power       `json:"power,omitempty"` // only with a battery
	Updates      int          `json:"updates"`
	Security     int          `json:"security"` // of those
	Reboot       bool         `json:"reboot"`   // needed to finish updates
	Users        []Login      `json:"users"`
	FailedLogins int          `json:"failed_logins"` // in the last day
	Ports        []Port       `json:"ports"`
	GPUs         []GPU        `json:"gpus"`
	Smart        []DiskHealth `json:"smart"`
	ReadOnly     []string     `json:"read_only"` // disks Linux has stopped writing to
	Gateway      float64      `json:"gateway"`   // ms to the router
	Wifi         float64      `json:"wifi"`      // dBm, 0 = none
	PressureMem  float64      `json:"pressure_mem"`
	PressureIO   float64      `json:"pressure_io"`
	Windows      *Windows     `json:"windows,omitempty"`
}

// Windows is what only Windows computers report. -1 = not known.
type Windows struct {
	Antivirus   string  `json:"antivirus"`    // its name, "" = not known
	AntivirusOn int     `json:"antivirus_on"` // 0 or 1
	ListAge     int     `json:"list_age"`     // of its list of viruses, in days
	Firewall    int     `json:"firewall"`     // 1 = on everywhere
	Events      []Event `json:"events"`       // what went wrong in the last week, newest first
}

// Event is an entry of the Windows event log.
type Event struct {
	Time     int64  `json:"time"` // unix seconds
	Log      string `json:"log"`
	Source   string `json:"source"`
	Text     string `json:"text"`
	Critical bool   `json:"critical,omitempty"`
}

type Power struct {
	Mains   bool `json:"mains"`
	Battery int  `json:"battery"` // percent
	Minutes int  `json:"minutes"` // left, while on battery
}

type Login struct {
	User string `json:"user"`
	From string `json:"from,omitempty"`
}

type Port struct {
	Port    int    `json:"port"`
	Open    bool   `json:"open"` // to other computers, not just this one
	Program string `json:"program,omitempty"`
}

type GPU struct {
	Name     string  `json:"name"`
	Load     float64 `json:"load"`
	MemUsed  uint64  `json:"mem_used"`
	MemTotal uint64  `json:"mem_total"`
	Temp     float64 `json:"temp"`
}

type DiskHealth struct {
	Device string  `json:"device"`
	Model  string  `json:"model"`
	OK     bool    `json:"ok"`
	Temp   float64 `json:"temp"`
	Worn   int     `json:"worn"` // percent of its life, for NVMe
	Hours  int     `json:"hours"`
}

// ContainerUse is what a container uses. CPU is in percent of one core, as Docker counts.
type ContainerUse struct {
	Name string  `json:"name"`
	CPU  float64 `json:"cpu"`
	Mem  uint64  `json:"mem"`
}

// Container is a Docker or Podman container.
type Container struct {
	Name   string `json:"name"`
	Image  string `json:"image"`
	State  string `json:"state"`  // running, exited, paused...
	Status string `json:"status"` // in words, e.g. "Up 2 hours"
	Ports  string `json:"ports"`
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

// Term is a terminal running on a server.
type Term struct {
	ID      string `json:"id"`
	Owner   string `json:"owner"`
	Started int64  `json:"started"` // unix seconds
	Watched bool   `json:"watched"` // someone has it open
	Program string `json:"program"` // what is running in it
}

// TaskEnd answers FSTaskEnd. Gone = it has ended; otherwise it was asked to but is still there.
type TaskEnd struct {
	Gone bool `json:"gone"`
}

type Service struct {
	Name   string `json:"name"`
	Desc   string `json:"desc"`
	Active string `json:"active"`          // active, inactive, failed...
	Sub    string `json:"sub"`             // running, exited, dead...
	Start  string `json:"start,omitempty"` // Windows: auto, manual or disabled
	User   bool   `json:"user"`            // of the agent's user, not the whole computer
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
	Script    string `json:"script,omitempty"`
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
	Name   string `json:"name"`
	Type   string `json:"type"` // dir, file or other; symlinks report their target
	Link   bool   `json:"link,omitempty"`
	Size   int64  `json:"size"`
	MTime  int64  `json:"mtime"` // unix seconds
	Mode   string `json:"mode"`
	Hidden bool   `json:"hidden,omitempty"` // on Windows; elsewhere the name says so
}

// NIC is a physical network card; the hub wakes the server through its MAC.
type NIC struct {
	Name     string `json:"name"`
	MAC      string `json:"mac"`
	Wireless bool   `json:"wireless,omitempty"`
}

const Version = "0.1.0"

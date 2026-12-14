// Types for the labhub REST API v1 (see docs/ARCHITECTURE.md §3.3).

export type Role = 'owner' | 'operator' | 'viewer'

export interface User {
  id: number
  username: string
  role: Role
  totp_enabled: boolean
}

export interface ServerInfo {
  hostname: string
  os: string
  arch: string
  platform?: string // 'windows'; missing = Linux
  version: string
  user?: string // who the agent runs as
  build?: string
  cpu: number // percent 0-100
  mem_used: number // bytes
  mem_total: number // bytes
  uptime: number // seconds
  detail?: Detail // only while online, from agents new enough
  features?: string[] // what the agent supports, e.g. "files"
}

export interface Detail {
  cpu_model?: string
  cores: number[] // percent
  load: [number, number, number]
  temp: number // °C, 0 = no sensor
  mem_cache: number
  swap_used: number
  swap_total: number
  disks: { path: string; used: number; total: number; inodes?: number }[]
  net_rx: number // bytes per second, as are the next three
  net_tx: number
  disk_read: number
  disk_write: number
  procs: number
  top_cpu: Proc[]
  top_mem: Proc[]
  services?: { running: number; failed_count: number; failed: string[] }
  health?: Health
}

/** What changes slowly. -1 = not known. */
export interface Health {
  power?: { mains: boolean; battery: number; minutes: number }
  updates: number
  security: number
  reboot: boolean
  users: { user: string; from?: string }[]
  failed_logins: number // in the last day
  ports: { port: number; open: boolean; program?: string }[]
  gpus: { name: string; load: number; mem_used: number; mem_total: number; temp: number }[]
  smart: { device: string; model: string; ok: boolean; temp: number; worn: number; hours: number }[]
  read_only: string[]
  gateway: number // ms
  wifi: number // dBm, 0 = none
  pressure_mem: number // percent of the last minute
  pressure_io: number
  windows?: {
    antivirus: string
    antivirus_on: number // 0, 1
    list_age: number // days
    firewall: number // 0, 1
    events: { time: number; log: string; source: string; text: string; critical?: boolean }[]
  }
}

export interface ContainerUse { name: string; cpu: number; mem: number }

export interface Proc {
  name: string
  count: number // copies running
  cpu: number // percent of the whole machine
  mem: number // bytes
}

export interface Container {
  name: string
  image: string
  state: string
  status: string
  ports: string
}

export interface Run {
  id: number
  server: string
  by: string // '' = its schedule
  status: 'running' | 'ok' | 'failed' | 'stopped' | 'interrupted'
  summary: string
  commit_from: string
  commit_to: string
  started_at: string
  finished_at: string
  output?: string
}

export interface ScriptSpec { text: string }
export interface DeploySpec { folder: string; branch: string; command: string; health: string; undo: boolean; auto: boolean; source: '' | 'folder' | 'repo'; from_server: string; repo: string; project: string; keep: string[] | null }
export interface GitInfo { commit: string; subject: string; branch: string; changed: number }

export interface Job<S = unknown> {
  id: number
  kind: 'script' | 'deploy'
  name: string
  servers: string[]
  spec: S
  schedule: string // see ScheduleField
  created_by: string
  env_names: string[]
  last: Run[] // the newest on each server
}
export type NewJob = Pick<Job, 'kind' | 'name' | 'servers' | 'spec' | 'schedule'>

export interface Check {
  id: number
  name: string
  target: string
  keyword: string
  insecure: boolean
  every: number // seconds
  paused: boolean
  state: 'up' | 'down' | 'unsure' | 'unknown'
  msg: string
  ms: number
  at: string
  since: string
  cert_ends: string
  day: number // percent up, -1 = not known
  month: number
  bars: { t: number; up: number; ms: number }[]
}
export type NewCheck = Pick<Check, 'name' | 'target' | 'keyword' | 'insecure' | 'every' | 'paused'>

export interface Leftover {
  id: string
  label: string
  what: string
  size: number
  locked?: boolean // needs full control of the server
  personal?: boolean // someone's own files
}

export interface Storage {
  ready: boolean
  busy: boolean
  items: Leftover[] | null
  disks: { path: string; used: number; total: number }[]
  clearing: string
  note: string
  failed: boolean
  home: string
  control: Control
}

export interface Usage {
  path: string
  ready: boolean
  seen: number // files so far
  total: number
  partial: boolean
  entries: { name: string; size: number; dir?: boolean }[]
  big: { name: string; size: number }[]
}

export interface Phone {
  id: number
  name: string
  added_at: string
  last_at: string // '' = not yet
  ip: string
  sharing: boolean // its files can be opened
  report: { app: string; files_allowed: boolean | null; share_error: string; unrestricted: boolean | null; model: string; android: string; patch: string; battery: number | null; charging: boolean; storage_total: number; storage_free: number; mem_total: number; mem_free: number; network: string; wifi: string; vpn: boolean; private_dns: boolean | null; dns: string[] | null; locked: boolean | null; encrypted: boolean | null; apps: number; outside: number }
  findings: { key: string; level: 'bad' | 'warn' | 'info'; title: string; text: string }[]
}
export interface Phones { phones: Phone[]; router: { ip: string; mac: string; since: number; was?: string; changed?: number } | null }

export interface LabDevice { serial: string; state: string; model: string; kind: 'usb' | 'wifi' | 'emulator' }
export interface LabHome { adb: boolean; devices: LabDevice[]; emulators: { name: string; ours: boolean }[] }
export interface LabConn { to: string; port: number; open: boolean; bad: boolean; note?: string; first: number; last: number }
export interface LabApp { id: string; uid: number; added: boolean; shop: boolean; cpu: number; mem: number; rx: number; tx: number; rx_rate: number; tx_rate: number; procs: number; conns: LabConn[] }
export interface LabProc { pid: number; name: string; user: string; app?: string; cpu: number; mem: number }
export interface LabThreat { key: string; level: 'bad' | 'warn' | 'info'; title: string; text: string; app?: string; file?: string }
export interface LabLive {
  model: string; android: string; patch: string; cpu: number; mem_total: number; mem_free: number; disk_size: number; disk_free: number; battery: number; rx_rate: number; tx_rate: number; front: string
  apps: LabApp[]; procs: LabProc[]; threats: LabThreat[]
  scan: { running: boolean; doing: string; files: number; apps: number; at: number; error: string }
  lists: { at: number; nets: number; apps: number; files: number; hosts: number }
}
export interface LabMedia { path: string; kind: 'image' | 'video' | 'audio'; size: number; mtime: number; secs?: number; album?: string; title?: string; artist?: string }
export interface LabGallery { items: LabMedia[]; at: number; live: boolean }
export interface LabFile { name: string; dir: boolean; size: number; mtime: number }

export interface Alert {
  id: number
  server: string
  kind: string
  text: string
  started_at: string // RFC 3339
  ended_at: string // '' = still so
}

/** A terminal of yours that is still running. */
export interface Term {
  id: string
  started: number // unix seconds
  watched: boolean // open somewhere now
  program: string
}

export interface Control {
  user: string // who the agent runs as
  all: boolean // it may control everything, not just what that user runs
  agent: string
}

export interface Task {
  pid: number
  start: number
  name: string
  user: string
  mine: boolean
  protected?: boolean
  cpu: number // percent of the whole machine
  mem: number
}

export interface TaskList {
  control: Control
  tasks: Task[]
}

export interface Service {
  start?: string // Windows: auto, manual or disabled
  name: string
  desc: string
  active: string
  sub: string
  user: boolean
}

export interface Server {
  name: string
  online: boolean
  tags: string[]
  last_seen: string // RFC 3339
  sessions: number
  caps: Capability[]
  mac: string // set by an owner; '' = automatic
  wake_macs: string[] // what "power on" would wake; empty = not possible yet
  agent_update: '' | 'waiting' | 'manual' // how its agent differs from the hub's, if it does
  desktop_keep: boolean // leave the remote desktop running when nobody is connected
  info: ServerInfo
}

export type Capability = 'shell' | 'files' | 'sync' | 'desktop'

export interface JoinToken {
  name: string
  token: string // shown once
  expires_at: string // RFC 3339
  hub_url: string // address install commands should use; '' = this page's address
}

export interface FileEntry {
  hidden?: boolean // Windows says so
  name: string
  type: 'dir' | 'file' | 'other'
  link?: boolean
  size: number
  mtime: number // unix seconds
  mode: string
}

export interface Listing {
  path: string
  entries: FileEntry[]
  truncated: boolean
}

export interface SyncJob {
  id: number
  name: string
  src_server: string
  src_path: string
  dst_server: string
  dst_path: string
  every_minutes: number // 0 = only when asked
  file: string // '' = the whole folder
  once: boolean // a one-off copy: deleted once it has worked
  status: '' | 'running' | 'ok' | 'partial' | 'failed' | 'stopped' | 'interrupted'
  message: string
  finished_at: string // RFC 3339, '' = never ran
  run: null | {
    phase: 'waiting' | 'comparing' | 'copying'
    files: number
    total_files: number
    bytes: number
    total_bytes: number
    current: string
  }
}

export type NewSyncJob = Pick<SyncJob, 'name' | 'src_server' | 'src_path' | 'dst_server' | 'dst_path' | 'every_minutes'> & Partial<Pick<SyncJob, 'file' | 'once'>>

export interface Metrics {
  t: number[] // unix seconds
  cpu: number[]
  mem: number[]
  rx: number[] // network, bytes per second
  tx: number[]
  disk?: number[]
}

export interface AuditEvent {
  id: number
  at: string // RFC 3339
  user: string
  server: string
  event: string
  details: string
  ip: string
}

export type LoginResult =
  | { user: User; totp_required?: false }
  | { totp_required: true; challenge: string }

export interface TotpSetup {
  secret: string
  otpauth_url: string
}

export interface CreatedUser {
  user: User
  temporary_password: string
}

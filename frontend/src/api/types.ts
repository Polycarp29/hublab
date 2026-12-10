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
  version: string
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
  disks: { path: string; used: number; total: number }[]
  net_rx: number // bytes per second, as are the next three
  net_tx: number
  disk_read: number
  disk_write: number
  procs: number
  top_cpu: Proc[]
  top_mem: Proc[]
  services?: { running: number; failed_count: number; failed: string[] }
}

export interface Proc {
  name: string
  count: number // copies running
  cpu: number // percent of the whole machine
  mem: number // bytes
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

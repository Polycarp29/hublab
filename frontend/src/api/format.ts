import type { Server, SyncJob } from './types'

export function fmtBytes(n: number): string {
  if (!n) return '0 B'
  const gb = n / 1073741824
  if (gb >= 1) return `${gb >= 100 ? gb.toFixed(0) : gb.toFixed(1)} GB`
  return `${(n / 1048576).toFixed(0)} MB`
}

/** File sizes: exact for small files, unlike fmtBytes. */
export function fmtSize(n: number): string {
  if (n < 1024) return `${n} B`
  const units = ['KB', 'MB', 'GB', 'TB']
  let v = n / 1024
  let i = 0
  while (v >= 1024 && i < units.length - 1) { v /= 1024; i++ }
  return `${v >= 100 ? v.toFixed(0) : v.toFixed(1)} ${units[i]}`
}

export function fmtUptime(s: number): string {
  const d = Math.floor(s / 86400)
  const h = Math.floor((s % 86400) / 3600)
  const m = Math.floor((s % 3600) / 60)
  if (d) return `${d}d ${h}h`
  if (h) return `${h}h ${m}m`
  return `${m}m`
}

export function fmtAgo(iso: string): string {
  const t = Date.parse(iso)
  if (Number.isNaN(t)) return '—'
  const s = Math.max(0, Math.round((Date.now() - t) / 1000))
  if (s < 60) return 'just now'
  if (s < 3600) return `${Math.floor(s / 60)} min ago`
  if (s < 86400) return `${Math.floor(s / 3600)}h ago`
  return `${Math.floor(s / 86400)}d ago`
}

export function fmtTime(iso: string): string {
  const d = new Date(iso)
  if (Number.isNaN(d.getTime())) return '—'
  return d.toLocaleString(undefined, { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', second: '2-digit' })
}

export function memPct(used: number, total: number): number | null {
  return total > 0 ? (used / total) * 100 : null
}

export const fmtRate = (bytesPerSecond: number) => `${fmtSize(Math.round(bytesPerSecond))}/s`

/** What needs someone's attention on a server, most urgent first. */
export function problems(s: Server): string[] {
  if (!s.online) return []
  const out: string[] = []
  const full = s.info.detail?.disks.find((k) => (memPct(k.used, k.total) ?? 0) >= 90)
  if (full) out.push(full.path === '/' ? 'Disk nearly full' : `Disk ${full.path} nearly full`)
  if (s.info.cpu >= 85) out.push('High CPU')
  if ((memPct(s.info.mem_used, s.info.mem_total) ?? 0) >= 95) out.push('Memory nearly full')
  if ((s.info.detail?.temp ?? 0) >= 85) out.push('Running hot')
  const failed = s.info.detail?.services?.failed_count ?? 0
  if (failed) out.push(`${failed} failed ${failed === 1 ? 'service' : 'services'}`)
  return out
}

export function serverStatus(s: Server): { state: 'online' | 'warn' | 'offline'; label: string } {
  if (!s.online) return { state: 'offline', label: `Offline · ${fmtAgo(s.last_seen)}` }
  const p = problems(s)
  if (!p.length) return { state: 'online', label: 'Online' }
  return { state: 'warn', label: p.length > 1 ? `${p[0]} +${p.length - 1}` : p[0]! }
}

export const schedules = [
  { v: 0, label: 'Only when I press Run' },
  { v: 15, label: 'Every 15 minutes' },
  { v: 60, label: 'Every hour' },
  { v: 360, label: 'Every 6 hours' },
  { v: 1440, label: 'Every day' },
  { v: 10080, label: 'Every week' },
]

export function syncProgress(r: NonNullable<SyncJob['run']>): string {
  if (r.phase === 'waiting') return 'Waiting for another job to finish…'
  if (r.phase === 'comparing') return 'Comparing the two folders…'
  return `Copying file ${Math.min(r.files + 1, r.total_files)} of ${r.total_files} · ${fmtSize(r.bytes)} of ${fmtSize(r.total_bytes)}`
}

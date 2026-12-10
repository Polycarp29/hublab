import type { AuditEvent, Capability, Control, CreatedUser, JoinToken, Listing, LoginResult, Metrics, NewSyncJob, Role, Server, Service, SyncJob, Task, TaskList, TotpSetup, User } from './types'

export class ApiError extends Error {
  constructor(public status: number, message: string) {
    super(message)
    this.name = 'ApiError'
  }
}

// Set by the router so a 401 anywhere sends the user back to sign-in.
let onUnauthorized: (() => void) | null = null
export function setUnauthorizedHandler(fn: () => void) {
  onUnauthorized = fn
}

async function request<T>(method: string, path: string, body?: unknown, opts: { quiet401?: boolean } = {}): Promise<T> {
  const res = await fetch(path, {
    method,
    credentials: 'same-origin',
    headers: body !== undefined ? { 'Content-Type': 'application/json', Accept: 'application/json' } : { Accept: 'application/json' },
    body: body !== undefined ? JSON.stringify(body) : undefined,
  })
  if (res.status === 204) return undefined as T
  let data: unknown = null
  const text = await res.text()
  if (text) {
    try { data = JSON.parse(text) } catch { data = null }
  }
  if (!res.ok) {
    const msg = (data && typeof data === 'object' && 'error' in data && typeof data.error === 'string') ? data.error : res.statusText || 'Request failed'
    if (res.status === 401 && !opts.quiet401) onUnauthorized?.()
    throw new ApiError(res.status, msg)
  }
  return data as T
}

const enc = encodeURIComponent

export const api = {
  login: (username: string, password: string) => request<LoginResult>('POST', '/api/v1/auth/login', { username, password }, { quiet401: true }),
  verifyTotp: (challenge: string, code: string) => request<{ user: User }>('POST', '/api/v1/auth/totp', { challenge, code }, { quiet401: true }),
  logout: () => request<void>('POST', '/api/v1/auth/logout', {}),
  me: () => request<User>('GET', '/api/v1/me', undefined, { quiet401: true }),
  totpSetup: () => request<TotpSetup>('POST', '/api/v1/me/totp/setup', {}),
  totpEnable: (code: string) => request<void>('POST', '/api/v1/me/totp/enable', { code }),

  servers: () => request<Server[]>('GET', '/api/v1/servers'),
  server: (name: string) => request<Server>('GET', `/api/v1/servers/${enc(name)}`),
  metrics: (name: string) => request<Metrics>('GET', `/api/v1/servers/${enc(name)}/metrics`),
  services: (name: string) => request<Service[]>('GET', `/api/v1/servers/${enc(name)}/services`),
  control: (name: string) => request<Control>('GET', `/api/v1/servers/${enc(name)}/control`),
  controlService: (name: string, s: Service, action: 'start' | 'stop' | 'restart') => request<void>('POST', `/api/v1/servers/${enc(name)}/services`, { unit: s.name, user: s.user, action }),
  tasks: (name: string) => request<TaskList>('GET', `/api/v1/servers/${enc(name)}/tasks`),
  endTask: (name: string, t: Task, force: boolean) => request<{ gone: boolean }>('POST', `/api/v1/servers/${enc(name)}/tasks/end`, { pid: t.pid, start: t.start, name: t.name, force }),
  wakeServer: (name: string) => request<{ macs: string[] }>('POST', `/api/v1/servers/${enc(name)}/wake`, {}),
  setServerMac: (name: string, mac: string) => request<void>('PUT', `/api/v1/servers/${enc(name)}/mac`, { mac }),
  deleteServer: (name: string) => request<void>('DELETE', `/api/v1/servers/${enc(name)}`),
  createJoinToken: (name: string, tags: string[], caps: Capability[]) =>
    request<JoinToken>('POST', '/api/v1/enroll-tokens', { name, tags, caps }),

  files: (name: string, path: string) => request<Listing>('GET', `/api/v1/servers/${enc(name)}/files?path=${enc(path)}`),
  makeFolder: (name: string, path: string) => request<void>('POST', `/api/v1/servers/${enc(name)}/files/mkdir`, { path }),
  renameFile: (name: string, path: string, to: string) => request<void>('POST', `/api/v1/servers/${enc(name)}/files/rename`, { path, to }),
  deleteFile: (name: string, path: string) => request<void>('DELETE', `/api/v1/servers/${enc(name)}/files?path=${enc(path)}`),

  syncJobs: () => request<SyncJob[]>('GET', '/api/v1/sync'),
  createSync: (job: NewSyncJob) => request<SyncJob>('POST', '/api/v1/sync', job),
  scheduleSync: (id: number, every_minutes: number) => request<void>('PUT', `/api/v1/sync/${id}`, { every_minutes }),
  deleteSync: (id: number) => request<void>('DELETE', `/api/v1/sync/${id}`),
  runSync: (id: number) => request<void>('POST', `/api/v1/sync/${id}/run`, {}),
  stopSync: (id: number) => request<void>('POST', `/api/v1/sync/${id}/stop`, {}),

  startDesktop: (name: string) => request<void>('POST', `/api/v1/servers/${enc(name)}/desktop`, {}),
  keepDesktop: (name: string, keep: boolean) => request<void>('PUT', `/api/v1/servers/${enc(name)}/desktop`, { keep }),
  stopDesktop: (name: string) => request<void>('DELETE', `/api/v1/servers/${enc(name)}/desktop`),

  audit: (q: { limit?: number; before?: number; user?: string; server?: string; event?: string } = {}) => {
    const p = new URLSearchParams()
    for (const [k, v] of Object.entries(q)) if (v !== undefined && v !== '') p.set(k, String(v))
    const qs = p.toString()
    return request<AuditEvent[]>('GET', `/api/v1/audit${qs ? '?' + qs : ''}`)
  },

  users: () => request<User[]>('GET', '/api/v1/users'),
  createUser: (username: string, role: Role) => request<CreatedUser>('POST', '/api/v1/users', { username, role }),
}

/** Address of a file's contents on a server (download with GET). */
export function fileUrl(name: string, path: string): string {
  return `/api/v1/servers/${enc(name)}/files/content?path=${enc(path)}`
}

/** The same, to look at in the browser rather than save. */
export const viewUrl = (name: string, path: string) => fileUrl(name, path) + '&view=1'

/** Upload one file. XHR rather than fetch, because it reports progress. */
export function uploadFile(name: string, path: string, file: File, overwrite: boolean, onProgress: (sent: number) => void) {
  const xhr = new XMLHttpRequest()
  const done = new Promise<void>((resolve, reject) => {
    xhr.open('PUT', fileUrl(name, path) + (overwrite ? '&overwrite=1' : ''))
    xhr.setRequestHeader('Content-Type', 'application/octet-stream')
    xhr.upload.onprogress = (e) => onProgress(e.loaded)
    xhr.onerror = () => reject(new ApiError(0, 'The upload was interrupted'))
    xhr.onabort = () => reject(new ApiError(0, 'Cancelled'))
    xhr.onload = () => {
      if (xhr.status >= 200 && xhr.status < 300) return resolve()
      let msg = xhr.statusText || 'Upload failed'
      try { msg = JSON.parse(xhr.responseText).error ?? msg } catch { /* not JSON */ }
      if (xhr.status === 401) onUnauthorized?.()
      reject(new ApiError(xhr.status, msg))
    }
    xhr.send(file)
  })
  return { done, cancel: () => xhr.abort() }
}

/** WebSocket URL for a server's remote desktop. */
export function desktopUrl(name: string): string {
  const proto = location.protocol === 'https:' ? 'wss' : 'ws'
  return `${proto}://${location.host}/api/v1/servers/${enc(name)}/desktop`
}

/** WebSocket URL for a terminal session on a server. */
export function shellUrl(name: string, cols: number, rows: number): string {
  const proto = location.protocol === 'https:' ? 'wss' : 'ws'
  return `${proto}://${location.host}/api/v1/servers/${enc(name)}/shell?cols=${cols}&rows=${rows}`
}

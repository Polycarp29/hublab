import { defineStore } from 'pinia'
import { computed, ref, watch } from 'vue'
import type { Capability } from '@/api/types'
import type { IconName } from '@/components/icons'

export interface App {
  key: string
  label: string
  path: string // {name} stands for the server
  icon: string // in public/icons/flat-remix
  w: number
  h: number
  many?: boolean // makes sense to have open twice
  cap?: Capability // what the server must allow
  owner?: boolean
}

/** On the home screen: what concerns every server. */
export const homeApps: App[] = [
  { key: 'overview', label: 'Monitor', path: '/', icon: 'utilities-system-monitor', w: 1080, h: 640 },
  { key: 'deploy', label: 'Deploy', path: '/deploy', icon: 'application-x-executable', w: 900, h: 620, cap: 'shell' },
  { key: 'run', label: 'Run', path: '/run', icon: 'application-x-shellscript', w: 900, h: 620, cap: 'shell' },
  { key: 'uptime', label: 'Uptime', path: '/uptime', icon: 'text-html', w: 900, h: 620 },
  { key: 'lab', label: 'App lab', path: '/lab', icon: 'lab', w: 1320, h: 760, owner: true },
  { key: 'phones', label: 'Phones', path: '/phones', icon: 'phone', w: 900, h: 640 },
  { key: 'sync', label: 'Sync', path: '/sync', icon: 'freefilesync', w: 900, h: 560 },
  { key: 'audit', label: 'Audit log', path: '/audit', icon: 'gnome-logs', w: 980, h: 580 },
  { key: 'users', label: 'Users', path: '/users', icon: 'system-users', w: 760, h: 480 },
  { key: 'add-server', label: 'Add server', path: '/servers/new', icon: 'system-software-install', w: 900, h: 620, owner: true },
]

/** On a server's own screen. */
export const serverApps: App[] = [
  { key: 'server', label: 'Monitor', path: '/servers/{name}', icon: 'utilities-system-monitor', w: 1040, h: 640 },
  { key: 'files', label: 'Files', path: '/files/{name}', icon: 'system-file-manager', w: 980, h: 600, many: true, cap: 'files' },
  { key: 'terminal', label: 'Terminal', path: '/terminal/{name}', icon: 'utilities-terminal', w: 820, h: 500, many: true, cap: 'shell' },
  { key: 'tasks', label: 'Tasks', path: '/servers/{name}/tasks', icon: 'htop', w: 860, h: 580, cap: 'shell' },
  { key: 'services', label: 'Services', path: '/servers/{name}/services', icon: 'preferences-system', w: 960, h: 600 },
  { key: 'containers', label: 'Containers', path: '/servers/{name}/containers', icon: 'package-x-generic', w: 960, h: 600, cap: 'shell' },
  { key: 'storage', label: 'Storage', path: '/servers/{name}/storage', icon: 'drive-harddisk', w: 860, h: 640, cap: 'shell' },
  { key: 'desktop', label: 'Remote', path: '/desktop/{name}', icon: 'krdc', w: 1040, h: 660, cap: 'desktop' },
]

/** On a Windows computer's screen, which looks like Windows. */
export const winApps: (App & { tile?: [IconName, string] })[] = [
  { key: 'files', label: 'Files', path: '/files/{name}', icon: 'folder', w: 1040, h: 620, many: true, cap: 'files' },
  { key: 'terminal', label: 'Terminal', path: '/terminal/{name}', icon: '', tile: ['term', '#2B2B2B'], w: 860, h: 520, many: true, cap: 'shell' },
  { key: 'tasks', label: 'Task manager', path: '/servers/{name}/tasks', icon: '', tile: ['bars', '#1F7A8C'], w: 900, h: 600, cap: 'shell' },
  { key: 'server', label: 'Monitor', path: '/servers/{name}', icon: '', tile: ['chart', '#1F6FC4'], w: 1040, h: 640 },
  { key: 'health', label: 'Settings', path: '/servers/{name}/health', icon: '', tile: ['gear', '#6B7785'], w: 980, h: 640 },
  { key: 'services', label: 'Services', path: '/servers/{name}/services', icon: '', tile: ['cogs', '#8A5A1C'], w: 980, h: 600 },
]

const patterns = [...homeApps, ...serverApps, ...winApps.filter((a) => !serverApps.some((b) => b.key === a.key))].map((app) => ({
  app, re: new RegExp('^' + app.path.replace('{name}', '([^/]+)') + '$'),
}))

/** Which app an address belongs to, and whose screen it goes on ('' = home). */
export function place(path: string): { app: App; server: string } {
  const p = path.split('?')[0]!
  // /servers/new looks like a server's address: home apps come first.
  for (const { app, re } of patterns) {
    const m = re.exec(p)
    if (m) return { app, server: m[1] ? decodeURIComponent(m[1]) : '' }
  }
  const first = p.split('/')[1]
  return { app: [...serverApps, ...homeApps].find((a) => a.path.split('/')[1] === first) ?? homeApps[0]!, server: '' }
}

export type Snap = '' | 'max' | 'left' | 'right'

export interface Win {
  id: number
  space: string // the server whose screen it is on; '' = home
  src: string // where its frame starts; never changes, or the frame would reload
  path: string // where it is now
  title: string
  x: number
  y: number
  w: number
  h: number
  z: number
  snap: Snap
  min: boolean
}

const KEY = 'labhub.desk'
const SPACE_KEY = 'labhub.desk.screen'
const MOST = 16

function saved(): Win[] {
  try {
    const list: unknown = JSON.parse(localStorage.getItem(KEY) ?? '[]')
    if (!Array.isArray(list)) return []
    return list.filter((w): w is Win => !!w && typeof w.path === 'string' && /^\/(?!\/)/.test(w.path) && typeof w.space === 'string'
      && [w.x, w.y, w.w, w.h, w.z].every(Number.isFinite)).slice(0, MOST).map((w, i) => ({
      id: i + 1, space: w.space, src: w.path, path: w.path, title: String(w.title), x: w.x, y: w.y, w: w.w, h: w.h, z: w.z,
      snap: (['max', 'left', 'right'] as const).find((s) => s === w.snap) ?? '', min: !!w.min,
    }))
  } catch {
    return []
  }
}

function savedSpace(): string {
  try { return localStorage.getItem(SPACE_KEY) ?? '' } catch { return '' }
}

export const useWindows = defineStore('windows', () => {
  const list = ref<Win[]>(saved())
  const space = ref(savedSpace()) // whose screen is showing
  let nextId = list.value.length + 1
  const here = computed(() => list.value.filter((w) => w.space === space.value))
  const top = computed(() => here.value.filter((w) => !w.min).reduce<Win | null>((a, w) => !a || w.z > a.z ? w : a, null))

  watch(list, (l) => {
    try { localStorage.setItem(KEY, JSON.stringify(l)) } catch { /* storage unavailable */ }
  }, { deep: true })
  watch(space, (s) => {
    try { localStorage.setItem(SPACE_KEY, s) } catch { /* storage unavailable */ }
  })

  const get = (id: number) => list.value.find((w) => w.id === id)

  function focus(id: number) {
    const w = get(id)
    if (!w) return
    space.value = w.space
    w.min = false
    if (top.value !== w || w.z === 0) w.z = Math.max(0, ...list.value.map((x) => x.z)) + 1
  }

  /** Opens a window on the right screen, or brings forward the one already there. False = too many. */
  function open(path: string, area: { w: number; h: number }, another = false): boolean {
    const { app, server } = place(path)
    const on = server || (homeApps.includes(app) ? '' : space.value)
    const there = list.value.filter((w) => w.space === on && place(w.path).app.key === app.key)
    const same = there.find((w) => w.path === path) ?? (app.many ? undefined : there[0])
    if (same && !another) {
      focus(same.id)
      return true
    }
    if (list.value.length >= MOST) return false
    const w = Math.min(app.w, area.w - 24), h = Math.min(app.h, area.h - 24)
    const id = nextId++
    const step = (id % 6) * 30
    list.value.push({
      id, space: on, src: path, path, title: app.label, z: 0, snap: '', min: false, w, h,
      x: Math.max(0, Math.min(area.w - w, Math.round((area.w - w) / 2) - 60 + step)),
      y: Math.max(0, Math.min(area.h - h, Math.round((area.h - h) / 3) - 30 + step)),
    })
    focus(id)
    return true
  }

  function close(id: number) {
    list.value = list.value.filter((w) => w.id !== id)
  }
  /** Forgets the screens of servers that are gone. */
  function prune(servers: string[]) {
    if (list.value.some((w) => w.space && !servers.includes(w.space))) list.value = list.value.filter((w) => !w.space || servers.includes(w.space))
    if (space.value && !servers.includes(space.value)) space.value = ''
  }

  return { list, space, here, top, get, focus, open, close, prune }
})

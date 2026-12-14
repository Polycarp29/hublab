<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { onBeforeRouteLeave, onBeforeRouteUpdate, RouterLink, useRoute, useRouter } from 'vue-router'
import LhPrompt from '@/components/LhPrompt.vue'
import LhButton from '@/components/LhButton.vue'
import LhModal from '@/components/LhModal.vue'
import LhIcon from '@/components/LhIcon.vue'
import FileGlyph from '@/components/FileGlyph.vue'
import { embedded } from '@/desk/embed'
import { isWindowsName, windowsPath, winSkin } from '@/desk/skin'
import FileViewer from '@/components/FileViewer.vue'
import SyncTo from '@/components/SyncTo.vue'
import FolderTree from '@/components/FolderTree.vue'
import type { IconName } from '@/components/icons'
import { api, ApiError, fileUrl, uploadFile } from '@/api/client'
import { fmtBytes, fmtSize, fmtTime } from '@/api/format'
import { useServersStore } from '@/stores/servers'
import { useAuthStore } from '@/stores/auth'
import type { FileEntry, Listing } from '@/api/types'

const route = useRoute()
const router = useRouter()
const store = useServersStore()
const canFiles = useAuthStore().can('operator')
onBeforeUnmount(store.startPolling())

const name = computed(() => typeof route.params.name === 'string' ? route.params.name : '')
const wanted = computed(() => typeof route.query.path === 'string' ? route.query.path : '')
const choices = computed(() => store.list.filter((s) => s.caps.includes('files') && (s.online || s.name === name.value)))
const join = (dir: string, n: string) => dir === '/' ? `/${n}` : `${dir}/${n}`
const where = (path: string) => ({ name: 'files', params: { name: name.value }, query: path ? { path } : {} })

// On Windows, / holds the drives.
const win = computed(() => isWindowsName(name.value))
const atDrives = computed(() => win.value && listing.value?.path === '/')
const pretty = (p: string) => win.value ? windowsPath(p) : p
const isHidden = (e: FileEntry) => e.hidden ?? (!win.value && e.name.startsWith('.'))

// ---- listing ----

const listing = ref<Listing | null>(null)
const loading = ref(false)
const error = ref('')
const showHidden = ref(false)
let seq = 0 // only the newest request may change the screen

async function load() {
  const mine = ++seq
  if (!name.value || !canFiles.value) { listing.value = null; loading.value = false; return }
  loading.value = true
  try {
    const l = await api.files(name.value, wanted.value)
    if (mine !== seq) return
    listing.value = l
    error.value = ''
  } catch (e) {
    if (mine !== seq) return
    listing.value = null
    error.value = e instanceof Error ? e.message : 'Could not open the folder'
  } finally {
    if (mine === seq) loading.value = false
  }
}

const canSync = computed(() => store.list.find((s) => s.name === name.value)?.caps.includes('sync'))
const online = computed(() => store.list.find((s) => s.name === name.value)?.online)
const hiddenCount = computed(() => listing.value?.entries.filter(isHidden).length ?? 0)
// One line or icon on screen. In the details view an opened folder's contents follow it, one level deeper.
interface Item { e: FileEntry; dir: string; path: string; depth: number }
type SortKey = 'name' | 'size' | 'mtime'
const columns: { k: SortKey; t: string }[] = [{ k: 'name', t: 'Name' }, { k: 'size', t: 'Size' }, { k: 'mtime', t: 'Modified' }]
const sortKey = ref<SortKey>('name')
const sortDown = ref(false)
const filter = ref('')
const showFilter = ref(false)
const inner = ref<Record<string, FileEntry[]>>({}) // contents of folders opened in the details view

function sorted(list: FileEntry[], filtered: boolean): FileEntry[] {
  const q = filtered && showFilter.value ? filter.value.trim().toLowerCase() : ''
  const by = (a: FileEntry, b: FileEntry) => a.name.localeCompare(b.name, undefined, { numeric: true })
  const k = sortKey.value
  const dir = sortDown.value ? -1 : 1
  return list.filter((e) => (showHidden.value || !isHidden(e)) && (!q || e.name.toLowerCase().includes(q)))
    .sort((a, b) => Number(b.type === 'dir') - Number(a.type === 'dir') || dir * (k === 'name' ? by(a, b) : a[k] - b[k] || by(a, b)))
}
function sortBy(k: SortKey) {
  if (sortKey.value === k) sortDown.value = !sortDown.value
  else { sortKey.value = k; sortDown.value = false }
}
const ariaSort = (k: SortKey) => sortKey.value !== k ? 'none' as const : sortDown.value ? 'descending' as const : 'ascending' as const
const rows = computed(() => sorted(listing.value?.entries ?? [], true))
const items = computed(() => {
  const out: Item[] = []
  const add = (list: FileEntry[], dir: string, depth: number) => {
    for (const e of list) {
      const path = join(dir, e.name)
      out.push({ e, dir, path, depth })
      const sub = view.value === 'details' ? inner.value[path] : undefined
      if (sub) add(sorted(sub, false), path, depth + 1)
    }
  }
  if (listing.value) add(rows.value, listing.value.path, 0)
  return out
})
async function loadInner(path: string) {
  const n = name.value, at = listing.value?.path
  try {
    const l = await api.files(n, path)
    if (n === name.value && at === listing.value?.path) inner.value = { ...inner.value, [path]: l.entries }
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Could not open the folder'
  }
}
function expand(path: string) {
  if (!inner.value[path]) return void loadInner(path)
  inner.value = Object.fromEntries(Object.entries(inner.value).filter(([k]) => !inside(k, path)))
}

const crumbs = computed(() => {
  const parts = (listing.value?.path ?? wanted.value).split('/').filter(Boolean)
  return [{ label: win.value ? 'This PC' : '/', path: '/' }, ...parts.map((p, i) => ({ label: p, path: '/' + parts.slice(0, i + 1).join('/') }))]
})

function pickServer(e: Event) {
  void router.push({ name: 'files', params: { name: (e.target as HTMLSelectElement).value } })
}

// ---- side panel: places and the folder tree ----

const wide = window.matchMedia('(min-width: 640px)').matches
const showPanel = ref(wide)
const treeRev = ref(0) // raise it after changing folders
const home = ref<Listing | null>(null)
async function loadHome() {
  home.value = null
  const n = name.value
  if (!n || !canFiles.value) return
  try {
    const l = await api.files(n, '')
    if (n === name.value) home.value = l
  } catch { /* the main view shows why */ }
}
const current = computed(() => listing.value?.path ?? wanted.value)
const inside = (path: string, dir: string) => dir === '/' || path === dir || path.startsWith(dir + '/')
// The tree starts at the home folder, or at / once you leave it.
const treeRoot = computed(() => !win.value && home.value && inside(current.value || home.value.path, home.value.path) ? home.value.path : '/')

const placeNames = ['Desktop', 'Documents', 'Downloads', 'Music', 'Pictures', 'Videos'] // in Dolphin's order
const places = computed(() => {
  const h = home.value
  if (!h) return []
  const dirs = new Set(h.entries.filter((e) => e.type === 'dir').map((e) => e.name))
  return [{ label: 'Home', path: h.path }, ...placeNames.filter((n) => dirs.has(n)).map((n) => ({ label: n, path: join(h.path, n) }))]
})
const serverNow = computed(() => store.list.find((s) => s.name === name.value))
const mounts = computed(() => serverNow.value?.info.detail?.disks ?? [])
const devices = computed(() => {
  if (win.value) return [{ label: 'This PC', path: '/', pct: -1 }, ...mounts.value.map((k) => ({ label: `Disk (${k.path})`, path: '/' + k.path, pct: Math.round(k.used / (k.total || 1) * 100) }))]
  const list = mounts.value.map((k) => ({ label: k.path === '/' ? 'Root' : k.path.split('/').pop()!, path: k.path, pct: Math.round(k.used / (k.total || 1) * 100) }))
  return list.some((k) => k.path === '/') ? list : [{ label: 'Root', path: '/', pct: -1 }, ...list]
})
const driveList = computed(() => (listing.value?.entries ?? []).map((e) => {
  const k = mounts.value.find((x) => x.path === e.name)
  return { label: `Disk (${e.name})`, path: '/' + e.name, total: k?.total ?? 0, free: k ? k.total - k.used : 0, pct: k ? Math.round(k.used / (k.total || 1) * 100) : 0 }
}))
const others = computed(() => choices.value.filter((s) => s.online && s.name !== name.value))
const freeHere = computed(() => {
  const m = mounts.value.filter((k) => current.value && inside(current.value, (win.value ? '/' : '') + k.path)).sort((a, b) => b.path.length - a.path.length)[0]
  return m ? `${fmtBytes(m.total - m.used)} free` : ''
})
const parent = computed(() => {
  const p = listing.value?.path
  return p && p !== '/' ? p.slice(0, p.lastIndexOf('/')) || '/' : ''
})

// ---- icons or list ----

const VIEW_KEY = 'labhub.files.view'
type View = 'icons' | 'compact' | 'details'
const views: { key: View; label: string; icon: IconName }[] = [
  { key: 'icons', label: 'Icons', icon: 'grid' }, { key: 'compact', label: 'Compact', icon: 'columns' }, { key: 'details', label: 'Details', icon: 'list' },
]
const view = ref<View>('icons')
try {
  const v = localStorage.getItem(VIEW_KEY)
  view.value = v === 'list' ? 'details' : views.find((x) => x.key === v)?.key ?? 'icons'
} catch { /* storage unavailable */ }
watch(view, (v) => { try { localStorage.setItem(VIEW_KEY, v) } catch { /* ignore */ } })

// As in Parrot OS a click selects and a double click opens. Touch and keyboard open at once.
const selected = ref('')
const chosen = computed(() => items.value.find((i) => i.path === selected.value) ?? null)
// What the Sync button sends: what is selected, or else the folder on screen.
const canSend = (e: FileEntry) => canSync.value && (e.type === 'dir' || e.type === 'file')
const syncWhat = computed(() => chosen.value && canSend(chosen.value.e) ? { path: chosen.value.path, file: chosen.value.e.type === 'file' } : { path: listing.value?.path ?? '', file: false })
const sending = ref<null | { path: string; file: boolean; mode: 'copy' | 'sync' }>(null)
function send(it: Item, mode: 'copy' | 'sync') {
  sending.value = { path: it.path, file: it.e.type === 'file', mode }
  closeMenu()
}
let pointer = 'mouse'
const notePointer = (ev: PointerEvent) => { pointer = ev.pointerType }
function clickItem(ev: MouseEvent, it: Item) {
  if (ev.ctrlKey || ev.metaKey || ev.shiftKey) return // the browser's own: new tab...
  const now = ev.detail === 0 || pointer === 'touch'
  selected.value = it.path
  if (it.e.type === 'dir') {
    ev.preventDefault()
    if (now) void router.push(where(it.path))
  } else if (now && it.e.type === 'file') viewing.value = it
  else if (now) void openMenu(ev, it)
}
function openItem(it: Item) {
  if (pointer === 'touch') return // already opened by the first tap
  if (it.e.type === 'dir') return void router.push(where(it.path))
  if (it.e.type === 'file') viewing.value = it
}

// The viewer walks through the files on screen.
const viewing = ref<Item | null>(null)
const viewer = ref<InstanceType<typeof FileViewer> | null>(null)
const viewables = computed(() => items.value.filter((i) => i.e.type === 'file'))
const viewAt = computed(() => viewables.value.findIndex((i) => i.path === viewing.value?.path))
function stepView(by: number) {
  const next = viewables.value[viewAt.value + by]
  if (next) { viewing.value = next; selected.value = next.path }
}
// Parrot OS's own setting: a double click on the empty background shows hidden files.
function emptySpace(ev: MouseEvent, twice = false) {
  if ((ev.target as HTMLElement).closest('a, button, tr')) return
  if (twice) showHidden.value = !showHidden.value
  else selected.value = ''
}
async function reload() {
  await Promise.all([load(), ...Object.keys(inner.value).map(loadInner)])
}

const filterEl = ref<HTMLInputElement | null>(null)
function toggleFilter() {
  showFilter.value = !showFilter.value
  if (!showFilter.value) filter.value = ''
  else void nextTick(() => filterEl.value?.focus())
}
const when = (e: FileEntry) => fmtTime(new Date(e.mtime * 1000).toISOString())
const tip = (e: FileEntry) => [e.name, e.type === 'file' && fmtSize(e.size), `Modified ${when(e)}`].filter(Boolean).join('\n')
const summary = computed(() => {
  const dirs = rows.value.filter((e) => e.type === 'dir').length
  const files = rows.value.length - dirs
  const size = rows.value.reduce((a, e) => a + (e.type === 'file' ? e.size : 0), 0)
  return [dirs && `${dirs} ${dirs === 1 ? 'folder' : 'folders'}`, files && `${files} ${files === 1 ? 'file' : 'files'} (${fmtSize(size)})`].filter(Boolean).join(', ') || 'Empty'
})

// ---- menu of one file or folder ----

const menu = ref<{ it: Item; x: number; y: number } | null>(null)
const menuEl = ref<HTMLElement | null>(null)
let menuFrom: HTMLElement | null = null
async function openMenu(ev: MouseEvent, it: Item) {
  selected.value = it.path
  menuFrom = (ev.currentTarget as HTMLElement | null)
  let { clientX: x, clientY: y } = ev
  if (!x && !y && menuFrom) { // opened from the keyboard
    const r = menuFrom.getBoundingClientRect()
    x = r.left + 16; y = r.top + 16
  }
  menu.value = { it, x, y }
  await nextTick()
  const el = menuEl.value
  if (!el || !menu.value) return
  menu.value.x = Math.max(8, Math.min(x, window.innerWidth - el.offsetWidth - 8))
  menu.value.y = Math.max(8, Math.min(y, window.innerHeight - el.offsetHeight - 8))
  el.querySelector<HTMLElement>('a, button')?.focus()
}
function closeMenu(refocus = false) {
  if (menu.value && refocus) menuFrom?.focus()
  menu.value = null
}
function menuKey(ev: KeyboardEvent) {
  if (ev.key === 'Escape') return closeMenu(true)
  if (ev.key === 'Tab') return closeMenu()
  if (ev.key !== 'ArrowDown' && ev.key !== 'ArrowUp') return
  ev.preventDefault()
  const all = [...(menuEl.value?.querySelectorAll<HTMLElement>('a, button') ?? [])]
  const i = all.indexOf(document.activeElement as HTMLElement)
  all[(i + (ev.key === 'ArrowDown' ? 1 : -1) + all.length) % all.length]?.focus()
}
const outside = (ev: Event) => { if (menu.value && !menuEl.value?.contains(ev.target as Node)) closeMenu() }
onMounted(() => { document.addEventListener('pointerdown', outside); document.addEventListener('scroll', outside, true) })
onBeforeUnmount(() => { document.removeEventListener('pointerdown', outside); document.removeEventListener('scroll', outside, true) })

// ---- new folder, rename, delete ----

const form = ref<'' | 'folder' | 'rename' | 'delete'>('')
const target = ref<FileEntry | null>(null)
const input = ref('')
const busy = ref(false)
const formError = ref('')

const isFolder = computed(() => target.value?.type === 'dir' && !target.value.link)
const targetDir = ref('') // the folder the target is in

function closeForms() { form.value = ''; target.value = null; formError.value = '' }
function openForm(kind: 'folder' | 'rename' | 'delete', it: Item | null = null) {
  const e = it?.e ?? null
  form.value = kind
  target.value = e
  targetDir.value = it?.dir ?? ''
  input.value = kind === 'rename' && e ? e.name : ''
  formError.value = ''
}
async function submitForm() {
  const dir = listing.value?.path
  const n = input.value.trim()
  if (!dir || busy.value) return
  if (form.value !== 'delete' && (!n || n === '.' || n === '..' || n.includes('/'))) {
    formError.value = 'Enter a name without any slashes'
    return
  }
  busy.value = true
  formError.value = ''
  try {
    if (form.value === 'folder') await api.makeFolder(name.value, join(dir, n))
    else if (form.value === 'rename' && target.value) {
      if (n !== target.value.name) await api.renameFile(name.value, join(targetDir.value, target.value.name), join(targetDir.value, n))
    } else if (form.value === 'delete' && target.value) await api.deleteFile(name.value, join(targetDir.value, target.value.name))
    closeForms()
    treeRev.value++
    selected.value = ''
    await reload()
  } catch (e) {
    formError.value = e instanceof Error ? e.message : 'That did not work'
  } finally {
    busy.value = false
  }
}

// After the form state above: this runs straight away and uses it.
watch(name, loadHome, { immediate: true })
watch([name, wanted], () => {
  closeMenu()
  inner.value = {}
  selected.value = ''
  sending.value = null
  viewing.value = null
  filter.value = ''
  listing.value = null
  error.value = ''
  closeForms()
  void load()
}, { immediate: true })
watch(online, (now, before) => { if (now && before === false) { void load(); void loadHome(); treeRev.value++ } })

// ---- uploads: one at a time, each remembers where it was headed ----

interface Upload {
  id: number; file: File; server: string; dir: string; sent: number; overwrite: boolean
  state: 'waiting' | 'sending' | 'done' | 'failed' | 'exists'; error: string; cancel?: () => void
}
const uploads = ref<Upload[]>([])
const dragging = ref(false)
const picker = ref<HTMLInputElement | null>(null)
let nextId = 1
let running = false
const active = computed(() => uploads.value.some((u) => u.state === 'sending' || u.state === 'waiting'))

function addFiles(files: File[]) {
  const l = listing.value
  if (!l) return
  const taken = new Set(l.entries.map((e) => e.name))
  for (const file of files) {
    const exists = taken.has(file.name)
    uploads.value.push(reactive<Upload>({
      id: nextId++, file, server: name.value, dir: l.path, sent: 0, overwrite: false,
      state: exists ? 'exists' : 'waiting', error: '',
    }))
  }
  void pump()
}
async function pump() {
  if (running) return
  running = true
  for (let u; (u = uploads.value.find((x) => x.state === 'waiting'));) {
    u.state = 'sending'
    u.sent = 0
    const up = u
    const job = uploadFile(u.server, join(u.dir, u.file.name), u.file, u.overwrite, (n) => { up.sent = n })
    u.cancel = job.cancel
    try {
      await job.done
      u.state = 'done'
    } catch (e) {
      u.state = e instanceof ApiError && e.status === 409 && e.message.includes('already exists') ? 'exists' : 'failed'
      u.error = e instanceof Error ? e.message : 'Upload failed'
    }
    u.cancel = undefined
    if (u.state === 'done' && u.server === name.value && u.dir === listing.value?.path) await load()
  }
  running = false
}
function retry(u: Upload, overwrite: boolean) {
  u.overwrite = overwrite
  u.state = 'waiting'
  void pump()
}
function dropUpload(u: Upload) {
  u.cancel?.()
  uploads.value = uploads.value.filter((x) => x.id !== u.id)
}
function picked(e: Event) {
  const el = e.target as HTMLInputElement
  addFiles([...(el.files ?? [])])
  el.value = ''
}
function dropped(e: DragEvent) {
  dragging.value = false
  if (!listing.value || atDrives.value || !e.dataTransfer) return
  const items = [...e.dataTransfer.items].filter((i) => i.kind === 'file')
  const files = items.filter((i) => !i.webkitGetAsEntry()?.isDirectory).map((i) => i.getAsFile()).filter((f): f is File => !!f)
  error.value = files.length < items.length ? "Folders can't be uploaded, only files. Tip: pack the folder into a .zip first." : ''
  addFiles(files)
}

const warnUnload = (e: BeforeUnloadEvent) => { if (active.value) e.preventDefault() }
onMounted(() => window.addEventListener('beforeunload', warnUnload))
onBeforeUnmount(() => {
  window.removeEventListener('beforeunload', warnUnload)
  for (const u of uploads.value) if (u.state === 'waiting') u.state = 'failed'
  for (const u of uploads.value) u.cancel?.()
})
const mayLeave = () => !viewer.value?.dirty || window.confirm('Your changes to this file are not saved. Leave without saving?')
onBeforeRouteUpdate(mayLeave)
onBeforeRouteLeave(() => mayLeave() && (!active.value || window.confirm('Files are still uploading. Leave this page and cancel them?')))
</script>

<template>
  <header class="head" :class="{ bare: embedded && name }">
    <div>
      <LhPrompt path="~/files">Files</LhPrompt>
      <p class="muted" style="margin: 4px 0 0">Browse, upload and download with the agent's own permissions</p>
    </div>
    <div v-if="!embedded || !name">
      <label class="sr-only" for="srv">Server</label>
      <select id="srv" class="field" style="min-width: 200px" :value="name" @change="pickServer">
        <option value="" disabled>Choose a server…</option>
        <option v-for="s in choices" :key="s.name" :value="s.name">{{ s.name }}{{ s.online ? '' : ' (offline)' }}</option>
      </select>
    </div>
  </header>

  <div v-if="!canFiles" class="card empty"><p class="muted" style="margin: 0">Your role can't open files. Ask an owner for the operator role.</p></div>
  <div v-else-if="!name" class="card empty">
    <h2 style="font-size: 18px">No server chosen</h2>
    <p class="muted" style="margin: 0">{{ choices.length ? 'Choose a server above.' : 'No servers with file access are online right now.' }}</p>
  </div>

  <template v-else>
    <FileViewer v-if="viewing" ref="viewer" :server="name" :file="viewing" :has-prev="viewAt > 0" :has-next="viewAt >= 0 && viewAt < viewables.length - 1"
      @close="viewing = null" @step="stepView" @saved="reload" />

    <SyncTo v-if="sending" :server="name" v-bind="sending" @close="sending = null" />

    <LhModal v-if="form === 'delete' && target" :title="isFolder ? 'Delete this folder?' : 'Delete this file?'" :busy="busy" @close="closeForms">
      <p style="margin: 0"><b>{{ target.name }}</b> will be permanently deleted from <b>{{ name }}</b>. This can't be undone.</p>
      <p class="mono muted" style="margin: 0; font-size: 12px">{{ pretty(join(targetDir, target.name)) }}</p>
      <p v-if="isFolder" class="muted" style="margin: 0">Only an empty folder can be deleted.</p>
      <p v-if="formError" class="err" role="alert" style="margin: 0">{{ formError }}</p>
      <div style="display: flex; justify-content: flex-end; gap: 8px; margin-top: 8px">
        <LhButton autofocus :disabled="busy" @click="closeForms">Cancel</LhButton>
        <LhButton variant="danger" :disabled="busy" @click="submitForm">{{ busy ? 'Deleting…' : isFolder ? 'Delete folder' : 'Delete file' }}</LhButton>
      </div>
    </LhModal>

    <form v-if="form === 'folder' || form === 'rename'" class="card form" @submit.prevent="submitForm">
      <div style="flex: 1; min-width: 240px">
          <label for="fname" style="font-weight: 600">{{ form === 'folder' ? 'New folder' : `Rename ${target?.name}` }}</label>
          <input id="fname" :key="form + target?.name" v-model="input" class="field" style="display: block; width: 100%; margin-top: 8px" autocomplete="off" spellcheck="false" @vue:mounted="({ el }: { el: HTMLInputElement }) => el.focus()">
        <p v-if="formError" class="err" role="alert" style="margin: 8px 0 0">{{ formError }}</p>
      </div>
      <div style="display: flex; gap: 8px">
        <LhButton @click="closeForms">Cancel</LhButton>
        <LhButton type="submit" variant="primary" :disabled="busy">{{ form === 'folder' ? 'Create' : 'Rename' }}</LhButton>
      </div>
    </form>

    <section v-if="uploads.length" class="card" aria-label="Uploads" style="flex: none; max-height: 200px; overflow: auto">
      <div v-for="u in uploads" :key="u.id" class="up">
        <div style="flex: 1; min-width: 200px">
          <div class="ell">{{ u.file.name }} <span class="muted">to {{ u.server }}:{{ isWindowsName(u.server) ? windowsPath(u.dir) : u.dir }}</span></div>
          <progress v-if="u.state === 'sending'" :value="u.sent" :max="u.file.size || 1" :aria-label="`Uploading ${u.file.name}`" />
          <div class="muted" style="font-size: 12px" :class="{ err: u.state === 'failed' }" role="status">
            <template v-if="u.state === 'waiting'">Waiting · {{ fmtSize(u.file.size) }}</template>
            <template v-else-if="u.state === 'sending'">{{ u.sent >= u.file.size ? 'Saving…' : `${fmtSize(u.sent)} of ${fmtSize(u.file.size)}` }}</template>
            <template v-else-if="u.state === 'done'">Uploaded · {{ fmtSize(u.file.size) }}</template>
            <template v-else-if="u.state === 'exists'">A file with this name is already there</template>
            <template v-else>{{ u.error }}</template>
          </div>
        </div>
        <LhButton v-if="u.state === 'exists'" size="sm" variant="danger" @click="retry(u, true)">Replace it</LhButton>
        <LhButton v-if="u.state === 'failed'" size="sm" @click="retry(u, u.overwrite)">Try again</LhButton>
        <LhButton size="sm" icon="x" :aria-label="`Remove ${u.file.name} from the list`" @click="dropUpload(u)">{{ u.state === 'sending' ? 'Cancel' : 'Close' }}</LhButton>
      </div>
    </section>

    <div class="card dolphin">
      <div class="titlebar" :title="current">{{ current ? pretty(current) : '…' }} — {{ name }}</div>
      <div class="bar" role="toolbar" aria-label="Folder tools">
        <button type="button" class="tool" aria-label="Back" title="Back" @click="router.back()"><LhIcon name="chev" /></button>
        <button type="button" class="tool" aria-label="Forward" title="Forward" @click="router.forward()"><LhIcon name="chevr" /></button>
        <button type="button" class="tool" aria-label="Up one folder" title="Up one folder" :disabled="!parent" @click="router.push(where(parent))"><LhIcon name="up" /></button>
        <div class="group" role="group" aria-label="View">
          <button v-for="v in views" :key="v.key" type="button" class="tool" :class="{ on: view === v.key }" :aria-pressed="view === v.key" :aria-label="v.label" :title="v.label" @click="view = v.key"><LhIcon :name="v.icon" :size="17" /></button>
        </div>
        <nav aria-label="Folder" class="crumbs">
          <template v-for="(c, i) in crumbs" :key="c.path">
            <LhIcon v-if="i" name="chevr" :size="12" class="muted" />
            <span v-if="i === crumbs.length - 1" class="crumb" aria-current="page">{{ c.label }}</span>
            <RouterLink v-else class="crumb" aria-current-value="false" :to="where(c.path)">{{ c.label }}</RouterLink>
          </template>
        </nav>
        <button type="button" class="tool" :class="{ on: showFilter }" :aria-pressed="showFilter" aria-label="Filter" title="Filter" @click="toggleFilter"><LhIcon name="filter" :size="17" /></button>
        <button type="button" class="tool" aria-label="Refresh" title="Refresh" :disabled="loading" @click="reload(); treeRev++"><LhIcon name="sync" :size="16" /></button>
        <button type="button" class="tool" :class="{ on: showPanel }" :aria-pressed="showPanel" aria-label="Side panel" title="Side panel" @click="showPanel = !showPanel"><LhIcon name="panel" :size="17" /></button>
        <LhButton v-if="listing && canSync && !(atDrives && !chosen)" size="sm" icon="sync" :title="`Sync ${syncWhat.path} to another server`" @click="sending = { ...syncWhat, mode: 'sync' }">Sync</LhButton>
        <LhButton size="sm" icon="plus" :disabled="!listing || atDrives" @click="openForm('folder')">New folder</LhButton>
        <LhButton size="sm" variant="primary" icon="upload" :disabled="!listing || atDrives" @click="picker?.click()">Upload</LhButton>
        <input ref="picker" type="file" multiple hidden @change="picked">
      </div>
      <div v-if="showFilter" class="filter"><label for="ffilter">Filter</label><input id="ffilter" ref="filterEl" v-model="filter" class="field" autocomplete="off" spellcheck="false" @keydown.escape="toggleFilter"></div>

      <div class="panes">
        <aside v-if="showPanel" class="side" aria-label="Places and folders">
          <template v-if="places.length">
            <h2 class="lbl">Places</h2>
            <RouterLink v-for="p in places" :key="p.path" :to="where(p.path)" class="place" :class="{ on: current === p.path }" :aria-current-value="current === p.path ? 'page' : 'false'"><FileGlyph dir :name="p.label" :size="22" />{{ p.label }}</RouterLink>
          </template>
          <template v-if="others.length">
            <h2 class="lbl">Remote</h2>
            <RouterLink v-for="o in others" :key="o.name" :to="`/files/${encodeURIComponent(o.name)}`" aria-current-value="false" class="place"><LhIcon name="server" :size="18" />{{ o.name }}</RouterLink>
          </template>
          <h2 class="lbl">Devices</h2>
          <RouterLink v-for="p in devices" :key="p.path" :to="where(p.path)" class="place" :class="{ on: current === p.path }" :aria-current-value="current === p.path ? 'page' : 'false'" :title="p.path">
            <img :src="winSkin ? `/icons/win/${p.path === '/' ? 'pc' : 'drive'}.svg` : '/icons/flat-remix/drive-harddisk.svg'" width="22" height="22" alt=""><span style="flex: 1; min-width: 0">{{ p.label }}<span v-if="p.pct >= 0" class="use"><span :style="{ width: p.pct + '%', background: p.pct >= 90 ? 'var(--warn)' : 'var(--s1)' }" /></span></span>
            <span v-if="p.pct >= 0" class="mono muted" style="font-size: 11px">{{ p.pct }}%</span>
          </RouterLink>
          <h2 class="lbl">Folders</h2>
          <ul class="tree"><FolderTree :key="name + treeRoot" :server="name" :path="treeRoot" :label="win ? 'This PC' : treeRoot === '/' ? '/' : 'Home'" :current="current" :hidden="showHidden" :rev="treeRev" /></ul>
        </aside>

        <div class="main drop" :class="{ dragging }" @dragover.prevent="dragging = true" @dragleave.self="dragging = false" @drop.prevent="dropped"
          @pointerdown.capture="notePointer" @click="emptySpace($event)" @dblclick="emptySpace($event, true)">
          <p v-if="error" class="err msg" role="alert">{{ error }}</p>
          <p v-if="!listing" class="muted msg">{{ error ? '' : 'Loading…' }}</p>
          <p v-else-if="!rows.length" class="muted msg">{{ filter ? 'Nothing matches the filter.' : hiddenCount ? 'Only hidden files here.' : 'This folder is empty. Drop files here to upload them.' }}</p>

          <div v-else-if="atDrives" class="pc">
            <template v-if="places.length">
              <h2>Folders</h2>
              <div class="pcs"><RouterLink v-for="p in places" :key="p.path" :to="where(p.path)" aria-current-value="false"><FileGlyph dir :name="p.label" :size="40" /><span>{{ p.label }}</span></RouterLink></div>
            </template>
            <h2>Devices and drives</h2>
            <div class="pcs wide"><RouterLink v-for="d in driveList" :key="d.path" :to="where(d.path)" aria-current-value="false">
              <img src="/icons/win/drive.svg" width="48" height="48" alt=""><span>{{ d.label }}<template v-if="d.total"><span class="cap"><span :style="{ width: d.pct + '%', background: d.pct >= 90 ? 'var(--danger)' : 'var(--s1)' }" /></span><small class="muted">{{ fmtBytes(d.free) }} free of {{ fmtBytes(d.total) }}</small></template></span>
            </RouterLink></div>
          </div>
          <ul v-else-if="view !== 'details'" class="icons" :class="view">
            <li v-for="it in items" :key="it.path" class="cell" :class="{ faint: isHidden(it.e), sel: selected === it.path }">
              <component :is="it.e.type === 'dir' ? 'a' : 'button'" class="item" :href="it.e.type === 'dir' ? router.resolve(where(it.path)).href : undefined" :type="it.e.type === 'dir' ? undefined : 'button'"
                :title="tip(it.e)" @click="clickItem($event, it)" @dblclick="openItem(it)" @contextmenu.prevent="openMenu($event, it)">
                <span class="pic"><FileGlyph :dir="it.e.type === 'dir'" :name="it.e.name" :special="it.e.type === 'other'" :size="view === 'icons' ? 64 : 22" /><span v-if="it.e.link" class="lnk"><LhIcon name="expand" :size="view === 'icons' ? 11 : 8" /></span></span>
                <span class="fname">{{ it.e.name }}</span>
              </component>
              <button type="button" class="more" :aria-label="`Actions for ${it.e.name}`" aria-haspopup="menu" @click="openMenu($event, it)"><LhIcon name="more" :size="16" /></button>
            </li>
          </ul>

          <table v-else class="t details">
            <thead>
              <tr>
                <th v-for="c in columns" :key="c.k" scope="col" :class="c.k" :aria-sort="ariaSort(c.k)">
                  <button type="button" @click="sortBy(c.k)">{{ c.t }}<LhIcon v-if="sortKey === c.k" name="up" :size="12" :style="{ transform: sortDown ? 'rotate(180deg)' : undefined }" /></button>
                </th>
                <th scope="col" class="act"><span class="sr-only">Actions</span></th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="it in items" :key="it.path" :class="{ sel: selected === it.path, faint: isHidden(it.e) }" @contextmenu.prevent="openMenu($event, it)" @click="selected = it.path" @dblclick="openItem(it)">
                <th scope="row" class="name">
                  <div :style="{ paddingLeft: it.depth * 22 + 'px' }">
                    <button v-if="it.e.type === 'dir' && !it.e.link" type="button" class="tw" :aria-expanded="!!inner[it.path]" :aria-label="`${inner[it.path] ? 'Close' : 'Open'} ${it.e.name}`" @click.stop="expand(it.path)" @dblclick.stop><LhIcon name="chevr" :size="13" :style="{ transform: inner[it.path] ? 'rotate(90deg)' : undefined }" /></button>
                    <span v-else class="tw" />
                    <FileGlyph :dir="it.e.type === 'dir'" :name="it.e.name" :special="it.e.type === 'other'" :size="22" />
                    <a v-if="it.e.type === 'dir'" :href="router.resolve(where(it.path)).href" @click.stop="clickItem($event, it)">{{ it.e.name }}</a>
                    <button v-else type="button" class="plain" @click.stop="clickItem($event, it)">{{ it.e.name }}</button>
                    <span v-if="it.e.link" class="chip">link</span>
                  </div>
                </th>
                <td class="size">{{ it.e.type === 'file' ? fmtSize(it.e.size) : '' }}</td>
                <td class="mtime">{{ when(it.e) }}</td>
                <td class="act"><button type="button" class="more" :aria-label="`Actions for ${it.e.name}`" aria-haspopup="menu" @click.stop="openMenu($event, it)" @dblclick.stop><LhIcon name="more" :size="16" /></button></td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>

      <div v-if="listing" class="foot muted">
        <span v-if="chosen"><b>{{ chosen.e.name }}</b> ({{ chosen.e.type === 'dir' ? 'folder' : chosen.e.type === 'file' ? fmtSize(chosen.e.size) : 'special file' }})</span>
        <span v-else>{{ summary }}<template v-if="listing.truncated"> · this folder is too big to show everything</template></span>
        <span v-if="freeHere">{{ freeHere }}</span>
        <label v-if="hiddenCount || showHidden"><input v-model="showHidden" type="checkbox"> Show hidden files<template v-if="hiddenCount"> ({{ hiddenCount }})</template></label>
      </div>
    </div>

    <div v-if="menu" ref="menuEl" class="card menu" role="menu" :aria-label="menu.it.e.name" :style="{ left: menu.x + 'px', top: menu.y + 'px' }" @keydown="menuKey">
      <div class="mname muted">{{ menu.it.e.name }}</div>
      <RouterLink v-if="menu.it.e.type === 'dir'" role="menuitem" :to="where(menu.it.path)" @click="closeMenu()"><LhIcon name="folder" :size="16" />Open</RouterLink>
      <button v-if="menu.it.e.type === 'file'" type="button" role="menuitem" @click="viewing = menu.it; closeMenu()"><LhIcon name="eye" :size="16" />Open</button>
      <a v-if="menu.it.e.type === 'file'" role="menuitem" :href="fileUrl(name, menu.it.path)" :download="menu.it.e.name" @click="closeMenu()"><LhIcon name="download" :size="16" />Download</a>
      <template v-if="canSend(menu.it.e)">
        <button type="button" role="menuitem" @click="send(menu.it, 'copy')"><LhIcon name="copy" :size="16" />Copy to another server</button>
        <button type="button" role="menuitem" @click="send(menu.it, 'sync')"><LhIcon name="sync" :size="16" />Sync to another server</button>
      </template>
      <button type="button" role="menuitem" @click="openForm('rename', menu.it); closeMenu()"><LhIcon name="file" :size="16" />Rename</button>
      <button type="button" role="menuitem" class="danger" @click="openForm('delete', menu.it); closeMenu()"><LhIcon name="x" :size="16" />Delete</button>
    </div>
  </template>
</template>

<style scoped>
.head { display: flex; flex-wrap: wrap; align-items: flex-end; justify-content: space-between; gap: 12px; }
.head.bare { display: contents; }
/* The file manager window, after Parrot OS's: KDE's Dolphin with the Echo theme */
.dolphin { flex: 1 1 0; min-height: 360px; display: flex; flex-direction: column; overflow: hidden; }
.titlebar { flex: none; padding: 7px 16px; background: var(--bar); text-align: center; font-size: 13px; font-weight: 600; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.bar { flex: none; display: flex; flex-wrap: wrap; align-items: center; gap: 4px; padding: 2px 8px 6px; background: var(--bar); border-bottom: 1px solid var(--line); }
.group { display: flex; margin: 0 6px; padding: 0 6px; border: solid var(--line); border-width: 0 1px; }
.tool { width: 36px; height: 36px; flex: none; display: inline-flex; align-items: center; justify-content: center; border: 1px solid transparent; border-radius: 5px; background: transparent; color: var(--text); cursor: pointer; }
.tool:hover:not(:disabled) { border-color: var(--accent); }
.tool:disabled { opacity: .4; cursor: default; }
.tool.on { background: var(--accent-soft); border-color: var(--accent); }
.crumbs { flex: 1 1 220px; min-width: 0; min-height: 36px; padding: 0 6px; display: flex; flex-wrap: wrap; align-items: center; gap: 2px; background: var(--surface); border: 1px solid var(--line2); border-radius: 5px; font-size: 13px; }
.crumb { padding: 4px 6px; border-radius: 4px; color: var(--text); text-decoration: none; overflow-wrap: anywhere; }
a.crumb:hover { background: var(--accent-soft); }
.crumb[aria-current="page"] { font-weight: 600; }
.filter { flex: none; display: flex; align-items: center; gap: 10px; padding: 6px 12px; background: var(--bar); border-bottom: 1px solid var(--line); font-size: 13px; }
.filter .field { flex: 1; min-width: 0; min-height: 36px; }
.panes { flex: 1; min-height: 0; display: flex; }
.side { flex: none; width: 220px; overflow: auto; padding: 4px 6px 10px; border-right: 1px solid var(--line); background: var(--bar); }
.side h2 { padding: 12px 8px 4px; }
.place { display: flex; align-items: center; gap: 9px; min-height: 32px; padding: 1px 8px; border: 1px solid transparent; border-radius: 5px; color: var(--text); text-decoration: none; font-size: 13px; }
.place:hover { background: var(--hover); }
.place.on { background: var(--accent-soft); border-color: var(--accent); }
.use { display: block; height: 3px; margin-top: 2px; background: var(--line); }
.use span { display: block; height: 100%; }
.tree { margin: 0; padding: 0; }
.pc { padding: 18px 22px; }
.pc h2 { margin: 0 0 8px; font-size: 13px; }
.pcs + h2 { margin-top: 20px; }
.pcs { display: grid; grid-template-columns: repeat(auto-fill, minmax(180px, 1fr)); gap: 4px; }
.pcs.wide { grid-template-columns: repeat(auto-fill, minmax(250px, 1fr)); }
.pcs a { display: flex; align-items: center; gap: 12px; padding: 10px; border-radius: 4px; color: var(--text); text-decoration: none; font-size: 13px; }
.pcs a:hover { background: var(--hover); }
.pcs a > span { flex: 1; min-width: 0; }
.pcs .cap { display: block; height: 12px; margin: 4px 0; background: var(--line); }
.pcs .cap > span { display: block; height: 100%; }
.main { flex: 1; min-width: 0; overflow: auto; background: var(--surface); }
.icons { margin: 0; padding: 12px; list-style: none; display: grid; grid-template-columns: repeat(auto-fill, minmax(116px, 1fr)); gap: 4px; align-items: start; }
.icons.compact { grid-template-columns: repeat(auto-fill, minmax(220px, 1fr)); gap: 1px 8px; }
.cell { position: relative; min-width: 0; }
.faint { opacity: .6; }
.item { width: 100%; padding: 8px 6px; display: flex; flex-direction: column; align-items: center; gap: 2px; border: 1px solid transparent; border-radius: 5px; background: transparent; color: var(--text); text-decoration: none; text-align: center; font-size: 13px; cursor: default; user-select: none; }
.compact .item { flex-direction: row; gap: 8px; min-height: 34px; padding: 3px 36px 3px 6px; text-align: left; }
.cell:hover .item { background: var(--hover); color: var(--text); }
.cell.sel .item { background: var(--accent-soft); border-color: var(--accent); }
.pic { position: relative; display: inline-flex; flex: none; }
.fname { max-width: 100%; min-width: 0; display: -webkit-box; -webkit-box-orient: vertical; -webkit-line-clamp: 3; line-clamp: 3; overflow: hidden; overflow-wrap: anywhere; line-height: 1.3; }
.compact .fname { -webkit-line-clamp: 1; line-clamp: 1; word-break: break-all; }
.lnk { position: absolute; left: 0; bottom: 0; display: inline-flex; padding: 2px; border-radius: 3px; background: var(--bar); color: var(--text); }
.more { width: 32px; height: 32px; display: inline-flex; align-items: center; justify-content: center; border: 0; border-radius: 5px; background: transparent; color: var(--text); cursor: pointer; opacity: 0; }
.cell .more { position: absolute; top: 1px; right: 1px; }
.cell:hover .more, .cell.sel .more, tr:hover .more, tr.sel .more, .more:focus-visible { opacity: 1; }
.more:hover { background: var(--accent-soft); }
@media (hover: none) { .more { opacity: 1; } .item { min-height: 44px; } }
.details { min-width: 520px; font-size: 13px; }
.details thead th { position: sticky; top: 0; z-index: 1; padding: 0; background: var(--bar); border-right: 1px solid var(--line); text-align: left; }
.details thead button { width: 100%; min-height: 32px; padding: 0 12px; display: flex; align-items: center; gap: 6px; border: 0; background: transparent; font: 500 13px Inter, sans-serif; cursor: pointer; }
.details tbody th, .details tbody td { padding: 0 12px; height: 36px; border-bottom: 0; font-weight: 400; text-align: left; }
.details tbody tr { cursor: default; user-select: none; }
.details tbody tr:nth-child(even) > * { background: color-mix(in srgb, var(--surface), var(--bg) 45%); }
.details tbody tr:hover > * { background: var(--hover); }
.details tbody tr.sel > * { background: var(--accent-soft); }
.details .size { width: 120px; white-space: nowrap; }
.details td.size { text-align: right; font-variant-numeric: tabular-nums; }
.details .mtime { width: 210px; white-space: nowrap; }
.details .act { width: 48px; padding: 0 4px; border-right: 0; }
.details tbody th.name { padding-left: 4px; }
.name > div { display: flex; align-items: center; gap: 7px; min-width: 0; }
.name a, .plain { padding: 0; border: 0; background: transparent; color: var(--text); font: inherit; text-align: left; text-decoration: none; overflow-wrap: anywhere; cursor: default; }
.tw { flex: none; width: 24px; height: 32px; display: inline-flex; align-items: center; justify-content: center; padding: 0; border: 0; background: transparent; color: var(--muted); cursor: pointer; }
.menu { position: fixed; z-index: 20; min-width: 190px; max-width: min(300px, calc(100vw - 16px)); padding: 6px; background: var(--raised); border-color: var(--line2); box-shadow: 0 8px 24px rgb(0 0 0 / .35); }
.menu .mname { padding: 4px 10px 6px; font-size: 12px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.menu a, .menu button { width: 100%; min-height: 40px; padding: 0 10px; display: flex; align-items: center; gap: 10px; border: 0; border-radius: 4px; background: transparent; color: var(--text); font-size: 14px; text-decoration: none; text-align: left; cursor: pointer; }
.menu a:hover, .menu button:hover, .menu a:focus-visible, .menu button:focus-visible { background: var(--accent-soft); outline: none; }
.menu .danger { color: var(--danger); }
@media (max-width: 899px) { .side { width: 176px; } }
@media (max-width: 639px) { .panes { flex-direction: column; } .side { width: auto; max-height: 260px; border-right: 0; border-bottom: 1px solid var(--line); } }
@media (max-width: 700px) { .dolphin { flex: none; } .details .mtime { display: none; } .details { min-width: 0; } }
.empty { padding: 40px; display: flex; flex-direction: column; gap: 10px; align-items: flex-start; }
.form { padding: 16px 20px; display: flex; flex-wrap: wrap; align-items: flex-end; justify-content: space-between; gap: 16px; overflow-wrap: anywhere; }
.up { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; padding: 10px 20px; border-bottom: 1px solid var(--line); }
.up:last-child { border-bottom: 0; }
.ell { overflow-wrap: anywhere; }
progress { width: 100%; height: 6px; accent-color: var(--accent); }
.drop.dragging { outline: 2px dashed var(--accent); outline-offset: -2px; }
.msg { margin: 0; padding: 32px 20px; text-align: center; }
.foot { background: var(--bar); display: flex; flex-wrap: wrap; justify-content: space-between; gap: 12px; padding: 6px 14px; font-size: 12px; border-top: 1px solid var(--line); }
</style>

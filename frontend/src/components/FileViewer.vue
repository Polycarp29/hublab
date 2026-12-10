<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import FileGlyph from './FileGlyph.vue'
import LhButton from './LhButton.vue'
import LhIcon from './LhIcon.vue'
import { api, ApiError, fileUrl, uploadFile, viewUrl } from '@/api/client'
import { fmtSize } from '@/api/format'
import type { FileEntry } from '@/api/types'

// Shows one file in a window of its own; text can be changed and saved.
const props = defineProps<{ server: string; file: { path: string; e: FileEntry }; hasPrev: boolean; hasNext: boolean }>()
const emit = defineEmits<{ close: []; step: [by: number]; saved: [] }>()

const MAX_TEXT = 1 << 20
const MAX_DOC = 20 << 20
const MAX_ROWS = 1000
const MAX_COLS = 60

type Kind = 'image' | 'audio' | 'video' | 'pdf' | 'docx' | 'xlsx' | 'text' | 'none'
const exts: [Kind, string][] = [
  ['image', 'png jpg jpeg gif webp svg bmp ico avif'],
  ['audio', 'mp3 flac wav ogg opus m4a aac'],
  ['video', 'mp4 m4v webm mkv mov ogv'],
  ['pdf', 'pdf'], ['docx', 'docx'], ['xlsx', 'xlsx'],
  ['none', 'zip tar gz tgz bz2 xz 7z rar zst deb rpm apk snap jar iso img qcow2 vdi vmdk exe bin so dll o class pyc doc xls ppt pptx odt ods odp heic tiff ttf otf woff woff2 sqlite db'],
]
function kindOf(name: string): Kind {
  const ext = name.includes('.') ? name.split('.').pop()!.toLowerCase() : ''
  return exts.find(([, list]) => list.split(' ').includes(ext))?.[0] ?? 'text'
}

const el = ref<HTMLDialogElement | null>(null)
const kind = ref<Kind>('none')
const state = ref<'loading' | 'ready' | 'error'>('loading')
const note = ref('') // why it can't be shown, or a remark under it
const name = computed(() => props.file.e.name)
const src = computed(() => viewUrl(props.server, props.file.path))
let stop: AbortController | null = null
let seq = 0

// ---- text ----

const text = ref('')
const original = ref('')
const editable = ref(false)
const saving = ref(false)
const saveError = ref('')
const conflict = ref(false)
let crlf = false
let opened = { size: 0, mtime: 0 } // to notice if someone else changes the file
const dirty = computed(() => kind.value === 'text' && text.value !== original.value)

/** Up to max bytes of the file, and whether there was more. */
async function read(max: number): Promise<{ bytes: Uint8Array<ArrayBuffer>; more: boolean }> {
  stop = new AbortController()
  const ctl = stop
  let res = await fetch(src.value, { credentials: 'same-origin', signal: ctl.signal, headers: { Range: `bytes=0-${max}` } })
  // It claims to be empty. Some, such as those in /proc, aren't.
  if (res.status === 416) res = await fetch(src.value, { credentials: 'same-origin', signal: ctl.signal })
  if (!res.ok) {
    const body = await res.json().catch(() => null) as { error?: string } | null
    throw new ApiError(res.status, body?.error ?? 'Could not open the file')
  }
  const reader = res.body!.getReader()
  const chunks: Uint8Array[] = []
  let n = 0
  for (;;) {
    const { done, value } = await reader.read()
    if (done) break
    chunks.push(value)
    n += value.length
    if (n > max) { ctl.abort(); break }
  }
  const all = new Uint8Array(n)
  let at = 0
  for (const c of chunks) { all.set(c, at); at += c.length }
  return { bytes: all.slice(0, max), more: n > max }
}

// ---- documents ----

const html = ref('')
const sheets = ref<{ name: string; rows: string[][]; cut: boolean }[]>([])
const sheet = ref(0)

const pageStyle = '::-webkit-scrollbar{width:12px;height:12px}::-webkit-scrollbar-thumb{border:3px solid transparent;border-radius:6px;background:#2ECC71 content-box}body{font:16px/1.6 system-ui,sans-serif;max-width:760px;margin:0 auto;padding:40px 32px;background:#fff;color:#1a1a1a;overflow-wrap:anywhere}img{max-width:100%;height:auto}table{border-collapse:collapse}td,th{border:1px solid #bbb;padding:4px 8px;vertical-align:top}'

function cell(v: unknown): string {
  if (v == null) return ''
  if (v instanceof Date) return v.toISOString().replace('T00:00:00.000Z', '').replace('T', ' ').replace('.000Z', '')
  return String(v)
}

async function load() {
  const mine = ++seq
  stop?.abort()
  kind.value = kindOf(name.value)
  state.value = 'loading'
  note.value = saveError.value = html.value = text.value = original.value = ''
  editable.value = conflict.value = false
  sheets.value = []
  sheet.value = 0
  const k = kind.value
  if (k === 'none') { state.value = 'error'; note.value = "This kind of file can't be shown here."; return }
  if (k === 'pdf') { state.value = 'ready'; return }
  if (k === 'image' || k === 'audio' || k === 'video') return // they report for themselves
  try {
    if (k === 'text') return await loadText(mine)
    const { bytes, more } = await read(MAX_DOC)
    if (mine !== seq) return
    if (more) throw new Error(`Documents over ${fmtSize(MAX_DOC)} are too big to show here.`)
    if (k === 'docx') {
      const mammoth = (await import('mammoth')).default
      const out = await mammoth.convertToHtml({ arrayBuffer: bytes.buffer })
      if (mine !== seq) return
      html.value = `<!doctype html><meta charset="utf-8"><style>${pageStyle}</style>${out.value || '<p>This document is empty.</p>'}`
      note.value = 'Shown simply: the page layout can differ from Word.'
    } else {
      const readXlsx = (await import('read-excel-file/universal-single-thread')).default
      const all = await readXlsx(bytes.buffer)
      if (mine !== seq) return
      sheets.value = all.map((s) => ({
        name: s.sheet,
        cut: s.data.length > MAX_ROWS || s.data.some((r) => r.length > MAX_COLS),
        rows: s.data.slice(0, MAX_ROWS).map((r) => r.slice(0, MAX_COLS).map(cell)),
      }))
    }
    state.value = 'ready'
  } catch (e) {
    if (mine !== seq) return
    state.value = 'error'
    note.value = e instanceof ApiError || (e instanceof Error && e.message.startsWith('Documents over')) ? e.message : "This file couldn't be read. It may be damaged or protected by a password."
  }
}

async function loadText(mine: number) {
  const now = await entryNow() // the listing on screen may be older than the file
  if (mine !== seq) return
  opened = { size: now?.size ?? props.file.e.size, mtime: now?.mtime ?? props.file.e.mtime }
  const { bytes, more } = await read(MAX_TEXT)
  if (mine !== seq) return
  if (bytes.includes(0)) {
    kind.value = 'none'
    state.value = 'error'
    note.value = "This isn't a text file, so it can't be shown here."
    return
  }
  let body: string
  let exact = true
  try {
    body = new TextDecoder('utf-8', { fatal: true, ignoreBOM: true }).decode(bytes)
  } catch {
    body = new TextDecoder('utf-8').decode(bytes)
    exact = false
  }
  // The editor only knows \n: remember what the file uses, so saving doesn't change it.
  const crs = body.split('\r').length - 1, pairs = body.split('\r\n').length - 1, lfs = body.split('\n').length - 1
  crlf = pairs > 0
  const uniform = crs === pairs && (pairs === 0 || pairs === lfs)
  body = body.replace(/\r\n?/g, '\n')
  text.value = original.value = body
  editable.value = exact && uniform && !more
  if (more) note.value = `Showing the first ${fmtSize(MAX_TEXT)}. Download it to see the rest.`
  else if (!editable.value) note.value = "Read-only: saving could damage this file's unusual characters or line endings."
  state.value = 'ready'
}

async function entryNow(): Promise<FileEntry | undefined> {
  const dir = props.file.path.slice(0, props.file.path.lastIndexOf('/')) || '/'
  return (await api.files(props.server, dir)).entries.find((e) => e.name === name.value)
}

async function save(anyway = false) {
  if (!editable.value || saving.value || (!dirty.value && !anyway)) return
  saving.value = true
  saveError.value = ''
  const sent = text.value
  try {
    const now = await entryNow()
    if (!anyway && (!now || now.mtime !== opened.mtime || now.size !== opened.size)) {
      conflict.value = true
      return
    }
    conflict.value = false
    const blob = new File([crlf ? sent.replace(/\n/g, '\r\n') : sent], name.value)
    await uploadFile(props.server, props.file.path, blob, true, () => {}).done
    original.value = sent
    const after = await entryNow().catch(() => undefined)
    if (after) opened = { size: after.size, mtime: after.mtime }
    emit('saved')
  } catch (e) {
    saveError.value = e instanceof Error ? e.message : 'Could not save'
  } finally {
    saving.value = false
  }
}

// ---- closing and moving on ----

const asking = ref<null | (() => void)>(null) // what to do once unsaved changes are settled
function leave(then: () => void) {
  if (saving.value) return
  if (dirty.value) asking.value = then
  else then()
}
const close = () => leave(() => emit('close'))
const step = (by: number) => leave(() => emit('step', by))
function discard() {
  const then = asking.value
  asking.value = null
  original.value = text.value
  then?.()
}
function keys(ev: KeyboardEvent) {
  if ((ev.ctrlKey || ev.metaKey) && ev.key.toLowerCase() === 's') { ev.preventDefault(); void save(); return }
  if (kind.value !== 'image' && kind.value !== 'none') return
  if (ev.key === 'ArrowLeft' && props.hasPrev) step(-1)
  if (ev.key === 'ArrowRight' && props.hasNext) step(1)
}
const failed = (what: string) => { state.value = 'error'; note.value = `Your browser can't ${what} this file.` }

const warn = (ev: BeforeUnloadEvent) => { if (dirty.value) ev.preventDefault() }
onMounted(() => {
  el.value?.showModal()
  window.addEventListener('beforeunload', warn)
})
onBeforeUnmount(() => {
  seq++
  stop?.abort()
  window.removeEventListener('beforeunload', warn)
})
watch(() => props.file.path, () => { void load(); void nextTick(() => el.value?.focus()) }, { immediate: true })
defineExpose({ dirty })
</script>

<template>
  <dialog ref="el" class="win" tabindex="-1" :aria-label="name" @cancel.prevent="close" @keydown="keys">
    <header class="top">
      <FileGlyph :name="name" :size="22" />
      <h2 :title="file.path">{{ dirty ? '• ' : '' }}{{ name }}</h2>
      <span class="muted size">{{ fmtSize(file.e.size) }}</span>
      <div class="acts">
        <LhButton v-if="editable" size="sm" variant="primary" :disabled="!dirty || saving" @click="save()">{{ saving ? 'Saving…' : 'Save' }}</LhButton>
        <a class="btn btn-sm" :href="fileUrl(server, file.path)" :download="name"><LhIcon name="download" :size="15" />Download</a>
        <button type="button" class="ib" :disabled="!hasPrev" aria-label="Previous file" title="Previous file" @click="step(-1)"><LhIcon name="chev" /></button>
        <button type="button" class="ib" :disabled="!hasNext" aria-label="Next file" title="Next file" @click="step(1)"><LhIcon name="chevr" /></button>
        <button type="button" class="ib" aria-label="Close" title="Close" @click="close"><LhIcon name="x" /></button>
      </div>
    </header>

    <div v-if="asking" class="strip" role="alertdialog" aria-label="Unsaved changes">
      <span>Your changes to <b>{{ name }}</b> aren't saved.</span>
      <LhButton size="sm" @click="asking = null">Keep editing</LhButton>
      <LhButton size="sm" variant="danger" @click="discard">Discard changes</LhButton>
    </div>
    <div v-if="conflict" class="strip" role="alertdialog" aria-label="File changed">
      <span>This file was changed or removed on {{ server }} while you had it open. Saving now replaces that version.</span>
      <LhButton size="sm" @click="conflict = false">Don't save</LhButton>
      <LhButton size="sm" variant="danger" @click="save(true)">Save mine anyway</LhButton>
    </div>
    <p v-if="saveError" class="err strip" role="alert">Not saved: {{ saveError }}</p>

    <div class="body" :class="kind">
      <p v-if="state === 'loading' && kind !== 'audio' && kind !== 'video'" class="muted msg" role="status">Opening…</p>

      <div v-if="state === 'error'" class="msg">
        <FileGlyph :name="name" :size="96" />
        <p role="alert">{{ note }}</p>
        <a class="btn btn-p" :href="fileUrl(server, file.path)" :download="name"><LhIcon name="download" :size="16" />Download it</a>
      </div>
      <img v-else-if="kind === 'image'" v-show="state === 'ready'" :key="src" :src="src" :alt="name" @load="state = 'ready'" @error="failed('show')">
      <video v-else-if="kind === 'video'" :key="src" :src="src" controls autoplay playsinline @error="failed('play')" />
      <audio v-else-if="kind === 'audio'" :key="src" :src="src" controls autoplay @error="failed('play')" />
      <iframe v-else-if="kind === 'pdf'" :key="src" :src="src" :title="name" />
      <!-- sandbox: whatever is inside a document, it can run nothing -->
      <iframe v-else-if="kind === 'docx' && state === 'ready'" sandbox="" :srcdoc="html" :title="name" />
      <template v-else-if="kind === 'xlsx' && state === 'ready'">
        <div v-if="sheets.length > 1" class="tabs" role="group" aria-label="Sheets">
          <button v-for="(s, i) in sheets" :key="i" type="button" class="btn btn-sm" :aria-pressed="sheet === i" :class="{ on: sheet === i }" @click="sheet = i">{{ s.name }}</button>
        </div>
        <div class="grid">
          <table v-if="sheets[sheet]?.rows.length"><tbody><tr v-for="(r, i) in sheets[sheet]!.rows" :key="i"><th scope="row">{{ i + 1 }}</th><td v-for="(c, j) in r" :key="j">{{ c }}</td></tr></tbody></table>
          <p v-else class="muted msg">This sheet is empty.</p>
        </div>
      </template>
      <textarea v-else-if="kind === 'text' && state === 'ready'" v-model="text" class="mono" :readonly="!editable" :aria-label="`Contents of ${name}`" spellcheck="false" autocomplete="off" autocapitalize="off" wrap="off" />
    </div>

    <p v-if="state === 'ready' && (note || sheets[sheet]?.cut)" class="muted remark">{{ note || `Showing the first ${MAX_ROWS} rows and ${MAX_COLS} columns.` }}</p>
    <p v-else-if="kind === 'pdf' && state === 'ready'" class="muted remark">Can't see it? <a :href="src" target="_blank" rel="noopener">Open it in a new tab</a></p>
  </dialog>
</template>

<style scoped>
.win { width: min(1200px, calc(100vw - 32px)); height: calc(100dvh - 32px); max-width: none; max-height: none; padding: 0; border: 1px solid var(--line2); border-radius: 8px; background: var(--surface); color: var(--text); overflow: hidden; }
.win[open] { display: flex; flex-direction: column; }
.win:focus { outline: none; }
.win::backdrop { background: rgb(0 0 0 / .6); }
.top { flex: none; display: flex; flex-wrap: wrap; align-items: center; gap: 4px 10px; padding: 6px 8px 6px 14px; background: var(--bar); border-bottom: 1px solid var(--line); }
h2 { flex: 1 1 140px; min-width: 0; font-size: 14px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.size { font-size: 12px; }
.acts { display: flex; flex-wrap: wrap; align-items: center; gap: 4px; }
.ib { width: 38px; height: 38px; display: inline-flex; align-items: center; justify-content: center; border: 0; border-radius: 6px; background: transparent; cursor: pointer; }
.ib:hover:not(:disabled) { background: var(--hover); }
.ib:disabled { opacity: .35; cursor: default; }
.strip { flex: none; margin: 0; padding: 8px 14px; display: flex; flex-wrap: wrap; align-items: center; gap: 8px; background: var(--warn-soft); border-bottom: 1px solid var(--line); font-size: 13px; overflow-wrap: anywhere; }
.strip span { flex: 1 1 240px; }
.body { flex: 1; min-height: 0; display: flex; flex-direction: column; }
.body.image, .body.video { background: #000; align-items: center; justify-content: center; }
.body.audio { align-items: center; justify-content: center; padding: 24px; }
.body img { max-width: 100%; max-height: 100%; object-fit: contain; }
.body video { width: 100%; height: 100%; }
.body audio { width: min(100%, 520px); }
.body iframe { flex: 1; width: 100%; border: 0; background: #fff; }
.body textarea { flex: 1; width: 100%; padding: 14px 16px; border: 0; resize: none; background: #000; color: #D4D4D8; font-size: 13px; line-height: 1.55; tab-size: 4; }
.body textarea:focus { outline: none; box-shadow: inset 0 0 0 1px var(--accent); }
.msg { margin: auto; padding: 24px; display: flex; flex-direction: column; align-items: center; gap: 14px; text-align: center; color: var(--text); background: var(--surface); border-radius: 8px; }
.msg p { margin: 0; }
.tabs { flex: none; display: flex; flex-wrap: wrap; gap: 4px; padding: 6px 10px; border-bottom: 1px solid var(--line); }
.tabs .on { border-color: var(--accent); background: var(--accent-soft); }
.grid { flex: 1; min-height: 0; overflow: auto; }
.grid table { border-collapse: separate; border-spacing: 0; font-size: 13px; }
.grid td, .grid th { padding: 5px 10px; border: solid var(--line); border-width: 0 1px 1px 0; max-width: 420px; white-space: pre-wrap; overflow-wrap: anywhere; vertical-align: top; }
.grid th { position: sticky; left: 0; background: var(--bar); color: var(--muted); font-weight: 400; text-align: right; }
.remark { flex: none; margin: 0; padding: 6px 14px; font-size: 12px; border-top: 1px solid var(--line); }
@media (max-width: 700px) { .win { width: 100vw; height: 100dvh; border: 0; border-radius: 0; } }
</style>

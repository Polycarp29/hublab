<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { RouterLink } from 'vue-router'
import ControlNote from '@/components/ControlNote.vue'
import FileGlyph from '@/components/FileGlyph.vue'
import LhButton from '@/components/LhButton.vue'
import LhIcon from '@/components/LhIcon.vue'
import LhModal from '@/components/LhModal.vue'
import LhPrompt from '@/components/LhPrompt.vue'
import { api } from '@/api/client'
import { fmtBytes, memPct } from '@/api/format'
import { useServersStore } from '@/stores/servers'
import type { Leftover, Storage, Usage } from '@/api/types'

const props = defineProps<{ name: string }>()
const store = useServersStore()
onBeforeUnmount(store.startPolling())
const hasFiles = computed(() => !!store.list.find((s) => s.name === props.name)?.caps.includes('files'))

// ---- what can be cleared ----

const report = ref<Storage | null>(null)
const error = ref('')
let timer: ReturnType<typeof setTimeout> | null = null
let alive = true
async function load(again = false) {
  const name = props.name
  if (timer) clearTimeout(timer)
  try {
    const r = await api.storage(name, again)
    if (name !== props.name || !alive) return
    report.value = r
    error.value = ''
    if (!r.clearing) next()
  } catch (e) {
    if (name !== props.name || !alive) return
    error.value = e instanceof Error ? e.message : 'Could not look at the storage'
  }
  if (alive) timer = setTimeout(load, report.value?.busy || report.value?.clearing ? 1500 : 10000)
}
const items = computed(() => report.value?.items ?? [])
const easy = computed(() => items.value.filter((i) => !i.locked && !i.personal)) // loses nothing that can't be made again
const easyTotal = computed(() => easy.value.reduce((a, i) => a + i.size, 0))

const asking = ref<Leftover[] | null>(null)
const queue = ref<Leftover[]>([])
const waiting = (i: Leftover) => queue.value.some((q) => q.id === i.id)
function start() {
  queue.value = asking.value ?? []
  asking.value = null
  next()
}
let starting = false
async function next() {
  const i = queue.value[0]
  if (!i || starting) return
  starting = true
  queue.value = queue.value.slice(1)
  try {
    await api.clearStorage(props.name, i)
  } catch (e) {
    error.value = `${i.label}: ${e instanceof Error ? e.message : 'could not clear it'}`
  } finally {
    starting = false
    void load()
  }
}

// ---- what takes the space ----

const path = ref('')
const usage = ref<Usage | null>(null)
const useError = ref('')
let useTimer: ReturnType<typeof setTimeout> | null = null
async function look(to: string, again = false) {
  const name = props.name
  if (useTimer) clearTimeout(useTimer)
  if (path.value !== to || again) usage.value = null
  path.value = to
  useError.value = ''
  try {
    const u = await api.usage(name, to, again)
    if (name !== props.name || path.value !== to || !alive) return
    usage.value = u
    if (!u.ready) useTimer = setTimeout(() => look(to), 1000)
  } catch (e) {
    if (name === props.name && path.value === to) useError.value = e instanceof Error ? e.message : 'Could not look in there'
  }
}
const join = (n: string) => path.value === '/' ? `/${n}` : `${path.value}/${n}`
const parentOf = (p: string) => p.slice(0, p.lastIndexOf('/')) || '/'
const base = (p: string) => p.slice(p.lastIndexOf('/') + 1)
const crumbs = computed(() => {
  const parts = path.value.split('/').filter(Boolean)
  return [{ label: '/', path: '/' }, ...parts.map((x, i) => ({ label: x, path: '/' + parts.slice(0, i + 1).join('/') }))]
})
const inFiles = (p: string) => `/files/${encodeURIComponent(props.name)}?path=${encodeURIComponent(p)}`

// ---- deleting a big file ----

const deleting = ref<{ name: string; size: number } | null>(null)
const busy = ref(false)
const delError = ref('')
async function remove() {
  const f = deleting.value
  if (!f || busy.value) return
  busy.value = true
  delError.value = ''
  try {
    await api.deleteFile(props.name, f.name)
    deleting.value = null
    void look(path.value, true)
    void load()
  } catch (e) {
    delError.value = e instanceof Error ? e.message : 'Could not delete it'
  } finally {
    busy.value = false
  }
}

watch(() => props.name, () => {
  report.value = usage.value = asking.value = deleting.value = null
  queue.value = []
  path.value = error.value = useError.value = ''
  void load()
}, { immediate: true })
onBeforeUnmount(() => {
  alive = false
  if (timer) clearTimeout(timer)
  if (useTimer) clearTimeout(useTimer)
})
</script>

<template>
  <nav aria-label="Breadcrumb" class="crumbs">
    <RouterLink to="/">Overview</RouterLink><LhIcon name="chevr" :size="14" />
    <RouterLink :to="`/servers/${encodeURIComponent(name)}`">{{ name }}</RouterLink><LhIcon name="chevr" :size="14" /><span aria-current="page">Storage</span>
  </nav>
  <LhPrompt :path="`~/servers/${name}/storage`">Storage</LhPrompt>

  <p v-if="error" class="err" role="alert" style="margin: 0">{{ error }}</p>

  <section v-if="report" class="card" aria-label="Disks">
    <div class="disks">
      <div v-for="d in report.disks" :key="d.path">
        <div class="row"><span><b class="mono">{{ d.path }}</b> <span class="muted">{{ fmtBytes(d.used) }} of {{ fmtBytes(d.total) }}</span></span><b class="mono" :style="{ color: (memPct(d.used, d.total) ?? 0) >= 90 ? 'var(--warn)' : undefined }">{{ fmtBytes(d.total - d.used) }} free</b></div>
        <div class="meter"><span :style="{ width: (memPct(d.used, d.total) ?? 0) + '%', background: (memPct(d.used, d.total) ?? 0) >= 90 ? 'var(--warn)' : 'var(--s1)' }" /></div>
      </div>
    </div>
  </section>

  <section v-if="report || !error" class="card" aria-label="Clean up">
    <div class="bar-title" style="padding: 6px 8px 6px 16px">
      <h2 style="font: inherit">Clean up</h2>
      <div style="display: flex; gap: 8px; align-items: center">
        <span v-if="report?.busy && report.ready" class="muted" style="font-weight: 400">Looking again…</span>
        <LhButton v-if="easy.length > 1 && !report?.clearing && !queue.length" size="sm" variant="primary" @click="asking = easy">Clear all that's safe · {{ fmtBytes(easyTotal) }}</LhButton>
        <LhButton v-else size="sm" icon="sync" :disabled="!report || report.busy || !!report.clearing" @click="load(true)">Look again</LhButton>
      </div>
    </div>
    <p v-if="report?.note" class="said" role="status" :style="{ color: report.failed ? 'var(--warn)' : 'var(--ok)' }">{{ report.note }}</p>
    <p v-if="!report?.ready" class="muted msg">Looking for things to clear. This can take a minute…</p>
    <p v-else-if="!items.length" class="muted msg">There is nothing worth clearing. See below what takes the space.</p>
    <ul v-else class="items">
      <li v-for="i in items" :key="i.id">
        <div class="what"><b>{{ i.label }}</b><span class="muted">{{ i.what }}</span></div>
        <span class="mono size">{{ fmtBytes(i.size) }}</span>
        <span class="do">
          <span v-if="report.clearing === i.id" class="muted" role="status">Clearing…</span>
          <span v-else-if="waiting(i)" class="muted">Waiting…</span>
          <span v-else-if="i.locked" class="muted lock" title="Needs full control of this server"><LhIcon name="lock" :size="14" /> Locked</span>
          <LhButton v-else size="sm" :variant="i.personal ? 'danger' : 'secondary'" :disabled="!!report.clearing" :aria-label="`Clear ${i.label}`" @click="asking = [i]">Clear</LhButton>
        </span>
      </li>
    </ul>
  </section>
  <ControlNote v-if="report && items.some((i) => i.locked)" :control="report.control" :server="name" />

  <section v-if="report" class="card" aria-label="What takes the space">
    <div class="bar-title" style="padding: 6px 8px 6px 16px">
      <h2 style="font: inherit">What takes the space</h2>
      <div style="display: flex; gap: 8px">
        <LhButton v-if="path" size="sm" icon="sync" :disabled="!usage?.ready" @click="look(path, true)">Look again</LhButton>
        <LhButton v-if="path && hasFiles" size="sm" icon="folder" :to="inFiles(path)">Open in Files</LhButton>
      </div>
    </div>
    <div v-if="!path" class="msg start">
      <p class="muted">See which folders and files are largest.</p>
      <div style="display: flex; flex-wrap: wrap; justify-content: center; gap: 8px"><LhButton variant="primary" @click="look(report.home)">Look in the home folder</LhButton><LhButton @click="look('/')">Look at everything</LhButton></div>
    </div>
    <template v-else>
      <nav class="path" aria-label="Folder">
        <template v-for="(c, i) in crumbs" :key="c.path"><LhIcon v-if="i" name="chevr" :size="12" class="muted" /><button type="button" :aria-current="i === crumbs.length - 1 ? 'true' : undefined" @click="look(c.path)">{{ c.label }}</button></template>
        <span v-if="usage?.ready" class="muted mono total">{{ fmtBytes(usage.total) }}</span>
      </nav>
      <p v-if="useError" class="err msg" role="alert">{{ useError }}</p>
      <p v-else-if="!usage?.ready" class="muted msg" role="status">Adding up sizes… {{ usage?.seen ? `${usage.seen.toLocaleString()} files so far` : '' }}</p>
      <template v-else>
        <p v-if="usage.partial" class="said" style="color: var(--warn)">This folder is so big that only part of it was counted.</p>
        <ul class="tree">
          <li v-for="e in usage.entries" :key="e.name">
            <component :is="e.dir ? 'button' : 'div'" :type="e.dir ? 'button' : undefined" class="line" @click="e.dir && look(join(e.name))">
              <FileGlyph :dir="e.dir" :name="e.name" :size="22" /><span class="name">{{ e.name }}</span>
              <span class="share"><span :style="{ width: Math.max(1, e.size / (usage.total || 1) * 100) + '%' }" /></span>
              <span class="mono size">{{ fmtBytes(e.size) }}</span>
            </component>
          </li>
        </ul>
        <template v-if="usage.big.length">
          <h3>Largest files in here</h3>
          <ul class="items">
            <li v-for="f in usage.big" :key="f.name">
              <div class="what"><b style="overflow-wrap: anywhere">{{ base(f.name) }}</b><span class="muted mono" style="font-size: 12px">{{ parentOf(f.name) }}</span></div>
              <span class="mono size">{{ fmtBytes(f.size) }}</span>
              <span v-if="hasFiles" class="do"><LhButton size="sm" :to="inFiles(parentOf(f.name))" :aria-label="`Open the folder of ${base(f.name)}`">Folder</LhButton><LhButton size="sm" variant="danger" :aria-label="`Delete ${base(f.name)}`" @click="deleting = f; delError = ''">Delete</LhButton></span>
            </li>
          </ul>
        </template>
      </template>
    </template>
  </section>

  <LhModal v-if="asking" :title="asking.length > 1 ? `Clear ${fmtBytes(easyTotal)}?` : `Clear ${asking[0]!.label}?`" wide @close="asking = null">
    <p style="margin: 0">On <b>{{ name }}</b>. {{ asking.length > 1 ? 'All of this can be made or downloaded again:' : asking[0]!.what }}</p>
    <ul v-if="asking.length > 1" class="list"><li v-for="i in asking" :key="i.id">{{ i.label }} <span class="muted mono">{{ fmtBytes(i.size) }}</span></li></ul>
    <p v-if="asking.length > 1" class="muted" style="margin: 0; font-size: 13px">Close browsers and let builds finish first. Things may be a little slower until they have made what they need again.</p>
    <div class="btns"><LhButton autofocus @click="asking = null">Cancel</LhButton><LhButton variant="danger" @click="start">Clear</LhButton></div>
  </LhModal>
  <LhModal v-if="deleting" title="Delete this file?" :busy="busy" @close="deleting = null">
    <p style="margin: 0"><b>{{ base(deleting.name) }}</b> ({{ fmtBytes(deleting.size) }}) will be permanently deleted from <b>{{ name }}</b>. This can't be undone.</p>
    <p class="mono muted" style="margin: 0; font-size: 12px">{{ deleting.name }}</p>
    <p v-if="delError" class="err" role="alert" style="margin: 0">{{ delError }}</p>
    <div class="btns"><LhButton autofocus :disabled="busy" @click="deleting = null">Cancel</LhButton><LhButton variant="danger" :disabled="busy" @click="remove">{{ busy ? 'Deleting…' : 'Delete file' }}</LhButton></div>
  </LhModal>
</template>

<style scoped>
.crumbs { display: flex; flex-wrap: wrap; align-items: center; gap: 6px; color: var(--muted); }
.crumbs a { color: var(--muted); text-decoration: none; }
.crumbs a:hover { color: var(--text); }
.crumbs span { color: var(--text); font-weight: 500; }
.disks { padding: 16px; display: flex; flex-direction: column; gap: 14px; }
.row { display: flex; flex-wrap: wrap; justify-content: space-between; gap: 4px 12px; font-size: 14px; }
.meter { height: 8px; margin-top: 6px; background: var(--line); }
.meter span { display: block; height: 100%; }
.msg { margin: 0; padding: 28px 20px; text-align: center; }
.start { display: flex; flex-direction: column; align-items: center; gap: 12px; }
.start p { margin: 0; }
.said { margin: 0; padding: 10px 16px 0; font-size: 14px; }
.items, .tree { margin: 0; padding: 0; list-style: none; }
.items li { display: flex; flex-wrap: wrap; align-items: center; gap: 6px 14px; padding: 10px 16px; border-top: 1px solid var(--line); }
.items li:first-child { border-top: 0; }
.what { flex: 1 1 260px; min-width: 0; display: flex; flex-direction: column; font-size: 14px; }
.what .muted { font-size: 13px; overflow-wrap: anywhere; }
.size { flex: none; min-width: 78px; text-align: right; font-size: 13px; }
.do { flex: none; min-width: 84px; display: flex; justify-content: flex-end; gap: 6px; font-size: 13px; }
.lock { display: inline-flex; align-items: center; gap: 5px; }
.path { display: flex; flex-wrap: wrap; align-items: center; gap: 2px; padding: 6px 12px; border-bottom: 1px solid var(--line); font-size: 13px; }
.path button { min-height: 32px; padding: 0 6px; border: 0; border-radius: 4px; background: none; cursor: pointer; overflow-wrap: anywhere; }
.path button:hover { background: var(--hover); }
.path [aria-current] { font-weight: 600; color: var(--accent); }
.total { margin-left: auto; }
.line { width: 100%; min-height: 38px; padding: 2px 16px; display: flex; align-items: center; gap: 10px; border: 0; background: none; text-align: left; font-size: 13px; }
button.line { cursor: pointer; }
button.line:hover { background: var(--hover); }
.name { flex: 1 1 140px; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.share { flex: 0 1 30%; height: 8px; background: var(--hover); }
.share span { display: block; height: 100%; background: var(--s1); }
h3 { padding: 14px 16px 4px; border-top: 1px solid var(--line); font-size: 14px; }
.list { margin: 0; padding-left: 18px; font-size: 13px; max-height: 40vh; overflow: auto; }
.btns { display: flex; justify-content: flex-end; gap: 8px; margin-top: 8px; }
</style>

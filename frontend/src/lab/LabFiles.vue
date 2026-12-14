<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import ServerFile from './ServerFile.vue'
import PhoneViewer from '@/phone/PhoneViewer.vue'
import { kindOf, type Item } from '@/phone/kinds'
import FileGlyph from '@/components/FileGlyph.vue'
import FolderPicker from '@/components/FolderPicker.vue'
import LhButton from '@/components/LhButton.vue'
import LhIcon from '@/components/LhIcon.vue'
import LhModal from '@/components/LhModal.vue'
import { api, ApiError, labFileUrl, labThumbUrl, putRaw } from '@/api/client'
import { fmtSize } from '@/api/format'
import { useServersStore } from '@/stores/servers'
import type { LabFile, Listing } from '@/api/types'

const props = defineProps<{ device: string }>()
const store = useServersStore()
const path = ref('/sdcard')
const list = ref<LabFile[] | null>(null)
const error = ref('')
const said = ref('')
const msg = (e: unknown) => e instanceof Error ? e.message : 'That did not work'
let seq = 0
async function load() {
  const mine = ++seq
  try {
    const l = await api.labFiles(props.device, path.value)
    if (mine !== seq) return
    list.value = l.sort((a, b) => Number(b.dir) - Number(a.dir) || a.name.localeCompare(b.name, undefined, { numeric: true }))
    error.value = ''
  } catch (e) { if (mine === seq) error.value = msg(e) }
}
function go(p: string) { path.value = p; list.value = null; said.value = ''; void load() }
watch(() => props.device, () => go('/sdcard'), { immediate: true })
const at = (n: string) => `${path.value}/${n}`
const parent = computed(() => path.value === '/sdcard' ? '' : path.value.slice(0, path.value.lastIndexOf('/')))

// Runs something that takes a while; asks first if it would replace a file.
const busy = ref('')
const replacing = ref<null | { name: string; go: () => void }>(null)
async function work(doing: string, name: string, f: (overwrite: boolean) => Promise<void>, overwrite = false) {
  if (busy.value) return
  busy.value = doing
  error.value = said.value = ''
  try {
    await f(overwrite)
    said.value = `${name}: done.`
    sending.value = null
    getting.value = false
    await load()
  } catch (e) {
    if (e instanceof ApiError && e.status === 409 && !overwrite) replacing.value = { name, go: () => { busy.value = ''; void work(doing, name, f, true) } }
    else error.value = msg(e)
  } finally { busy.value = '' }
}

const picker = ref<HTMLInputElement | null>(null)
async function picked(ev: Event) {
  const el = ev.target as HTMLInputElement
  const f = el.files?.[0]
  if (f) await work(`Sending ${f.name}…`, f.name, (o) => putRaw(`${labFileUrl(props.device, at(f.name))}${o ? '&overwrite=1' : ''}`, f))
  el.value = ''
}

const menu = ref('') // the file whose buttons show
// ---- looking at one ----
const items = computed<Item[]>(() => (list.value ?? []).filter((f) => !f.dir && kindOf(f.name) !== 'none').map((f) => ({ path: at(f.name), name: f.name, kind: kindOf(f.name), size: f.size, mtime: f.mtime })))
const viewing = ref(-1)
const view = (f: LabFile) => { viewing.value = items.value.findIndex((i) => i.name === f.name) }
const app = computed(() => props.device.startsWith('phone-'))
const thumbed = (f: LabFile) => app.value && !f.dir && ['image', 'video'].includes(kindOf(f.name))
function gone(p: string) { list.value = (list.value ?? []).filter((f) => at(f.name) !== p) }

const deleting = ref<LabFile | null>(null)
async function del() {
  const f = deleting.value
  deleting.value = null
  if (f) await work('Deleting…', f.name, () => api.labDelete(props.device, at(f.name)))
}

// ---- to and from servers ----
const sending = ref<LabFile | null>(null)
const servers = computed(() => store.list.filter((s) => s.online && s.caps.includes('files')))
const to = ref('')
const folder = ref<Listing | null>(null)
function send(f: LabFile) {
  void store.refresh()
  to.value ||= servers.value[0]?.name ?? ''
  sending.value = f
}
watch(servers, (s) => { if (!to.value && s.length) to.value = s[0]!.name })
function doSend() {
  const f = sending.value!, l = folder.value!, server = to.value
  const there = l.path === '/' ? `/${f.name}` : `${l.path}/${f.name}`
  void work(`Sending ${f.name} to ${server}…`, f.name, (overwrite) => api.labDo(props.device, 'transfer', { server, path: there, phone: at(f.name), to_phone: false, overwrite }))
}
const getting = ref(false)
const got = ref<{ server: string; path: string } | null>(null)
function doGet() {
  const g = got.value!, name = g.path.split('/').pop()!
  void work(`Getting ${name}…`, name, (overwrite) => api.labDo(props.device, 'transfer', { server: g.server, path: g.path, phone: at(name), to_phone: true, overwrite }))
}
</script>

<template>
  <div class="lf">
    <div class="bar">
      <button type="button" class="ib" :disabled="!parent" aria-label="Up one folder" @click="go(parent)"><LhIcon name="up" :size="16" /></button>
      <span class="mono path">{{ path.replace('/sdcard', 'Phone') }}</span>
      <button type="button" class="ib" aria-label="Refresh" @click="load"><LhIcon name="sync" :size="15" /></button>
      <LhButton size="sm" icon="upload" :disabled="!!busy" @click="picker?.click()">Upload</LhButton>
      <LhButton size="sm" icon="server" :disabled="!!busy" @click="getting = true">From a server</LhButton>
      <input ref="picker" type="file" hidden @change="picked">
    </div>
    <p v-if="busy" class="note muted" role="status">{{ busy }}</p>
    <p v-if="error" class="note err" role="alert">{{ error }}</p>
    <p v-if="said" class="note" role="status" style="color: var(--ok)">{{ said }}</p>
    <p v-if="!list && !error" class="note muted">Loading…</p>
    <ul v-else-if="list">
      <li v-for="f in list" :key="f.name">
        <div class="line"><button type="button" class="file" :aria-label="f.dir ? `Open the folder ${f.name}` : undefined" @click="f.dir ? go(at(f.name)) : kindOf(f.name) !== 'none' ? view(f) : (menu = menu === f.name ? '' : f.name)"><span class="pic"><FileGlyph :dir="f.dir" :name="f.name" :size="thumbed(f) ? 28 : 24" /><img v-if="thumbed(f)" :src="labThumbUrl(device, at(f.name), 128, f.mtime)" alt="" loading="lazy" @error="($event.target as HTMLElement).style.display = 'none'"></span><span class="nm">{{ f.name }}</span><small v-if="!f.dir" class="muted">{{ fmtSize(f.size) }}</small></button><button v-if="!f.dir" type="button" class="ib" :aria-expanded="menu === f.name" :aria-label="`More for ${f.name}`" @click="menu = menu === f.name ? '' : f.name"><LhIcon name="more" :size="17" /></button></div>
        <div v-if="menu === f.name" class="acts"><a class="btn btn-sm" :href="labFileUrl(device, at(f.name))" :download="f.name">Download</a><LhButton size="sm" :disabled="!!busy" @click="send(f)">To a server</LhButton><LhButton size="sm" variant="danger" :disabled="!!busy" @click="deleting = f">Delete</LhButton></div>
      </li>
      <li v-if="!list.length" class="note muted">This folder is empty.</li>
    </ul>

    <PhoneViewer v-if="viewing >= 0 && items.length" :device="device" :items="items" :start="viewing" @close="viewing = -1" @deleted="gone" />
    <LhModal v-if="sending" :title="`Send ${sending.name} to a server`" :busy="!!busy" wide @close="sending = null">
      <label class="lab">Server<select v-model="to" class="field"><option v-for="s in servers" :key="s.name" :value="s.name">{{ s.name }}</option></select></label>
      <FolderPicker v-if="to" :server="to" can-create @change="folder = $event" />
      <p v-if="busy" class="muted" style="margin: 0">{{ busy }}</p><p v-if="error" class="err" style="margin: 0">{{ error }}</p>
      <div class="btns"><LhButton :disabled="!!busy" @click="sending = null">Cancel</LhButton><LhButton variant="primary" :disabled="!!busy || !folder" @click="doSend">Send here</LhButton></div>
    </LhModal>
    <LhModal v-if="getting" title="Get a file from a server" :busy="!!busy" wide @close="getting = false">
      <ServerFile @pick="got = $event" />
      <p class="muted" style="margin: 0; font-size: 13px">It goes into {{ path.replace('/sdcard', 'Phone') }}.</p>
      <p v-if="busy" class="muted" style="margin: 0">{{ busy }}</p><p v-if="error" class="err" style="margin: 0">{{ error }}</p>
      <div class="btns"><LhButton :disabled="!!busy" @click="getting = false">Cancel</LhButton><LhButton variant="primary" :disabled="!!busy || !got" @click="doGet">Get it</LhButton></div>
    </LhModal>
    <LhModal v-if="replacing" :title="`Replace ${replacing.name}?`" @close="replacing = null">
      <p style="margin: 0">There is already a file with that name.</p>
      <div class="btns"><LhButton autofocus @click="replacing = null">Cancel</LhButton><LhButton variant="danger" @click="replacing.go(); replacing = null">Replace it</LhButton></div>
    </LhModal>
    <LhModal v-if="deleting" :title="`Delete ${deleting.name}?`" @close="deleting = null">
      <p style="margin: 0">It is deleted from the phone for good.</p>
      <div class="btns"><LhButton autofocus @click="deleting = null">Cancel</LhButton><LhButton variant="danger" @click="del">Delete</LhButton></div>
    </LhModal>
  </div>
</template>

<style scoped>
.lf { display: flex; flex-direction: column; height: 100%; min-height: 0; }
.bar { flex: none; display: flex; flex-wrap: wrap; align-items: center; gap: 4px; padding: 6px 8px; border-bottom: 1px solid var(--line); }
.path { flex: 1 1 80px; font-size: 12px; overflow-wrap: anywhere; }
.ib { width: 32px; height: 32px; border: 0; border-radius: 4px; background: transparent; cursor: pointer; }
.ib:hover:not(:disabled) { background: var(--hover); } .ib:disabled { opacity: .4; }
ul { flex: 1; min-height: 0; margin: 0; padding: 4px; list-style: none; overflow: auto; }
.file { flex: 1; min-width: 0; min-height: 42px; padding: 2px 8px; display: flex; align-items: center; gap: 9px; border: 0; border-radius: 4px; background: transparent; text-align: left; font-size: 13px; cursor: pointer; overflow-wrap: anywhere; }
.line { display: flex; align-items: center; } .line .ib { flex: none; width: 40px; height: 40px; color: var(--muted); }
.file:hover { background: var(--hover); } .nm { flex: 1; }
.pic { position: relative; flex: none; width: 34px; height: 34px; display: flex; align-items: center; justify-content: center; border-radius: 6px; overflow: hidden; } .pic img:not([width]) { position: absolute; inset: 0; width: 100%; height: 100%; object-fit: cover; }
.acts { display: flex; flex-wrap: wrap; gap: 4px; padding: 2px 8px 8px 36px; }
.note { margin: 0; padding: 8px 12px; font-size: 13px; }
.lab { display: flex; flex-direction: column; gap: 6px; font-size: 13px; }
.btns { display: flex; justify-content: flex-end; gap: 8px; }
</style>

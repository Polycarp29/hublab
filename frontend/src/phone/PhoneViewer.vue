<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import LhButton from '@/components/LhButton.vue'
import LhIcon from '@/components/LhIcon.vue'
import { api, labFileUrl, labThumbUrl } from '@/api/client'
import { fmtSize } from '@/api/format'
import { extOf, needsPhone, type Item } from './kinds'

// Photos, videos, music and simple documents of a phone, one after another.
const props = defineProps<{ device: string; items: Item[]; start: number }>()
const emit = defineEmits<{ close: []; deleted: [path: string] }>()
const at = ref(props.start)
const item = computed(() => props.items[at.value])
const src = computed(() => item.value ? `${labFileUrl(props.device, item.value.path)}&view=1${item.value.kind === 'image' ? `&v=${item.value.mtime}` : ''}` : '')
const app = computed(() => props.device.startsWith('phone-'))
const small = computed(() => item.value && app.value ? labThumbUrl(props.device, item.value.path, 320, item.value.mtime) : '')
const picture = computed(() => item.value && needsPhone(item.value.name) ? (app.value ? labThumbUrl(props.device, item.value.path, 2048, item.value.mtime) : '') : src.value)

const el = ref<HTMLDialogElement | null>(null)
onMounted(() => el.value?.showModal())
const ready = ref(false)
const zoom = ref(false)
const tiny = ref(false) // only the small picture could be had
const asking = ref(false)
const failed = ref('')
const text = ref('')
let seq = 0
const MAX = 512 << 10
watch(item, async (it) => {
  const mine = ++seq
  ready.value = false
  failed.value = text.value = ''
  asking.value = false
  zoom.value = tiny.value = false
  if (!it) return
  if (it.kind === 'none' || (it.kind === 'image' && !picture.value)) { failed.value = "This kind of file can't be shown here. Download it instead."; return }
  if (it.kind !== 'text') return
  try {
    const r = await fetch(src.value, { headers: { Range: `bytes=0-${MAX - 1}` } })
    if (!r.ok) throw new Error()
    const t = await r.text()
    if (mine === seq) { text.value = t + (it.size > MAX ? '\n\n… Download it to see the rest.' : ''); ready.value = true }
  } catch { if (mine === seq) failed.value = it.size ? 'Could not open it.' : 'This file is empty.' }
}, { immediate: true })
function broke() {
  if (item.value?.kind === 'image' && small.value && !tiny.value) { tiny.value = true; return } // the small one may have been kept
  failed.value = item.value?.kind === 'video' ? `This browser can't play this kind of video (${extOf(item.value.name)}), or the phone stopped sharing. Download it instead.` : "It couldn't be opened. The phone may be locked or no longer sharing its files."
}

function step(by: number) {
  const to = at.value + by
  if (to >= 0 && to < props.items.length) at.value = to
}
function key(ev: KeyboardEvent) {
  if ((ev.target as HTMLElement).closest('video, audio')) return // theirs
  if (ev.key === 'ArrowRight') step(1)
  else if (ev.key === 'ArrowLeft') step(-1)
}
onMounted(() => document.addEventListener('keydown', key))
onBeforeUnmount(() => document.removeEventListener('keydown', key))
// A swipe, on a touch screen.
let x0 = 0
const down = (ev: TouchEvent) => { x0 = ev.touches.length === 1 ? ev.touches[0]!.clientX : 0 }
const up = (ev: TouchEvent) => { const d = ev.changedTouches[0]!.clientX - x0; if (x0 && !zoom.value && Math.abs(d) > 60) step(d < 0 ? 1 : -1) }

const busy = ref(false)
const problem = ref('')
async function remove() {
  const it = item.value
  if (!it || busy.value) return
  busy.value = true
  problem.value = ''
  try {
    await api.labDelete(props.device, it.path)
    asking.value = false
    const last = props.items.length === 1
    if (at.value === props.items.length - 1) at.value = Math.max(0, at.value - 1)
    emit('deleted', it.path)
    if (last) emit('close')
  } catch (e) { problem.value = e instanceof Error ? e.message : 'Could not delete it' } finally { busy.value = false }
}
const when = computed(() => item.value?.mtime ? new Date(item.value.mtime * 1000).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' }) : '')
</script>

<template>
  <dialog ref="el" class="pv" aria-label="Viewer" @cancel.prevent="emit('close')">
    <header>
      <button type="button" class="ib" aria-label="Close" autofocus @click="emit('close')"><LhIcon name="x" :size="20" /></button>
      <div class="name"><b>{{ item?.title || item?.name }}</b><span>{{ [when, item?.size ? fmtSize(item.size) : '', items.length > 1 ? `${at + 1} of ${items.length}` : ''].filter(Boolean).join(' · ') }}</span></div>
      <a v-if="item" class="ib" :href="labFileUrl(device, item.path)" :download="item.name" aria-label="Download" title="Download"><LhIcon name="download" :size="19" /></a>
      <button type="button" class="ib" aria-label="Delete from the phone" title="Delete from the phone" @click="asking = true"><LhIcon name="trash" :size="19" /></button>
    </header>
    <div v-if="item" :key="item.path" class="stage" @touchstart.passive="down" @touchend="up">
      <p v-if="failed" class="msg">{{ failed }}<br><a class="btn" :href="labFileUrl(device, item.path)" :download="item.name">Download</a></p>
      <template v-else-if="item.kind === 'image'">
        <img v-if="!ready && small" class="soft" :src="small" alt="" aria-hidden="true">
        <img class="photo" :class="{ ready, zoom }" :src="tiny ? small : picture" :alt="item.name" @load="ready = true" @error="broke" @click="zoom = !zoom">
      </template>
      <video v-else-if="item.kind === 'video'" :src="src" :poster="small || undefined" controls autoplay playsinline @loadeddata="ready = true" @error="broke" />
      <div v-else-if="item.kind === 'audio'" class="song"><img v-if="small" :src="small" alt="" @error="($event.target as HTMLElement).style.display = 'none'"><LhIcon name="music" :size="64" /><audio :src="src" controls autoplay @loadeddata="ready = true" @error="broke" /></div>
      <iframe v-else-if="item.kind === 'pdf'" :src="src" :title="item.name" @load="ready = true" />
      <pre v-else-if="ready" class="mono" tabindex="0">{{ text }}</pre>
      <p v-if="tiny && ready && !failed" class="wait">The phone can't be reached: this is a small copy labhub kept.</p>
      <p v-if="!ready && !failed && item.kind !== 'video'" class="wait" role="status">Loading…</p>
    </div>
    <button v-if="at > 0" type="button" class="nav prev" aria-label="Previous" @click="step(-1)"><LhIcon name="chev" :size="26" /></button>
    <button v-if="at < items.length - 1" type="button" class="nav next" aria-label="Next" @click="step(1)"><LhIcon name="chevr" :size="26" /></button>
    <div v-if="asking" class="ask" role="alertdialog" aria-label="Delete it?"><span>Delete <b>{{ item?.name }}</b> from the phone for good?</span><span v-if="problem" class="err">{{ problem }}</span><LhButton size="sm" :disabled="busy" @click="asking = false">Keep it</LhButton><LhButton size="sm" variant="danger" :disabled="busy" @click="remove">Delete</LhButton></div>
  </dialog>
</template>

<style scoped>
.pv { width: 100vw; height: 100dvh; max-width: none; max-height: none; margin: 0; padding: 0; border: 0; background: #0B0D0E; color: #EFF0F1; overflow: hidden; }
.pv[open] { display: flex; flex-direction: column; }
header { flex: none; display: flex; align-items: center; gap: 4px; padding: 6px 10px; background: #15181A; }
.name { flex: 1; min-width: 0; display: flex; flex-direction: column; font-size: 14px; } .name b { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; } .name span { font-size: 12px; color: #A1A9B1; }
.ib { width: 44px; height: 44px; flex: none; display: inline-flex; align-items: center; justify-content: center; border: 0; border-radius: 8px; background: transparent; color: #EFF0F1; cursor: pointer; }
.ib:hover { background: #2A2E32; }
.stage { flex: 1; min-height: 0; position: relative; display: flex; align-items: center; justify-content: center; overflow: auto; }
.photo { max-width: 100%; max-height: 100%; object-fit: contain; opacity: 0; transition: opacity .15s; cursor: zoom-in; } .photo.ready { opacity: 1; }
.photo.zoom { max-width: none; max-height: none; margin: auto; cursor: zoom-out; }
.soft { position: absolute; inset: 0; width: 100%; height: 100%; object-fit: contain; filter: blur(6px); }
video { width: 100%; height: 100%; background: #000; }
.song { width: min(420px, 90%); display: flex; flex-direction: column; align-items: center; gap: 24px; color: #2ECC71; } .song img { width: 260px; height: 260px; object-fit: cover; border-radius: 16px; } .song img:not([style]) + svg { display: none; } audio { width: 100%; }
iframe { width: 100%; height: 100%; border: 0; background: #fff; }
pre { align-self: stretch; width: 100%; margin: 0; padding: 20px max(20px, calc(50% - 420px)); overflow: auto; font-size: 13px; line-height: 1.6; white-space: pre-wrap; overflow-wrap: anywhere; }
.msg { max-width: 420px; padding: 20px; text-align: center; line-height: 1.8; } .wait { position: absolute; bottom: 14px; margin: 0; padding: 4px 12px; border-radius: 12px; background: rgb(0 0 0 / .6); font-size: 13px; }
.nav { position: absolute; top: calc(50% - 28px); width: 48px; height: 72px; display: flex; align-items: center; justify-content: center; border: 0; border-radius: 10px; background: rgb(20 22 24 / .65); color: #fff; cursor: pointer; } .nav:hover { background: rgb(60 64 68 / .9); }
.prev { left: 10px; } .next { right: 10px; }
.ask { position: absolute; left: 50%; bottom: 20px; transform: translateX(-50%); max-width: calc(100% - 24px); display: flex; flex-wrap: wrap; align-items: center; gap: 10px; padding: 12px 16px; border-radius: 10px; background: #31363B; font-size: 14px; overflow-wrap: anywhere; }
@media (prefers-reduced-motion: reduce) { .photo { transition: none; } }
</style>

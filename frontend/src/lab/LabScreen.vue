<script setup lang="ts">
import { onBeforeUnmount, ref, watch } from 'vue'
import LhButton from '@/components/LhButton.vue'
import { api, labUrl } from '@/api/client'

// What the phone shows, as a run of pictures; clicks go to the phone.
const props = defineProps<{ device: string }>()
const on = ref(false)
const src = ref('')
const error = ref('')
const img = ref<HTMLImageElement | null>(null)
let seq = 0

async function run() {
  const mine = ++seq
  while (on.value && mine === seq) {
    if (document.hidden) { await new Promise((r) => setTimeout(r, 1000)); continue }
    try {
      const r = await fetch(`${labUrl(props.device)}/screen`)
      if (!r.ok) throw new Error((await r.json().catch(() => ({})) as { error?: string }).error ?? 'The phone does not answer')
      const picture = await r.blob()
      // Not a blob: address, which the hub's security policy blocks.
      const url = await new Promise<string>((res, rej) => {
        const f = new FileReader()
        f.onload = () => res(f.result as string)
        f.onerror = rej
        f.readAsDataURL(picture)
      })
      if (mine !== seq) return
      src.value = url
      error.value = ''
      await new Promise((res) => setTimeout(res, 250))
    } catch (e) {
      error.value = e instanceof Error ? e.message : 'The phone does not answer'
      await new Promise((res) => setTimeout(res, 3000))
    }
  }
}
function toggle() {
  on.value = !on.value
  if (on.value) void run()
  else seq++
}
watch(() => props.device, () => { seq++; on.value = false; src.value = '' })
onBeforeUnmount(() => { seq++ })

async function send(body: object) {
  try { await api.labDo(props.device, 'input', body); error.value = '' } catch (e) { error.value = e instanceof Error ? e.message : 'That did not work' }
}
let from: { x: number; y: number; at: number } | null = null
function at(ev: PointerEvent) {
  const i = img.value!, r = i.getBoundingClientRect()
  return { x: Math.round((ev.clientX - r.left) / r.width * i.naturalWidth), y: Math.round((ev.clientY - r.top) / r.height * i.naturalHeight) }
}
function down(ev: PointerEvent) { from = { ...at(ev), at: ev.timeStamp }; img.value!.setPointerCapture(ev.pointerId) }
function up(ev: PointerEvent) {
  if (!from) return
  const a = from, b = at(ev), ms = Math.round(ev.timeStamp - a.at)
  from = null
  if (Math.hypot(b.x - a.x, b.y - a.y) < 20 && ms < 500) void send({ kind: 'tap', x: a.x, y: a.y })
  else void send({ kind: 'swipe', x: a.x, y: a.y, x2: b.x, y2: b.y, ms }) // holding still is a long press
}
const text = ref('')
async function type() {
  if (!text.value) return
  await send({ kind: 'text', text: text.value })
  text.value = ''
}
</script>

<template>
  <div class="scr">
    <p v-if="error" class="err" role="alert">{{ error }}</p>
    <div class="glass"><img v-if="src" ref="img" :src="src" alt="The phone's screen. Click to tap, drag to swipe." draggable="false" @pointerdown="down" @pointerup="up" @pointercancel="from = null"><p v-else class="muted">{{ on ? 'Waiting for the picture…' : 'See and use the phone from here.' }}</p></div>
    <div class="keys"><LhButton size="sm" :variant="on ? 'secondary' : 'primary'" @click="toggle">{{ on ? 'Stop' : 'Show screen' }}</LhButton><template v-if="on"><LhButton v-for="k in ['Back', 'Home', 'Recent', 'Power']" :key="k" size="sm" @click="send({ kind: 'key', text: k.toLowerCase() })">{{ k }}</LhButton></template></div>
    <form v-if="on" class="keys" @submit.prevent="type"><input v-model="text" class="field" placeholder="Type on the phone" aria-label="Text to type on the phone" autocomplete="off"><LhButton size="sm" type="submit">Type</LhButton><LhButton size="sm" @click="send({ kind: 'key', text: 'enter' })">Enter</LhButton></form>
  </div>
</template>

<style scoped>
.scr { height: 100%; min-height: 0; padding: 10px; display: flex; flex-direction: column; gap: 8px; }
.glass { flex: 1; min-height: 160px; display: flex; align-items: center; justify-content: center; background: #000; border-radius: 8px; overflow: hidden; }
.glass img { max-width: 100%; max-height: 100%; touch-action: none; cursor: pointer; user-select: none; }
.glass p { padding: 12px; text-align: center; font-size: 13px; color: #A1A9B1; }
.keys { display: flex; flex-wrap: wrap; gap: 4px; }
.keys .field { flex: 1; min-width: 90px; min-height: 36px; }
p { margin: 0; }
</style>

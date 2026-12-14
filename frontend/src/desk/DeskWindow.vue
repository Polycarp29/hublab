<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import LhIcon from '@/components/LhIcon.vue'
import WinIcon from './WinIcon.vue'
import { place, useWindows, winApps, type Snap, type Win } from './windows'

const props = defineProps<{ win: Win; area: { w: number; h: number }; active: boolean; moving: boolean; windows?: boolean }>()
const emit = defineEmits<{ moving: [on: boolean]; preview: [snap: Snap]; close: [] }>()
const desk = useWindows()

const MIN_W = 340, MIN_H = 220
const frame = ref<HTMLIFrameElement | null>(null)
const app = computed(() => place(props.win.path).app)

const box = computed(() => {
  const { area, win } = props
  if (win.snap === 'max') return { x: 0, y: 0, w: area.w, h: area.h }
  const half = Math.floor(area.w / 2)
  if (win.snap === 'left') return { x: 0, y: 0, w: half, h: area.h }
  if (win.snap === 'right') return { x: half, y: 0, w: area.w - half, h: area.h }
  // Keep the title bar within reach when the browser gets smaller.
  const w = Math.min(win.w, area.w), h = Math.min(win.h, area.h)
  return { x: Math.max(120 - w, Math.min(win.x, area.w - 120)), y: Math.max(0, Math.min(win.y, area.h - 36)), w, h }
})

watch(() => props.active, (on) => { if (on) frame.value?.contentWindow?.focus() })

const toggleMax = () => { props.win.snap = props.win.snap ? '' : 'max' }

// ---- moving and resizing ----

function track(ev: PointerEvent, move: (dx: number, dy: number, ev: PointerEvent) => void, end?: () => void) {
  if (ev.button !== 0) return
  const el = ev.currentTarget as HTMLElement
  const { clientX, clientY } = ev
  let moved = false
  el.setPointerCapture(ev.pointerId)
  const onMove = (e: PointerEvent) => {
    const dx = e.clientX - clientX, dy = e.clientY - clientY
    if (!moved && Math.abs(dx) + Math.abs(dy) < 4) return // a click, not a drag
    if (!moved) { moved = true; emit('moving', true) }
    move(dx, dy, e)
  }
  const done = () => {
    el.removeEventListener('pointermove', onMove)
    el.removeEventListener('pointerup', done)
    el.removeEventListener('pointercancel', done)
    if (moved) { end?.(); emit('moving', false) }
  }
  el.addEventListener('pointermove', onMove)
  el.addEventListener('pointerup', done)
  el.addEventListener('pointercancel', done)
}

function drag(ev: PointerEvent) {
  if ((ev.target as HTMLElement).closest('button')) return
  desk.focus(props.win.id)
  const win = props.win
  const area = (ev.currentTarget as HTMLElement).closest('.area')!.getBoundingClientRect()
  let start = { x: box.value.x, y: box.value.y }
  let snap: Snap = ''
  track(ev, (dx, dy, e) => {
    if (win.snap) { // pulling a full-size window loose: keep it under the pointer
      const grip = (ev.clientX - area.left - box.value.x) / box.value.w
      win.snap = ''
      start = { x: Math.round(ev.clientX - area.left - grip * Math.min(win.w, props.area.w)), y: 0 }
    }
    win.x = start.x + dx
    win.y = Math.max(0, start.y + dy)
    const px = e.clientX - area.left, py = e.clientY - area.top
    snap = px <= 6 ? 'left' : px >= area.width - 6 ? 'right' : py <= 2 ? 'max' : ''
    emit('preview', snap)
  }, () => {
    emit('preview', '')
    if (snap) { win.snap = snap; win.x = start.x; win.y = start.y }
    else { win.x = box.value.x; win.y = box.value.y }
  })
}

const edges = ['n', 's', 'e', 'w', 'ne', 'nw', 'se', 'sw'] as const
function resize(ev: PointerEvent, edge: typeof edges[number]) {
  desk.focus(props.win.id)
  const win = props.win, s = { ...box.value }
  track(ev, (dx, dy) => {
    if (edge.includes('e')) win.w = Math.max(MIN_W, Math.min(s.w + dx, props.area.w - s.x))
    if (edge.includes('s')) win.h = Math.max(MIN_H, Math.min(s.h + dy, props.area.h - s.y))
    if (edge.includes('w')) { win.w = Math.max(MIN_W, Math.min(s.w - dx, s.x + s.w)); win.x = s.x + s.w - win.w }
    if (edge.includes('n')) { win.h = Math.max(MIN_H, Math.min(s.h - dy, s.y + s.h)); win.y = s.y + s.h - win.h }
  })
}

defineExpose({ frame })
</script>

<template>
  <section class="dw" :class="{ active, full: win.snap === 'max', win11: windows }" :aria-label="win.title"
    :style="{ left: box.x + 'px', top: box.y + 'px', width: box.w + 'px', height: box.h + 'px', zIndex: win.z }">
    <header v-if="windows" class="tb wtb" @pointerdown="drag" @dblclick="toggleMax">
      <WinIcon :app="app.key" :size="17" />
      <h2>{{ winApps.find((a) => a.key === app.key)?.label ?? app.label }}</h2>
      <div class="wbtns" @dblclick.stop>
        <button type="button" aria-label="Minimise" title="Minimise" @click="win.min = true"><LhIcon name="minus" :size="14" /></button>
        <button type="button" :aria-label="win.snap ? 'Restore size' : 'Maximise'" :title="win.snap ? 'Restore size' : 'Maximise'" @click="desk.focus(win.id); toggleMax()"><svg viewBox="0 0 24 24" width="13" height="13" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true"><rect x="5" y="5" width="14" height="14" rx="2" /></svg></button>
        <button type="button" class="wx" aria-label="Close" title="Close" @click="emit('close')"><LhIcon name="x" :size="14" /></button>
      </div>
    </header>
    <header v-else class="tb" @pointerdown="drag" @dblclick="toggleMax">
      <div class="btns" @dblclick.stop>
        <button type="button" class="c" aria-label="Close" title="Close" @click="emit('close')"><LhIcon name="x" :size="11" /></button>
        <button type="button" class="m" :aria-label="win.snap ? 'Restore size' : 'Maximise'" :title="win.snap ? 'Restore size' : 'Maximise'" @click="desk.focus(win.id); toggleMax()"><LhIcon name="expand" :size="10" /></button>
        <button type="button" class="n" aria-label="Minimise" title="Minimise" @click="win.min = true"><LhIcon name="minus" :size="11" /></button>
      </div>
      <img :src="`/icons/flat-remix/${app.icon}.svg`" width="18" height="18" alt="" draggable="false">
      <h2>{{ win.title }}</h2>
    </header>
    <iframe ref="frame" :src="win.src" :title="win.title" :class="{ still: moving || !active }" allow="fullscreen; clipboard-read; clipboard-write" />
    <!-- A click on a window behind brings it forward; the frame would swallow it. -->
    <div v-if="!active && !moving" class="veil" @pointerdown="desk.focus(win.id)" />
    <template v-if="!win.snap"><span v-for="e in edges" :key="e" class="edge" :class="e" @pointerdown="resize($event, e)" /></template>
  </section>
</template>

<style scoped>
.dw { position: absolute; display: flex; flex-direction: column; border: 1px solid var(--line2); border-radius: 10px; background: var(--bg); box-shadow: 0 8px 28px rgb(0 0 0 / .4); }
.dw.active { border-color: var(--accent); }
.dw.full { border-radius: 0; }
.tb { flex: none; display: flex; align-items: center; gap: 8px; height: 36px; padding: 0 10px; border-radius: 9px 9px 0 0; background: var(--panel); touch-action: none; user-select: none; cursor: default; }
.full .tb { border-radius: 0; }
.active .tb { background: var(--bar); }
h2 { flex: 1; min-width: 0; padding-right: 60px; text-align: center; font-size: 13px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--muted); }
.active h2 { color: var(--text); }
/* On the left, as in Parrot OS */
.btns { display: flex; }
.btns button { width: 28px; height: 32px; display: inline-flex; align-items: center; justify-content: center; padding: 0; border: 0; background: transparent; cursor: pointer; }
.btns button :deep(svg) { box-sizing: content-box; padding: 3px; border-radius: 50%; background: var(--line); color: transparent; }
.active .c :deep(svg) { background: #F2707C; }
.active .m :deep(svg) { background: #2ECC71; }
.active .n :deep(svg) { background: #FFD75F; }
.btns:hover :deep(svg), .btns button:focus-visible :deep(svg) { color: #1A1A1A; }
.dw.win11, .dw.win11.active { border-color: var(--line); border-radius: 8px; color: var(--text); }
.dw.win11.full { border-radius: 0; }
.wtb, .active .wtb { padding: 0 0 0 12px; border-radius: 7px 7px 0 0; background: var(--bg); overflow: hidden; }
.wtb h2 { padding: 0; text-align: left; font: 400 12px var(--ui); }
.wbtns { align-self: stretch; display: flex; }
.wbtns button { width: 46px; display: inline-flex; align-items: center; justify-content: center; border: 0; background: transparent; color: inherit; cursor: pointer; }
.wbtns button:hover { background: var(--hover); }
.wbtns .wx:hover { background: #C42B1C; color: #fff; }
iframe { flex: 1; min-height: 0; width: 100%; border: 0; border-radius: 0 0 9px 9px; background: var(--bg); }
.full iframe { border-radius: 0; }
iframe.still { pointer-events: none; }
.veil { position: absolute; inset: 36px 0 0; }
.edge { position: absolute; touch-action: none; }
.edge.n, .edge.s { left: 8px; right: 8px; height: 8px; cursor: ns-resize; }
.edge.e, .edge.w { top: 8px; bottom: 8px; width: 8px; cursor: ew-resize; }
.edge.n { top: -5px; } .edge.s { bottom: -5px; } .edge.e { right: -5px; } .edge.w { left: -5px; }
.edge.ne, .edge.nw, .edge.se, .edge.sw { width: 14px; height: 14px; }
.edge.ne { top: -5px; right: -5px; cursor: nesw-resize; } .edge.sw { bottom: -5px; left: -5px; cursor: nesw-resize; }
.edge.nw { top: -5px; left: -5px; cursor: nwse-resize; } .edge.se { bottom: -5px; right: -5px; cursor: nwse-resize; }
</style>

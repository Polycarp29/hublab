<script setup lang="ts">
// Single-series line/area chart (0–100 scale) with a hover crosshair and tooltip.
import { computed } from 'vue'

const props = withDefaults(defineProps<{
  title: string
  t: number[] // unix seconds
  values: number[]
  unit?: string
  color?: string
  hover?: number | null // shared hover index across charts
}>(), { unit: '%', color: 'var(--s1)', hover: null })
const emit = defineEmits<{ 'update:hover': [i: number | null] }>()

const W = 600, H = 160
const y = (v: number) => H - 5 - (Math.max(0, Math.min(100, v)) / 100) * (H - 10)
// By time, so that hours when the server was off take up their space.
const span = computed(() => Math.max(1, (props.t[props.t.length - 1] ?? 0) - (props.t[0] ?? 0)))
const part = (i: number) => props.t.length === props.values.length ? (props.t[i]! - props.t[0]!) / span.value : i / Math.max(1, props.values.length - 1)
const x = (i: number) => part(i) * W

const line = computed(() => props.values.map((v, i) => `${x(i).toFixed(1)},${y(v).toFixed(1)}`).join(' '))
const area = computed(() => props.values.length > 1 ? `0,${H - 5} ${line.value} ${W},${H - 5}` : '')
const current = computed(() => props.values.length ? Math.round(props.values[props.values.length - 1]!) : null)

const long = computed(() => props.t.length > 1 && props.t[props.t.length - 1]! - props.t[0]! > 36 * 3600)
const clock = (s: number) => long.value
  ? new Date(s * 1000).toLocaleString(undefined, { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' })
  : new Date(s * 1000).toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' })
const ticks = computed(() => {
  const n = props.t.length
  if (n < 2) return []
  return [props.t[0]!, (props.t[0]! + props.t[n - 1]!) / 2, props.t[n - 1]!].map(clock)
})

const tip = computed(() => {
  const i = props.hover
  if (i == null || i < 0 || i >= props.values.length) return null
  const n = props.values.length
  return {
    left: n < 2 ? 0 : part(i) * 100,
    top: (y(props.values[i]!) / H) * 100,
    value: Math.round(props.values[i]!),
    time: props.t[i] ? clock(props.t[i]!) : '',
    flip: part(i) > 0.6,
  }
})

function onMove(e: MouseEvent) {
  const n = props.values.length
  if (n < 2) return
  const r = (e.currentTarget as HTMLElement).getBoundingClientRect()
  const at = (e.clientX - r.left) / r.width
  let best = 0
  for (let i = 1; i < n; i++) if (Math.abs(part(i) - at) < Math.abs(part(best) - at)) best = i
  emit('update:hover', best)
}
</script>

<template>
  <section class="card chart" :aria-label="`${title} chart`">
    <div class="bar-title">
      <h2 class="ttl">{{ title }}</h2>
      <span class="disp now">{{ current ?? '—' }}<span class="u">{{ current != null ? unit : '' }}</span></span>
    </div>
    <div class="plot-wrap">
      <div class="yax" aria-hidden="true"><span>100</span><span>50</span><span>0</span></div>
      <div class="plot" @mousemove="onMove" @mouseleave="emit('update:hover', null)">
        <svg width="100%" :height="H" :viewBox="`0 0 ${W} ${H}`" preserveAspectRatio="none" role="img" :aria-label="`${title}, current ${current ?? 'unknown'}${unit}`">
          <line v-for="g in [0, 50, 100]" :key="g" x1="0" :x2="W" :y1="y(g)" :y2="y(g)" style="stroke: var(--line)" vector-effect="non-scaling-stroke" />
          <polygon v-if="area" :points="area" :style="{ fill: color }" fill-opacity="0.1" />
          <polyline :points="line" fill="none" :style="{ stroke: color }" stroke-width="2" stroke-linejoin="round" vector-effect="non-scaling-stroke" />
        </svg>
        <template v-if="tip">
          <div class="cross" :style="{ left: tip.left + '%' }" />
          <div class="dot" :style="{ left: tip.left + '%', top: tip.top + '%', background: color }" />
          <div class="tip" :style="{ left: tip.left + '%', transform: tip.flip ? 'translateX(calc(-100% - 10px))' : 'translateX(10px)' }">
            <span class="muted">{{ tip.time }}</span> · <b>{{ tip.value }}{{ unit }}</b>
          </div>
        </template>
        <p v-if="values.length < 2" class="muted empty">Collecting data…</p>
      </div>
    </div>
    <div class="xax" aria-hidden="true"><span v-for="(tk, i) in ticks" :key="i">{{ tk }}</span></div>
    <slot />
  </section>
</template>

<style scoped>
.chart { display: flex; flex-direction: column; gap: 10px; min-width: 0; }
.ttl { font: inherit; }
.now { font-size: 16px; font-variant-numeric: tabular-nums; }
.u { font-size: 12px; font-weight: 500; color: var(--muted); font-family: Inter, sans-serif; }
.plot-wrap { margin: 6px 16px 0; display: grid; grid-template-columns: 30px minmax(0, 1fr); gap: 6px; }
.yax { display: flex; flex-direction: column; justify-content: space-between; font-size: 11px; color: var(--muted); text-align: right; }
.plot { position: relative; height: 160px; cursor: crosshair; }
.cross { position: absolute; top: 0; bottom: 0; width: 1px; background: var(--muted); opacity: .6; pointer-events: none; }
.dot { position: absolute; width: 10px; height: 10px; margin: -5px 0 0 -5px; border-radius: 50%; box-shadow: 0 0 0 2px var(--surface); pointer-events: none; }
.tip { position: absolute; top: 4px; background: var(--raised); border: 1px solid var(--line2); border-radius: 6px; padding: 6px 10px; font-size: 12px; white-space: nowrap; box-shadow: 0 2px 8px rgba(0, 0, 0, .12); pointer-events: none; }
.empty { position: absolute; inset: 0; display: flex; align-items: center; justify-content: center; margin: 0; font-size: 13px; }
.xax { display: flex; justify-content: space-between; font-size: 11px; color: var(--muted); margin: 0 16px 12px; padding-left: 36px; }
</style>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import LhChart from './LhChart.vue'
import LhSparkline from './LhSparkline.vue'
import { api } from '@/api/client'
import { fmtBytes, fmtRate, fmtSize, fmtUptime, memPct } from '@/api/format'
import type { Metrics, Server } from '@/api/types'

// A Windows computer's monitor, laid out as its Task Manager does.
const props = defineProps<{ server: Server }>()
const info = computed(() => props.server.info)
const d = computed(() => info.value.detail ?? null)

const none = (): Metrics => ({ t: [], cpu: [], mem: [], rx: [], tx: [] })
const metrics = ref<Metrics>(none())
const hover = ref<number | null>(null)
const days = ref(0)
const ranges = [[0, 'Hour'], [1, 'Day'], [7, 'Week'], [30, 'Month']] as const
async function load() {
  const name = props.server.name, n = days.value
  try {
    const m = n ? await api.history(name, n) : await api.metrics(name)
    if (name === props.server.name && n === days.value) metrics.value = m
  } catch { /* the page says when there is no connection */ }
}
watch([() => props.server.name, days], () => { metrics.value = none(); void load() }, { immediate: true })
const timer = setInterval(load, 10000)
onBeforeUnmount(() => clearInterval(timer))

const at = ref('cpu')
const items = computed(() => [
  { key: 'cpu', name: 'CPU', sub: `${Math.round(info.value.cpu)}%`, line: metrics.value.cpu, color: 'var(--s1)' },
  { key: 'mem', name: 'Memory', sub: `${fmtBytes(info.value.mem_used)} of ${fmtBytes(info.value.mem_total)}`, line: metrics.value.mem, color: 'var(--info)' },
  ...(d.value?.disks ?? []).map((k) => ({ key: 'disk ' + k.path, name: `Disk (${k.path})`, sub: `${fmtBytes(k.total - k.used)} free`, line: [] as number[], color: 'var(--ok)' })),
  { key: 'net', name: 'Network', sub: d.value ? `Down ${fmtRate(d.value.net_rx)}` : '', line: metrics.value.rx, color: 'var(--warn)' },
])
const disk = computed(() => d.value?.disks.find((k) => 'disk ' + k.path === at.value))
</script>

<template>
  <div class="mon card">
    <nav class="list" aria-label="What to look at">
      <button v-for="i in items" :key="i.key" type="button" :class="{ on: at === i.key }" :aria-pressed="at === i.key" @click="at = i.key">
        <span class="mini"><LhSparkline v-if="i.line.length > 1" :values="i.line" :width="62" :height="36" :color="i.color" /><img v-else-if="i.key.startsWith('disk')" src="/icons/win/drive.svg" width="36" height="36" alt=""></span>
        <span>{{ i.name }}<small class="muted">{{ i.sub }}</small></span>
      </button>
    </nav>
    <div class="view">
      <div v-if="!disk" class="seg" role="group" aria-label="Time shown"><button v-for="[n, label] in ranges" :key="n" type="button" class="btn btn-sm" :aria-pressed="days === n" @click="days = n">{{ label }}</button></div>
      <template v-if="at === 'cpu'">
        <LhChart v-model:hover="hover" title="CPU" :t="metrics.t" :values="metrics.cpu" />
        <dl><div><dt>In use</dt><dd>{{ Math.round(info.cpu) }}%</dd></div><div><dt>Processes</dt><dd>{{ d?.procs ?? '—' }}</dd></div><div><dt>Up time</dt><dd>{{ fmtUptime(info.uptime) }}</dd></div><div><dt>Threads</dt><dd>{{ d?.cores.length || '—' }}</dd></div></dl>
        <p v-if="d?.cpu_model" class="muted">{{ d.cpu_model }}</p>
      </template>
      <template v-else-if="at === 'mem'">
        <LhChart v-model:hover="hover" title="Memory" :t="metrics.t" :values="metrics.mem" color="var(--info)" />
        <dl><div><dt>In use</dt><dd>{{ fmtBytes(info.mem_used) }}</dd></div><div><dt>Available</dt><dd>{{ fmtBytes(info.mem_total - info.mem_used) }}</dd></div><div><dt>Page file</dt><dd>{{ d?.swap_total ? `${fmtBytes(d.swap_used)} of ${fmtBytes(d.swap_total)}` : 'none' }}</dd></div></dl>
      </template>
      <template v-else-if="at === 'net'">
        <h3>Download</h3><div class="wide"><LhSparkline v-if="metrics.rx.length > 1" :values="metrics.rx" :width="560" :height="90" color="var(--warn)" /></div>
        <h3>Upload</h3><div class="wide"><LhSparkline v-if="metrics.tx.length > 1" :values="metrics.tx" :width="560" :height="90" color="var(--s1)" /></div>
        <dl v-if="d"><div><dt>Download</dt><dd>{{ fmtRate(d.net_rx) }}</dd></div><div><dt>Upload</dt><dd>{{ fmtRate(d.net_tx) }}</dd></div></dl>
      </template>
      <template v-else-if="disk">
        <h3 style="font-size: 22px">Disk ({{ disk.path }})</h3>
        <div class="full"><span :style="{ width: (memPct(disk.used, disk.total) ?? 0) + '%', background: (memPct(disk.used, disk.total) ?? 0) >= 90 ? 'var(--danger)' : 'var(--s1)' }" /></div>
        <dl><div><dt>Used</dt><dd>{{ fmtBytes(disk.used) }}</dd></div><div><dt>Free</dt><dd>{{ fmtBytes(disk.total - disk.used) }}</dd></div><div><dt>Size</dt><dd>{{ fmtBytes(disk.total) }}</dd></div><div><dt>Reading, all disks</dt><dd>{{ fmtRate(d!.disk_read) }}</dd></div><div><dt>Writing, all disks</dt><dd>{{ fmtRate(d!.disk_write) }}</dd></div></dl>
      </template>
      <div v-if="d && (at === 'cpu' || at === 'mem')">
        <h3>Using the most</h3>
        <div v-for="p in at === 'cpu' ? d.top_cpu : d.top_mem" :key="p.name" class="row"><span>{{ p.name }}<span v-if="p.count > 1" class="muted"> ({{ p.count }})</span></span><span>{{ at === 'cpu' ? `${p.cpu.toFixed(1)}%` : fmtSize(p.mem) }}</span></div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.mon { display: flex; flex-wrap: wrap; overflow: hidden; }
.list { flex: 1 1 220px; max-width: 280px; padding: 8px; display: flex; flex-direction: column; gap: 2px; border-right: 1px solid var(--line); }
.list button { min-height: 56px; padding: 8px; display: flex; align-items: center; gap: 12px; border: 0; border-radius: 4px; background: transparent; text-align: left; cursor: pointer; }
.list button:hover { background: var(--hover); }
.list button.on { background: var(--accent-soft); }
.list small { display: block; font-size: 12px; }
.mini { flex: none; width: 64px; display: flex; justify-content: center; }
.view { flex: 999 1 400px; min-width: 0; padding: 16px 18px; display: flex; flex-direction: column; gap: 14px; }
.view .seg { align-self: flex-end; }
.view :deep(.chart) { border: 0; }
h3 { font-size: 14px; }
dl { margin: 0; display: grid; grid-template-columns: repeat(auto-fit, minmax(120px, 1fr)); gap: 12px; }
dt { font-size: 12px; color: var(--muted); }
dd { margin: 0; font-size: 19px; }
p { margin: 0; font-size: 13px; }
.wide { overflow: hidden; }
.full { height: 16px; background: var(--line); }
.full span { display: block; height: 100%; }
.row { display: flex; justify-content: space-between; gap: 12px; padding: 6px 0; font-size: 13px; border-bottom: 1px solid var(--line); }
</style>

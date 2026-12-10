<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import LhButton from './LhButton.vue'
import LhChart from './LhChart.vue'
import LhSparkline from './LhSparkline.vue'
import { api } from '@/api/client'
import { useAuthStore } from '@/stores/auth'
import { fmtBytes, fmtRate, fmtSize, memPct } from '@/api/format'
import type { Metrics, Server } from '@/api/types'

const props = defineProps<{ server: Server }>()

const operator = useAuthStore().can('operator')
const canEnd = computed(() => operator.value && props.server.caps.includes('shell'))
const info = computed(() => props.server.info)
const d = computed(() => props.server.online ? info.value.detail ?? null : null)

const metrics = ref<Metrics>({ t: [], cpu: [], mem: [], rx: [], tx: [] })
const hover = ref<number | null>(null)
async function load() {
  const name = props.server.name
  try {
    const m = await api.metrics(name)
    if (name === props.server.name) metrics.value = m
  } catch { /* the server list reports connection problems */ }
}

watch(() => props.server.name, () => {
  metrics.value = { t: [], cpu: [], mem: [], rx: [], tx: [] }
  void load()
}, { immediate: true })
const timer = setInterval(load, 10000)
onBeforeUnmount(() => clearInterval(timer))

const mem = computed(() => {
  const total = info.value.mem_total || 1
  const used = info.value.mem_used
  const cache = d.value?.mem_cache ?? 0
  return { used: used / total * 100, cache: cache / total * 100, usedBytes: used, cacheBytes: cache, freeBytes: Math.max(0, total - used - cache) }
})
const hot = (pct: number, at = 85) => pct >= at ? 'var(--warn)' : 'var(--s1)'
</script>

<template>
  <div class="stats">
    <LhChart v-model:hover="hover" title="CPU" :t="metrics.t" :values="metrics.cpu">
      <div v-if="d" class="under">
        <div class="cores" role="img" :aria-label="`Busy per thread: ${d.cores.map((c) => c + '%').join(', ')}`">
          <div v-for="(c, i) in d.cores" :key="i" class="core" :title="`Thread ${i + 1}: ${c}%`">
            <span class="v"><span :style="{ height: Math.max(c, 2) + '%', background: hot(c) }" /></span>
            <span v-if="d.cores.length <= 16" class="n">{{ i + 1 }}</span>
          </div>
        </div>
        <dl class="facts">
          <div><dt>Load (1, 5, 15 min)</dt><dd>{{ d.load.map((l) => l.toFixed(2)).join('  ') }}</dd></div>
          <div><dt>Temperature</dt><dd :style="{ color: d.temp >= 85 ? 'var(--warn)' : undefined }">{{ d.temp ? `${Math.round(d.temp)} °C` : 'no sensor' }}</dd></div>
          <div><dt>Processes</dt><dd>{{ d.procs }}</dd></div>
          <div v-if="d.cpu_model"><dt>Processor</dt><dd class="text">{{ d.cpu_model }} · {{ d.cores.length }} threads</dd></div>
        </dl>
      </div>
    </LhChart>

    <LhChart v-model:hover="hover" title="Memory" :t="metrics.t" :values="metrics.mem">
      <div v-if="d" class="under">
        <div class="stack" aria-hidden="true"><span :style="{ width: mem.used + '%', background: hot(mem.used, 95) }" /><span :style="{ width: mem.cache + '%', background: 'var(--info)' }" /></div>
        <dl class="facts">
          <div><dt><i :style="{ background: hot(mem.used, 95) }" />In use by programs</dt><dd>{{ fmtBytes(mem.usedBytes) }}</dd></div>
          <div><dt><i style="background: var(--info)" />File cache, freed when needed</dt><dd>{{ fmtBytes(mem.cacheBytes) }}</dd></div>
          <div><dt><i style="background: var(--line)" />Unused</dt><dd>{{ fmtBytes(mem.freeBytes) }}</dd></div>
          <div><dt>Swap</dt><dd>{{ d.swap_total ? `${fmtBytes(d.swap_used)} of ${fmtBytes(d.swap_total)}` : 'none' }}</dd></div>
        </dl>
      </div>
    </LhChart>

    <p v-if="!d" class="card note muted">{{ server.online ? `${server.name}'s agent is too old to send the rest. Update it to see storage, network, programs and services.` : `${server.name} is offline.` }}</p>

    <template v-else>
      <section class="card" aria-label="Storage">
        <h2 class="bar-title">Storage</h2>
        <div class="pad">
          <div v-for="k in d.disks" :key="k.path">
            <div class="row"><span class="mono">{{ k.path }}</span><span class="mono">{{ Math.round(memPct(k.used, k.total) ?? 0) }}%</span></div>
            <div class="stack"><span :style="{ width: (memPct(k.used, k.total) ?? 0) + '%', background: hot(memPct(k.used, k.total) ?? 0, 90) }" /></div>
            <div class="muted small">{{ fmtBytes(k.used) }} of {{ fmtBytes(k.total) }} · {{ fmtBytes(k.total - k.used) }} free</div>
          </div>
          <p v-if="!d.disks.length" class="muted" style="margin: 0">No local disks found.</p>
          <dl class="facts"><div><dt>Reading</dt><dd>{{ fmtRate(d.disk_read) }}</dd></div><div><dt>Writing</dt><dd>{{ fmtRate(d.disk_write) }}</dd></div></dl>
        </div>
      </section>

      <section class="card" aria-label="Network">
        <h2 class="bar-title">Network</h2>
        <div class="pad">
          <div class="net"><div><div class="muted small">Download</div><div class="disp big">{{ fmtRate(d.net_rx) }}</div></div><LhSparkline v-if="metrics.rx.length > 1" :values="metrics.rx" :width="160" :height="48" /></div>
          <div class="net"><div><div class="muted small">Upload</div><div class="disp big">{{ fmtRate(d.net_tx) }}</div></div><LhSparkline v-if="metrics.tx.length > 1" :values="metrics.tx" :width="160" :height="48" color="var(--info)" /></div>
          <p class="muted small" style="margin: 0">Lines show up to the last hour, each on its own scale.</p>
        </div>
      </section>

      <section class="card" aria-label="Busiest programs">
        <h2 class="bar-title">Busiest programs</h2>
        <p class="muted small" style="margin: 0; padding: 12px 16px 0">CPU is a share of the whole computer. Memory is approximate.</p>
        <div class="pad two">
          <div v-for="col in [{ t: 'By CPU', list: d.top_cpu, f: (p: typeof d.top_cpu[number]) => `${p.cpu.toFixed(1)}%` }, { t: 'By memory', list: d.top_mem, f: (p: typeof d.top_cpu[number]) => fmtSize(p.mem) }]" :key="col.t">
            <h3 class="lbl">{{ col.t }}</h3>
            <div v-for="p in col.list" :key="p.name" class="row line"><span class="mono name" :title="p.name">{{ p.name }}<span v-if="p.count > 1" class="muted"> ×{{ p.count }}</span></span><span class="mono">{{ col.f(p) }}</span></div>
          </div>
        </div>
        <div v-if="canEnd" style="padding: 0 16px 14px"><LhButton size="sm" icon="list" :to="`/servers/${encodeURIComponent(server.name)}/tasks`">Open task manager</LhButton></div>
      </section>

      <section class="card" aria-label="Services">
        <h2 class="bar-title">Services</h2>
        <div class="pad">
          <template v-if="d.services">
            <div class="net" style="justify-content: flex-start; gap: 40px">
              <div><div class="muted small">Running</div><div class="disp big" style="color: var(--ok)">{{ d.services.running }}</div></div>
              <div><div class="muted small">Failed</div><div class="disp big" :style="{ color: d.services.failed_count ? 'var(--danger)' : undefined }">{{ d.services.failed_count }}</div></div>
            </div>
            <ul v-if="d.services.failed.length" class="failed mono"><li v-for="f in d.services.failed" :key="f">{{ f }}</li></ul>
            <div style="display: flex; flex-wrap: wrap; gap: 8px">
              <LhButton size="sm" icon="list" :to="`/servers/${encodeURIComponent(server.name)}/services`">View all services</LhButton>
              <LhButton v-if="d.services.failed_count" size="sm" icon="alert" :to="`/servers/${encodeURIComponent(server.name)}/services?show=failed`">See what failed</LhButton>
            </div>
          </template>
          <p v-else class="muted" style="margin: 0">This server doesn't use systemd, so there are no services to show.</p>
        </div>
      </section>
    </template>
  </div>
</template>

<style scoped>
.stats { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 440px), 1fr)); gap: 16px; align-items: stretch; }
.note { grid-column: 1 / -1; min-width: 0; }
.note { margin: 0; padding: 16px; }
.pad { padding: 14px 16px; display: flex; flex-direction: column; gap: 14px; }
.pad.two { display: grid; grid-template-columns: repeat(auto-fit, minmax(180px, 1fr)); gap: 14px 28px; }
.under { padding: 14px 16px; border-top: 1px solid var(--line); display: flex; flex-direction: column; gap: 14px; }
.small { font-size: 12px; }
.big { font-size: 20px; }
.cores { display: flex; gap: 4px; }
.core { flex: 1; min-width: 3px; text-align: center; }
.core .v { display: flex; align-items: flex-end; height: 44px; background: var(--hover); }
.core .v > span { display: block; width: 100%; }
.core .n { font: 400 11px 'JetBrains Mono', monospace; color: var(--muted); }
.facts { margin: 0; display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 190px), 1fr)); gap: 8px 24px; font-size: 13px; }
.facts > div { display: flex; flex-wrap: wrap; justify-content: space-between; gap: 0 12px; }
.facts dt { color: var(--muted); }
.facts dt i { display: inline-block; width: 9px; height: 9px; margin-right: 7px; }
.facts dd { margin: 0; font-family: 'JetBrains Mono', monospace; white-space: pre; }
.facts dd.text { white-space: normal; }
.stack { display: flex; height: 8px; margin: 4px 0; background: var(--line); overflow: hidden; }
.row { display: flex; justify-content: space-between; gap: 12px; font-size: 13px; }
.line { padding: 6px 0; border-bottom: 1px solid var(--line); }
.line:last-child { border-bottom: 0; }
.name { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
h3 { margin-bottom: 2px; }
.net { display: flex; justify-content: space-between; align-items: flex-end; gap: 16px; }
.failed { margin: 0; padding-left: 18px; font-size: 13px; color: var(--danger); overflow-wrap: anywhere; }
</style>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { RouterLink } from 'vue-router'
import LhPrompt from '@/components/LhPrompt.vue'
import LhIcon from '@/components/LhIcon.vue'
import LhButton from '@/components/LhButton.vue'
import LhStatus from '@/components/LhStatus.vue'
import LhStatTile from '@/components/LhStatTile.vue'
import LhMeter from '@/components/LhMeter.vue'
import ServerStats from '@/components/ServerStats.vue'
import { useServersStore } from '@/stores/servers'
import { useAuthStore } from '@/stores/auth'
import { fmtAgo, fmtBytes, fmtRate, fmtUptime, memPct, problems, serverStatus } from '@/api/format'
import type { Detail, Server } from '@/api/types'

const store = useServersStore()
const auth = useAuthStore()
const canShell = auth.can('operator')
const isOwner = auth.can('owner')
const stop = store.startPolling()
onBeforeUnmount(stop)

const filter = ref<'all' | 'online' | 'attention'>('all')
const query = ref('')

const needsAttention = (s: Server) => problems(s).length > 0
const online = computed(() => store.list.filter((s) => s.online))
const attention = computed(() => store.list.filter(needsAttention))
const avgCpu = computed(() => online.value.length ? online.value.reduce((a, s) => a + s.info.cpu, 0) / online.value.length : 0)
const memUsed = computed(() => online.value.reduce((a, s) => a + s.info.mem_used, 0))
const memTotal = computed(() => online.value.reduce((a, s) => a + s.info.mem_total, 0))

const rows = computed(() => {
  const q = query.value.trim().toLowerCase()
  return store.list
    .filter((s) => filter.value === 'all' || (filter.value === 'online' ? s.online : needsAttention(s)))
    .filter((s) => !q || s.name.toLowerCase().includes(q) || s.tags.some((t) => t.toLowerCase().includes(q)) || s.info.os.toLowerCase().includes(q))
})

// Totals over the servers that are online and report them.
const details = computed(() => online.value.flatMap((s) => s.info.detail ? [{ name: s.name, d: s.info.detail }] : []))
const sum = (f: (d: Detail) => number) => details.value.reduce((a, x) => a + f(x.d), 0)
const diskUsed = computed(() => sum((d) => d.disks.reduce((a, k) => a + k.used, 0)))
const diskTotal = computed(() => sum((d) => d.disks.reduce((a, k) => a + k.total, 0)))
const failed = computed(() => sum((d) => d.services?.failed_count ?? 0))
const hottest = computed(() => details.value.reduce<{ name: string; t: number } | null>((m, x) => x.d.temp > (m?.t ?? 0) ? { name: x.name, t: x.d.temp } : m, null))
const worstDisk = (s: Server) => s.online && s.info.detail?.disks.length ? Math.max(...s.info.detail.disks.map((k) => memPct(k.used, k.total) ?? 0)) : null

// The server whose details are open; until one is chosen, the first that needs attention.
const chosen = ref('')
const initial = ref('')
watch(online, (list) => {
  if (!list.some((s) => s.name === initial.value)) initial.value = (list.find(needsAttention) ?? list[0])?.name ?? ''
}, { immediate: true })
const selected = computed(() => online.value.find((s) => s.name === chosen.value) ?? online.value.find((s) => s.name === initial.value) ?? null)
</script>

<template>
  <header class="head">
    <div>
      <LhPrompt path="~/servers">Overview</LhPrompt>
      <p class="muted" style="margin: 6px 0 0">
        {{ store.list.length }} servers · {{ online.length }} online
        <span v-if="store.updatedAt"> · updated {{ fmtAgo(new Date(store.updatedAt).toISOString()) }}</span>
      </p>
    </div>
    <div style="display: flex; flex-wrap: wrap; gap: 10px">
    <label class="search">
      <LhIcon name="search" :size="16" />
      <input v-model="query" placeholder="Search servers, tags, OS" aria-label="Search servers">
    </label>
    <LhButton v-if="isOwner" variant="primary" icon="plus" to="/servers/new">Add server</LhButton>
    </div>
  </header>

  <p v-if="store.error" class="err" role="alert">{{ store.error }}</p>

  <section aria-label="Summary" class="tiles">
    <LhStatTile label="Servers online" :value="String(online.length)" :suffix="` / ${store.list.length}`"
      :sub="store.list.length - online.length ? `${store.list.length - online.length} offline` : 'all agents connected'" />
    <LhStatTile label="Average CPU" :value="`${Math.round(avgCpu)}%`" sub="online servers" :series="store.cpuHistory" />
    <LhStatTile label="Memory in use" :value="`${Math.round(memPct(memUsed, memTotal) ?? 0)}%`"
      :sub="`${fmtBytes(memUsed)} of ${fmtBytes(memTotal)}`" :series="store.memHistory" />
    <LhStatTile label="Storage used" :value="details.length ? `${Math.round(memPct(diskUsed, diskTotal) ?? 0)}%` : '—'"
      :sub="details.length ? `${fmtBytes(diskUsed)} of ${fmtBytes(diskTotal)}` : 'not reported yet'" />
    <LhStatTile label="Network" :value="details.length ? fmtRate(sum((d) => d.net_rx)) : '—'" :sub="details.length ? `downloading · ${fmtRate(sum((d) => d.net_tx))} up` : 'not reported yet'" />
    <LhStatTile label="Services running" :value="details.length ? String(sum((d) => d.services?.running ?? 0)) : '—'"
      :sub="details.length ? (failed ? `${failed} failed` : 'none failed') : 'not reported yet'" :tone="failed ? 'warn' : undefined" />
    <LhStatTile label="Hottest CPU" :value="hottest ? `${Math.round(hottest.t)} °C` : '—'" :sub="hottest?.name ?? 'no sensor found'" :tone="hottest && hottest.t >= 85 ? 'warn' : undefined" />
    <LhStatTile label="Needs attention" :value="String(attention.length)"
      :sub="attention.length ? attention.map((s) => `${s.name}: ${problems(s).join(', ')}`).join(' · ') : 'nothing right now'"
      :tone="attention.length ? 'warn' : undefined" />
  </section>

  <section aria-labelledby="srv" class="card">
    <div class="bar-title" style="padding: 6px 8px 6px 16px">
      <h2 id="srv" style="font: inherit">Servers</h2>
      <div class="seg" role="group" aria-label="Filter servers">
        <button class="btn btn-sm" :aria-pressed="filter === 'all'" @click="filter = 'all'">All {{ store.list.length }}</button>
        <button class="btn btn-sm" :aria-pressed="filter === 'online'" @click="filter = 'online'">Online {{ online.length }}</button>
        <button class="btn btn-sm" :aria-pressed="filter === 'attention'" @click="filter = 'attention'">Attention {{ attention.length }}</button>
      </div>
    </div>

    <div style="overflow-x: auto">
      <table class="t" style="min-width: 1080px">
        <thead>
          <tr>
            <th scope="col" class="lbl" style="width: 15%; text-align: left; padding: 14px 20px">Server</th>
            <th scope="col" class="lbl" style="width: 16%; text-align: left; padding: 14px 12px">Status</th>
            <th scope="col" class="lbl" style="width: 11%; text-align: left; padding: 14px 12px">OS</th>
            <th scope="col" class="lbl" style="width: 12%; text-align: left; padding: 14px 12px">CPU</th>
            <th scope="col" class="lbl" style="width: 12%; text-align: left; padding: 14px 12px">Memory</th>
            <th scope="col" class="lbl" style="width: 12%; text-align: left; padding: 14px 12px">Fullest disk</th>
            <th scope="col" class="lbl" style="width: 8%; text-align: right; padding: 14px 12px">Uptime</th>
            <th scope="col" class="lbl" style="width: 16%; text-align: right; padding: 14px 20px">Connect</th>
          </tr>
        </thead>
        <tbody>
          <tr v-if="!rows.length">
            <td colspan="8" class="muted" style="padding: 32px 20px; text-align: center">
              <template v-if="store.loading && !store.list.length">Loading servers…</template>
              <template v-else-if="!store.list.length">No agents have connected yet. Start <span class="mono">labhub-agent</span> on a server.</template>
              <template v-else>No servers match.</template>
            </td>
          </tr>
          <tr v-for="s in rows" :key="s.name">
            <th scope="row" style="text-align: left; padding: 14px 20px">
              <RouterLink :to="`/servers/${encodeURIComponent(s.name)}`" class="name">{{ s.name }}</RouterLink>
              <div class="muted" style="font-size: 12px; font-weight: 400">{{ s.tags.join(', ') || s.info.arch || '—' }}</div>
            </th>
            <td style="padding: 14px 12px"><LhStatus v-bind="serverStatus(s)" /></td>
            <td class="muted" style="padding: 14px 12px">{{ s.info.os || '—' }}</td>
            <td style="padding: 14px 12px"><LhMeter :value="s.online ? s.info.cpu : null" :label="`CPU ${s.name}`" /></td>
            <td style="padding: 14px 12px"><LhMeter :value="s.online ? memPct(s.info.mem_used, s.info.mem_total) : null" :label="`Memory ${s.name}`" /></td>
            <td style="padding: 14px 12px"><LhMeter :value="worstDisk(s)" :warn-at="90" :label="`Fullest disk on ${s.name}`" /></td>
            <td class="muted" style="padding: 14px 12px; text-align: right; font-variant-numeric: tabular-nums">{{ s.online ? fmtUptime(s.info.uptime) : '—' }}</td>
            <td style="padding: 10px 20px; text-align: right">
              <div v-if="s.online" style="display: flex; justify-content: flex-end; gap: 6px">
                <LhButton v-if="canShell && s.caps.includes('shell')" size="sm" icon="term" :to="`/terminal/${encodeURIComponent(s.name)}`">Shell</LhButton>
                <LhButton v-if="canShell && s.caps.includes('files')" size="sm" icon="folder" :to="`/files/${encodeURIComponent(s.name)}`">Files</LhButton>
              </div>
              <span v-else class="muted" style="font-size: 13px">Agent not connected</span>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </section>

  <section v-if="selected" aria-labelledby="det" style="display: flex; flex-direction: column; gap: 14px">
    <div style="display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 10px">
      <h2 id="det" style="font-size: 18px">{{ selected.name }} in detail</h2>
      <label v-if="online.length > 1" style="display: flex; align-items: center; gap: 10px; font-size: 13px">Server
        <select class="field" :value="selected.name" @change="chosen = ($event.target as HTMLSelectElement).value">
          <option v-for="s in online" :key="s.name" :value="s.name">{{ s.name }}</option>
        </select>
      </label>
    </div>
    <ServerStats :server="selected" />
  </section>
</template>

<style scoped>
.head { display: flex; flex-wrap: wrap; align-items: flex-end; justify-content: space-between; gap: 16px; }
.search { display: flex; align-items: center; gap: 8px; min-height: 44px; padding: 0 14px; background: var(--surface); border: 1px solid var(--line2); border-radius: 6px; color: var(--muted); }
.search input { background: transparent; border: 0; outline: none; color: var(--text); width: 240px; }
.tiles { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); gap: 16px; }
@media (max-width: 1100px) { .tiles { grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 12px; } }
.name { color: var(--text); text-decoration: none; font-weight: 600; }
.name:hover { text-decoration: underline; }
</style>

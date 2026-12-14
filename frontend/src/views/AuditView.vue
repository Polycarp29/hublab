<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import LhPrompt from '@/components/LhPrompt.vue'
import LhIcon from '@/components/LhIcon.vue'
import LhButton from '@/components/LhButton.vue'
import { api } from '@/api/client'
import { fmtTime } from '@/api/format'
import type { AuditEvent } from '@/api/types'

const PAGE = 50
const events = ref<AuditEvent[]>([])
const loading = ref(false)
const error = ref('')
const more = ref(false)
const search = ref('')
const user = ref('')
const server = ref('')
const event = ref('')
// must match the event names the backend writes (backend/internal/api, agentgw)
const kinds = ['login', 'shell', 'agent', 'files', 'power', 'sync', 'desktop', 'control', 'deploy', 'script', 'uptime', 'security', 'users']

async function load(append = false) {
  loading.value = true
  try {
    const before = append && events.value.length ? events.value[events.value.length - 1]!.id : undefined
    const page = await api.audit({ limit: PAGE, before, user: user.value, server: server.value, event: event.value })
    events.value = append ? [...events.value, ...page] : page
    more.value = page.length === PAGE
    error.value = ''
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Could not load audit log'
  } finally {
    loading.value = false
  }
}
onMounted(() => load())

const shown = computed(() => {
  const q = search.value.trim().toLowerCase()
  if (!q) return events.value
  return events.value.filter((e) => [e.details, e.ip, e.user, e.server].some((v) => v?.toLowerCase().includes(q)))
})

const tone = (e: AuditEvent) => /fail|denied|error/i.test(e.details) ? 'var(--danger)' : e.event === 'agent' ? 'var(--warn)' : 'var(--muted)'

function exportCsv() {
  const head = ['time', 'user', 'server', 'event', 'details', 'ip']
  const esc = (v: string) => `"${(v ?? '').replace(/"/g, '""')}"`
  const rows = shown.value.map((e) => [e.at, e.user, e.server, e.event, e.details, e.ip].map(esc).join(','))
  const blob = new Blob([[head.join(','), ...rows].join('\n')], { type: 'text/csv' })
  const a = document.createElement('a')
  a.href = URL.createObjectURL(blob)
  a.download = 'labhub-audit.csv'
  a.click()
  URL.revokeObjectURL(a.href)
}
</script>

<template>
  <header class="head">
    <div>
      <LhPrompt path="~/audit">Audit log</LhPrompt>
      <p class="muted" style="margin: 6px 0 0">Every sign-in, shell session and admin action.</p>
    </div>
    <LhButton icon="download" :disabled="!shown.length" @click="exportCsv">Export CSV</LhButton>
  </header>

  <form role="search" class="filters" @submit.prevent="load()">
    <label class="search"><LhIcon name="search" :size="16" /><input v-model="search" placeholder="Search details, IPs" aria-label="Search loaded events"></label>
    <label class="sr-only" for="f-user">User</label>
    <input id="f-user" v-model="user" class="field" placeholder="User" style="width: 140px">
    <label class="sr-only" for="f-server">Server</label>
    <input id="f-server" v-model="server" class="field" placeholder="Server" style="width: 160px">
    <label class="sr-only" for="f-event">Event</label>
    <select id="f-event" v-model="event" class="field">
      <option value="">All events</option>
      <option v-for="k in kinds" :key="k" :value="k">{{ k }}</option>
    </select>
    <LhButton type="submit" icon="filter">Apply</LhButton>
  </form>

  <p v-if="error" class="err" role="alert">{{ error }}</p>

  <div class="card" style="overflow-x: auto">
    <table class="t" style="min-width: 900px">
      <thead>
        <tr>
          <th scope="col" class="lbl" style="width: 16%; text-align: left; padding: 12px 12px 12px 20px">Time</th>
          <th scope="col" class="lbl" style="width: 11%; text-align: left; padding: 12px">User</th>
          <th scope="col" class="lbl" style="width: 13%; text-align: left; padding: 12px">Server</th>
          <th scope="col" class="lbl" style="width: 10%; text-align: left; padding: 12px">Event</th>
          <th scope="col" class="lbl" style="width: 38%; text-align: left; padding: 12px">Details</th>
          <th scope="col" class="lbl" style="width: 12%; text-align: right; padding: 12px 20px 12px 12px">Source</th>
        </tr>
      </thead>
      <tbody>
        <tr v-if="!shown.length">
          <td colspan="6" class="muted" style="padding: 32px 20px; text-align: center">{{ loading ? 'Loading…' : 'No events.' }}</td>
        </tr>
        <tr v-for="e in shown" :key="e.id">
          <td class="mono muted" style="padding: 12px 12px 12px 20px; font-size: 12px; white-space: nowrap">{{ fmtTime(e.at) }}</td>
          <th scope="row" style="text-align: left; padding: 12px; font-weight: 600">{{ e.user || 'system' }}</th>
          <td style="padding: 12px">{{ e.server || '—' }}</td>
          <td style="padding: 12px"><span class="chip" :style="{ color: tone(e) }">{{ e.event }}</span></td>
          <td style="padding: 12px" :style="{ color: tone(e) === 'var(--danger)' ? 'var(--danger)' : undefined }">{{ e.details }}</td>
          <td class="mono muted" style="padding: 12px 20px 12px 12px; font-size: 12px; text-align: right">{{ e.ip || '—' }}</td>
        </tr>
      </tbody>
    </table>
  </div>

  <div class="foot">
    <span class="muted">Showing {{ shown.length }} events</span>
    <LhButton v-if="more" size="sm" :disabled="loading" @click="load(true)">Load older</LhButton>
  </div>
</template>

<style scoped>
.head { display: flex; flex-wrap: wrap; align-items: flex-end; justify-content: space-between; gap: 16px; }
.filters { display: flex; flex-wrap: wrap; gap: 10px; align-items: center; }
.search { display: flex; align-items: center; gap: 8px; min-height: 44px; padding: 0 14px; background: var(--surface); border: 1px solid var(--line2); border-radius: 6px; color: var(--muted); flex: 1 1 240px; }
.search input { background: transparent; border: 0; outline: none; color: var(--text); width: 100%; }
.foot { display: flex; justify-content: space-between; align-items: center; gap: 12px; }
</style>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { RouterLink } from 'vue-router'
import LhIcon from '@/components/LhIcon.vue'
import LhPrompt from '@/components/LhPrompt.vue'
import type { IconName } from '@/components/icons'
import { api } from '@/api/client'
import { fmtAgo, fmtBytes, memPct } from '@/api/format'
import type { Server } from '@/api/types'

// How a Windows computer is, laid out as its Settings.
const props = defineProps<{ name: string }>()
const server = ref<Server | null>(null)
const error = ref('')
async function load() {
  const n = props.name
  try {
    const s = await api.server(n)
    if (n === props.name) { server.value = s; error.value = '' }
  } catch (e) {
    if (n === props.name) error.value = e instanceof Error ? e.message : 'Could not load this computer'
  }
}
watch(() => props.name, () => { server.value = null; void load() }, { immediate: true })
const timer = setInterval(load, 10000)
onBeforeUnmount(() => clearInterval(timer))

type Row = { icon: IconName; title: string; text: string; state: string; tone: 'ok' | 'warn' | 'bad' | '' }
const h = computed(() => server.value?.online ? server.value.info.detail?.health ?? null : null)
const looking = 'Still looking, or Windows won’t say'
const sections = computed(() => {
  const s = server.value, x = h.value
  if (!s || !x) return []
  const w = x.windows
  const row = (icon: IconName, title: string, text: string, state: string, tone: Row['tone'] = ''): Row => ({ icon, title, text, state, tone })
  const protection: Row[] = []
  protection.push(w && w.antivirus_on >= 0
    ? row('shield', 'Virus protection', [w.antivirus, w.list_age >= 0 && (w.list_age === 0 ? 'its list was updated today' : `its list is ${w.list_age} ${w.list_age === 1 ? 'day' : 'days'} old`)].filter(Boolean).join(', '), w.antivirus_on ? 'On' : 'Off', !w.antivirus_on ? 'bad' : w.list_age > 7 ? 'warn' : 'ok')
    : row('shield', 'Virus protection', looking, 'Not known'))
  if (w) protection.push(row('lock', 'Firewall', w.firewall < 0 ? looking : w.firewall ? 'On for every kind of network' : 'Off for at least one kind of network', w.firewall < 0 ? 'Not known' : w.firewall ? 'On' : 'Off', w.firewall < 0 ? '' : w.firewall ? 'ok' : 'bad'))
  protection.push(row('key', 'Sign-ins', x.failed_logins < 0 ? 'Only full admin may see them' : `${x.failed_logins || 'No'} failed in the last 24 hours`, x.failed_logins < 0 ? 'Not known' : x.failed_logins >= 50 ? 'Look into it' : 'Nothing unusual', x.failed_logins < 0 ? '' : x.failed_logins >= 50 ? 'bad' : 'ok'))
  protection.push(row('users', 'Signed in', x.users.map((u) => u.user + (u.from ? ` from ${u.from}` : '')).join(', ') || 'Nobody', ''))
  const open = x.ports.filter((p) => p.open)
  if (open.length) protection.push(row('wifi', 'Waiting for connections', [...new Set(open.map((p) => p.program || 'a program'))].slice(0, 8).join(', '), `${open.length} ${open.length === 1 ? 'port' : 'ports'}`))
  const updates = [x.updates < 0 ? row('sync', 'Windows Update', looking, 'Not known') : row('sync', 'Windows Update', x.updates ? `${x.updates} waiting${x.security > 0 ? `, ${x.security} for security` : ''}` : 'Everything is installed', x.updates ? 'Updates waiting' : 'Up to date', x.security > 0 ? 'warn' : x.updates ? '' : 'ok')]
  if (x.reboot) updates.push(row('power', 'Restart', 'Windows needs to restart to finish updating', 'Needed', 'warn'))
  const disks = (s.info.detail?.disks ?? []).map((k) => {
    const pct = memPct(k.used, k.total) ?? 0
    return row('disk', `Disk (${k.path})`, `${fmtBytes(k.total - k.used)} free of ${fmtBytes(k.total)}`, pct >= 90 ? 'Nearly full' : 'OK', pct >= 90 ? 'warn' : 'ok')
  })
  for (const k of x.smart) disks.push(row('disk', k.device || 'Disk', [k.model, k.temp && `${Math.round(k.temp)} °C`, k.worn && `${k.worn}% worn`].filter(Boolean).join(', ') || 'Checks itself', k.ok ? 'Healthy' : 'Failing', k.ok ? 'ok' : 'bad'))
  const power: Row[] = []
  if (x.power) power.push(row('power', 'Power', x.power.battery >= 0 ? `Battery at ${x.power.battery}%${!x.power.mains && x.power.minutes >= 0 ? `, about ${x.power.minutes} min left` : ''}` : '', x.power.mains ? 'Plugged in' : 'On battery', x.power.mains ? 'ok' : 'warn'))
  power.push(row('wifi', 'Network', x.gateway >= 0 ? `The router answers in ${x.gateway < 10 ? x.gateway.toFixed(1) : Math.round(x.gateway)} ms` : 'The router doesn’t answer', ''))
  return [{ key: 'update', icon: 'sync' as IconName, label: 'Windows Update', rows: updates }, { key: 'protect', icon: 'shield' as IconName, label: 'Protection', rows: protection }, { key: 'disk', icon: 'disk' as IconName, label: 'Storage', rows: disks }, { key: 'power', icon: 'power' as IconName, label: 'Power and network', rows: power }]
})
const events = computed(() => h.value?.windows?.events ?? [])
const at = ref('')
const shown = computed(() => sections.value.filter((s) => !at.value || s.key === at.value))
const color = (t: Row['tone']) => t === 'ok' ? 'var(--ok)' : t === 'warn' ? 'var(--warn)' : t === 'bad' ? 'var(--danger)' : 'var(--muted)'
</script>

<template>
  <nav aria-label="Breadcrumb" class="crumbs"><RouterLink :to="`/servers/${encodeURIComponent(name)}`">{{ name }}</RouterLink><LhIcon name="chevr" :size="14" /><span aria-current="page">Settings</span></nav>
  <LhPrompt :path="`~/servers/${name}/health`">Settings</LhPrompt>
  <p v-if="error" class="err" role="alert" style="margin: 0">{{ error }}</p>
  <p v-else-if="!server" class="muted">Loading…</p>
  <p v-else-if="!h" class="muted">{{ server.online ? 'Looking at this computer. This takes up to a minute.' : `${name} is offline.` }}</p>
  <div v-else class="set">
    <nav class="menu-side" aria-label="Settings">
      <div class="me"><img src="/icons/win/pc.svg" width="44" height="44" alt=""><span><b>{{ name }}</b><small class="muted">{{ server?.info.os }}</small></span></div>
      <button type="button" :class="{ on: !at }" :aria-pressed="!at" @click="at = ''"><LhIcon name="home" :size="17" />Health</button>
      <button v-for="s in sections" :key="s.key" type="button" :class="{ on: at === s.key }" :aria-pressed="at === s.key" @click="at = s.key"><LhIcon :name="s.icon" :size="17" />{{ s.label }}</button>
      <button type="button" :class="{ on: at === 'events' }" :aria-pressed="at === 'events'" @click="at = 'events'"><LhIcon name="alert" :size="17" />Problems</button>
    </nav>
    <div class="rows">
      <section v-for="s in shown" :key="s.key" :aria-label="s.label">
        <h2>{{ s.label }}</h2>
        <div v-for="(r, i) in s.rows" :key="i" class="row card"><LhIcon :name="r.icon" :size="20" /><div><div>{{ r.title }}</div><small class="muted">{{ r.text }}</small></div><span :style="{ color: color(r.tone) }">{{ r.state }}</span></div>
      </section>
      <section v-if="!at || at === 'events'" aria-label="Problems">
        <h2>Problems in the last week</h2>
        <p v-if="!events.length" class="muted" style="margin: 0">Windows has noted none, or hasn't been asked yet. Labhub asks every half hour.</p>
        <div v-for="(e, i) in events" :key="i" class="row card"><LhIcon name="alert" :size="20" :style="{ color: e.critical ? 'var(--danger)' : 'var(--warn)' }" /><div><div>{{ e.text || 'No description' }}</div><small class="muted">{{ e.source }} · {{ e.log }}</small></div><span class="muted">{{ fmtAgo(new Date(e.time * 1000).toISOString()) }}</span></div>
      </section>
    </div>
  </div>
</template>

<style scoped>
.crumbs { display: flex; align-items: center; gap: 6px; color: var(--muted); }
.crumbs a { color: var(--muted); }
.set { display: flex; flex-wrap: wrap; gap: 24px; align-items: flex-start; }
.menu-side { flex: 1 1 200px; max-width: 250px; display: flex; flex-direction: column; gap: 2px; }
.me { display: flex; align-items: center; gap: 12px; padding: 4px 8px 14px; overflow-wrap: anywhere; }
.me small { display: block; font-size: 12px; }
.menu-side button { min-height: 40px; padding: 0 12px; display: flex; align-items: center; gap: 12px; border: 0; border-radius: 4px; background: transparent; text-align: left; font-size: 13px; cursor: pointer; }
.menu-side button:hover { background: var(--hover); }
.menu-side button.on { background: var(--accent-soft); }
.rows { flex: 999 1 400px; min-width: 0; display: flex; flex-direction: column; gap: 22px; }
section { display: flex; flex-direction: column; gap: 5px; }
h2 { margin-bottom: 4px; font-size: 15px; }
.row { min-height: 60px; padding: 8px 18px; display: flex; align-items: center; gap: 18px; border-radius: 4px; }
.row > div { flex: 1; min-width: 0; overflow-wrap: anywhere; }
.row small { font-size: 12px; }
.row > span { flex: none; font-size: 13px; }
</style>

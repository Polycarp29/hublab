<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import ControlNote from '@/components/ControlNote.vue'
import LhButton from '@/components/LhButton.vue'
import LhModal from '@/components/LhModal.vue'
import LhIcon from '@/components/LhIcon.vue'
import LhPrompt from '@/components/LhPrompt.vue'
import LhStatus from '@/components/LhStatus.vue'
import { api } from '@/api/client'
import { useAuthStore } from '@/stores/auth'
import { isWindowsName } from '@/desk/skin'
import type { Control, Service } from '@/api/types'

const props = defineProps<{ name: string }>()
const route = useRoute()
const router = useRouter()

const win = computed(() => isWindowsName(props.name))
const list = ref<Service[] | null>(null)
const error = ref('')
const query = ref('')

const filters = [
  { key: 'running', label: 'Running', is: (s: Service) => s.sub === 'running' },
  { key: 'failed', label: 'Failed', is: (s: Service) => s.active === 'failed' },
  { key: 'stopped', label: 'Not running', is: (s: Service) => s.sub !== 'running' && s.active !== 'failed' },
  { key: 'all', label: 'All', is: () => true },
]
// Kept in the address, so Back and reload remember it.
const filter = computed(() => filters.find((f) => f.key === route.query.show) ?? filters[0]!)
const pick = (key: string) => router.replace({ query: { show: key } })
const count = (f: typeof filters[number]) => list.value ? list.value.filter(f.is).length : ''

const rows = computed(() => {
  const q = query.value.trim().toLowerCase()
  return (list.value ?? []).filter(filter.value.is)
    .filter((s) => !q || s.name.toLowerCase().includes(q) || s.desc.toLowerCase().includes(q))
    .sort((a, b) => win.value ? (a.desc || a.name).localeCompare(b.desc || b.name) : a.name.localeCompare(b.name))
})

function chip(s: Service): { state: 'online' | 'warn' | 'offline'; label: string } {
  if (s.active === 'failed') return { state: 'warn', label: 'Failed' }
  if (s.sub === 'running') return { state: 'online', label: 'Running' }
  // Not running is normal for services that only do one job at start-up.
  return { state: 'offline', label: s.sub === 'exited' ? 'Finished' : s.active === 'activating' ? 'Starting' : 'Stopped' }
}

async function load() {
  const name = props.name
  try {
    const l = await api.services(name)
    if (name !== props.name) return
    list.value = l
    error.value = ''
  } catch (e) {
    if (name === props.name) error.value = e instanceof Error ? e.message : 'Could not load the services'
  }
}
// ---- start, stop, restart ----

type Action = 'start' | 'stop' | 'restart'
const operator = useAuthStore().can('operator')
const control = ref<Control | null>(null)
async function loadControl() {
  const name = props.name
  control.value = null
  if (!operator.value) return
  try {
    const c = await api.control(name)
    if (name === props.name) control.value = c
  } catch { /* an older agent, or a server whose terminal is off: no buttons */ }
}
// As the agent has it: it refuses these in any case.
const vital = ['labhub-agent', 'rpcss', 'rpceptmapper', 'dcomlaunch', 'lsm', 'samss', 'plugplay', 'power', 'profsvc', 'eventlog', 'brokerinfrastructure', 'systemeventsbroker', 'schedule', 'cryptsvc', 'keyiso', 'vaultsvc', 'dhcp', 'dnscache', 'nsi', 'netprofm', 'nlasvc', 'wlansvc', 'dot3svc', 'bfe', 'mpssvc', 'tailscale']
const untouchable = (s: Service) => win.value ? s.sub === 'running' && vital.includes(s.name.toLowerCase()) || s.start === 'disabled' : /^(labhub-|systemd-|dbus|polkit|user@|user-runtime-dir@|init)/.test(s.name)
const noStop = (s: Service) => ['ssh', 'sshd', 'NetworkManager', 'networking', 'wpa_supplicant', 'tailscaled', 'netplan-wpa', 'wicked'].includes(s.name)
const can = (s: Service) => !!control.value && !untouchable(s) && (s.user || control.value.all)
const startWords: Record<string, string> = { auto: 'Automatic', manual: 'Manual', disabled: 'Disabled' }
const key = (s: Service) => `${s.name} ${s.user}`
const busy = ref('') // key of the service being changed
const said = ref<{ text: string; bad: boolean } | null>(null)
const asking = ref<{ s: Service; action: Action } | null>(null)
async function act(s: Service, action: Action) {
  asking.value = null
  if (busy.value) return
  busy.value = key(s)
  said.value = null
  try {
    await api.controlService(props.name, s, action)
    said.value = { text: `${s.name} was ${action === 'start' ? 'started' : action === 'stop' ? 'stopped' : 'restarted'}.`, bad: false }
  } catch (e) {
    said.value = { text: `${s.name}: ${e instanceof Error ? e.message : 'that did not work'}`, bad: true }
  } finally {
    busy.value = ''
    void load()
  }
}

watch(() => props.name, () => { asking.value = said.value = null; void loadControl() }, { immediate: true })
watch(() => props.name, () => { list.value = null; error.value = ''; void load() }, { immediate: true })
const timer = setInterval(load, 10000)
onBeforeUnmount(() => clearInterval(timer))
</script>

<template>
  <nav aria-label="Breadcrumb" class="crumbs">
    <RouterLink to="/">Overview</RouterLink><LhIcon name="chevr" :size="14" />
    <RouterLink :to="`/servers/${encodeURIComponent(name)}`">{{ name }}</RouterLink><LhIcon name="chevr" :size="14" /><span aria-current="page">Services</span>
  </nav>
  <header class="head">
    <LhPrompt :path="`~/servers/${name}/services`">Services</LhPrompt>
    <input v-model="query" class="field search" placeholder="Search services" aria-label="Search services">
  </header>

  <p v-if="error" class="err" role="alert" style="margin: 0">{{ error }}<template v-if="list"> · showing the last list</template></p>

  <p v-if="said" :role="said.bad ? 'alert' : 'status'" style="margin: 0" :style="{ color: said.bad ? 'var(--danger)' : 'var(--ok)' }">{{ said.text }}</p>
  <ControlNote v-if="control" :windows="win" :control="control" :server="name" />

  <section v-if="list || !error" class="card" aria-label="Services">
    <div class="bar-title" style="padding: 6px 8px 6px 16px">
      <h2 style="font: inherit">{{ name }}</h2>
      <div class="seg" role="group" aria-label="Filter services">
        <button v-for="f in filters" :key="f.key" class="btn btn-sm" :aria-pressed="filter.key === f.key" @click="pick(f.key)">{{ f.label }} {{ count(f) }}</button>
      </div>
    </div>
    <p v-if="!list" class="muted msg">Loading services…</p>
    <p v-else-if="!rows.length" class="muted msg">{{ query ? 'No services match.' : filter.key === 'failed' ? 'Nothing has failed.' : 'No services here.' }}</p>
    <div v-else style="position: relative; overflow-x: auto">
      <table class="t" style="min-width: 680px">
        <thead><tr><th scope="col" class="lbl" style="width: 32%">Service</th><th scope="col" class="lbl" style="width: 16%">State</th><th scope="col" class="lbl">{{ win ? 'Service name' : 'What it is' }}</th><th scope="col" class="lbl" style="width: 11%">{{ win ? 'Starts' : 'Belongs to' }}</th><th v-if="control" scope="col" style="width: 190px"><span class="sr-only">Actions</span></th></tr></thead>
        <tbody>
          <tr v-for="s in rows" :key="s.name + s.user">
            <th scope="row" class="mono">{{ win ? s.desc || s.name : s.name }}</th>
            <td><LhStatus v-bind="chip(s)" /></td>
            <td class="muted">{{ win ? s.name : s.desc }}</td>
            <td class="muted">{{ win ? startWords[s.start ?? ''] ?? '—' : s.user ? 'User' : 'System' }}</td>
            <td v-if="control" class="acts">
              <span v-if="busy === key(s)" class="muted">Working…</span>
              <template v-else-if="can(s)">
                <template v-if="s.sub === 'running'">
                  <LhButton size="sm" :disabled="!!busy" :aria-label="`Restart ${s.name}`" @click="asking = { s, action: 'restart' }">Restart</LhButton>
                  <LhButton v-if="!noStop(s)" size="sm" variant="danger" :disabled="!!busy" :aria-label="`Stop ${s.name}`" @click="asking = { s, action: 'stop' }">Stop</LhButton>
                </template>
                <LhButton v-else size="sm" :disabled="!!busy" :aria-label="`Start ${s.name}`" @click="act(s, 'start')">Start</LhButton>
              </template>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </section>

  <LhModal v-if="asking" :title="`${asking.action === 'stop' ? 'Stop' : 'Restart'} ${asking.s.name}?`" @close="asking = null">
    <p style="margin: 0"><b>{{ asking.s.desc || asking.s.name }}</b> on <b>{{ name }}</b> will {{ asking.action === 'stop' ? 'stop, along with anything that needs it' : 'be interrupted for a moment' }}.</p>
    <p v-if="asking.action === 'stop'" class="muted" style="margin: 0">If it normally starts by itself, it will again when {{ name }} restarts.</p>
    <div style="display: flex; justify-content: flex-end; gap: 8px; margin-top: 8px">
      <LhButton autofocus @click="asking = null">Cancel</LhButton>
      <LhButton variant="danger" @click="act(asking.s, asking.action)">{{ asking.action === 'stop' ? 'Stop it' : 'Restart it' }}</LhButton>
    </div>
  </LhModal>
</template>

<style scoped>
.crumbs { display: flex; flex-wrap: wrap; align-items: center; gap: 6px; color: var(--muted); }
.crumbs a { color: var(--muted); text-decoration: none; }
.crumbs a:hover { color: var(--text); }
.crumbs span { color: var(--text); font-weight: 500; }
.head { display: flex; flex-wrap: wrap; align-items: flex-end; justify-content: space-between; gap: 16px; }
.search { width: min(100%, 300px); }
.seg { flex-wrap: wrap; }
.acts { white-space: nowrap; text-align: right; }
.acts > * + * { margin-left: 6px; }
.msg { margin: 0; padding: 32px 20px; text-align: center; }
th, td { text-align: left; padding: 10px 16px; font-weight: 400; overflow-wrap: anywhere; }
</style>

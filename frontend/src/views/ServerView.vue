<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { RouterLink, useRouter } from 'vue-router'
import LhModal from '@/components/LhModal.vue'
import LhIcon from '@/components/LhIcon.vue'
import LhButton from '@/components/LhButton.vue'
import LhStatus from '@/components/LhStatus.vue'
import WinMonitor from '@/components/WinMonitor.vue'
import { isWindows, winSkin } from '@/desk/skin'
import ServerStats from '@/components/ServerStats.vue'
import { useServersStore } from '@/stores/servers'
import { useAuthStore } from '@/stores/auth'
import { api, ApiError } from '@/api/client'
import { fmtAgo, fmtBytes, fmtUptime, memPct, serverStatus } from '@/api/format'
import type { Server } from '@/api/types'

const props = defineProps<{ name: string }>()
const store = useServersStore()
const auth = useAuthStore()
const canShell = auth.can('operator')
const isOwner = auth.can('owner')
const router = useRouter()

// Remove server (owner): inline confirm, then the hub forgets it and cuts its agent off.
const confirming = ref(false)
const removing = ref(false)
async function removeServer() {
  removing.value = true
  try {
    await api.deleteServer(props.name)
    await router.push('/')
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Could not remove the server'
    removing.value = false
    confirming.value = false
  }
}

const updating = ref(false)
async function updateAgent() {
  updating.value = false
  try { await api.updateAgent(props.name) } catch (e) { error.value = e instanceof Error ? e.message : 'Could not update the agent' }
}

// Power on (Wake-on-LAN). The machine never confirms, so we wait for its agent to connect.
const WAKE_WAIT_MS = 3 * 60_000
const waking = ref<'' | 'sending' | 'waiting' | 'timeout'>('')
const powerError = ref('')
let wakeTimer: ReturnType<typeof setTimeout> | null = null
function resetWake() {
  if (wakeTimer) clearTimeout(wakeTimer)
  wakeTimer = null
  waking.value = ''
}
async function powerOn() {
  const name = props.name
  resetWake()
  powerError.value = ''
  waking.value = 'sending'
  try {
    await api.wakeServer(name)
    if (name !== props.name) return
    waking.value = 'waiting'
    wakeTimer = setTimeout(() => { waking.value = 'timeout' }, WAKE_WAIT_MS)
  } catch (e) {
    if (name !== props.name) return
    waking.value = ''
    powerError.value = e instanceof Error ? e.message : 'Could not power on the server'
  }
}

// MAC address (owner): typed by hand when the agent hasn't reported one.
const editingMac = ref(false)
const macInput = ref('')
const savingMac = ref(false)
function editMac() {
  macInput.value = server.value?.mac ?? ''
  powerError.value = ''
  editingMac.value = true
}
async function saveMac() {
  savingMac.value = true
  powerError.value = ''
  try {
    await api.setServerMac(props.name, macInput.value.trim())
    editingMac.value = false
    await load()
  } catch (e) {
    powerError.value = e instanceof Error ? e.message : 'Could not save the MAC address'
  } finally {
    savingMac.value = false
  }
}

const server = ref<Server | null>(null)
const error = ref('')
const notFound = ref(false)

async function load() {
  try {
    const s = await store.get(props.name)
    server.value = s
    if (s.online) resetWake()
    error.value = ''
  } catch (e) {
    if (e instanceof ApiError && e.status === 404) notFound.value = true
    else error.value = e instanceof Error ? e.message : 'Could not load server'
  }
}

let timer: ReturnType<typeof setInterval> | null = null
watch(() => props.name, () => {
  server.value = null
  notFound.value = false
  resetWake()
  editingMac.value = false
  powerError.value = ''
  void load()
}, { immediate: true })
timer = setInterval(load, 10000)
onBeforeUnmount(() => { if (timer) clearInterval(timer); resetWake() })

const has = (f: string) => !server.value?.info.features || server.value.info.features.includes(f)
const full = computed(() => server.value?.info.user === 'root' || (!!server.value && isWindows(server.value) && server.value.info.user === 'SYSTEM'))
const mem = computed(() => server.value ? memPct(server.value.info.mem_used, server.value.info.mem_total) : null)
const status = computed(() => server.value ? serverStatus(server.value) : null)
</script>

<template>
  <nav aria-label="Breadcrumb" class="crumbs">
    <RouterLink to="/">Overview</RouterLink><LhIcon name="chevr" :size="14" /><span aria-current="page">{{ name }}</span>
  </nav>

  <div v-if="notFound" class="card" style="padding: 32px">
    <h1 style="font-size: 22px">Server not found</h1>
    <p class="muted">No agent named <span class="mono">{{ name }}</span> has connected to this hub.</p>
    <LhButton to="/">Back to overview</LhButton>
  </div>

  <template v-else-if="server">
    <header class="head">
      <div style="display: flex; align-items: center; gap: 16px">
        <span v-if="!winSkin" class="badge"><LhIcon name="server" :size="26" /></span>
        <div>
          <div style="display: flex; align-items: center; gap: 10px; flex-wrap: wrap">
            <h1 style="font-size: 28px">{{ server.name }}</h1>
            <LhStatus v-if="status" v-bind="status" />
            <span v-for="t in server.tags" :key="t" class="chip">{{ t }}</span>
          </div>
          <div class="muted" style="margin-top: 4px">
            {{ server.info.os || 'Unknown OS' }} · {{ server.info.arch }} · agent {{ server.info.version }}
            <template v-if="server.online"> · up {{ fmtUptime(server.info.uptime) }}</template>
          </div>
        </div>
      </div>
      <div style="display: flex; flex-wrap: wrap; gap: 8px">
        <LhButton v-if="canShell && server.online && server.caps.includes('shell')" variant="primary" icon="term" :to="`/terminal/${encodeURIComponent(server.name)}`">Open shell</LhButton>
        <LhButton v-if="canShell && !server.online && server.wake_macs.length" variant="primary" icon="power"
          :disabled="waking === 'sending' || waking === 'waiting'" @click="powerOn">{{ waking === 'sending' || waking === 'waiting' ? 'Powering on…' : 'Power on' }}</LhButton>
        <LhButton v-if="isOwner && !server.online && !server.wake_macs.length" icon="power" @click="editMac">Set up power on</LhButton>
        <LhButton v-if="canShell && server.online && server.caps.includes('files')" icon="folder" :to="`/files/${encodeURIComponent(server.name)}`">Files</LhButton>
        <LhButton v-if="canShell && server.online && server.caps.includes('shell') && has('containers')" icon="archive" :to="`/servers/${encodeURIComponent(server.name)}/containers`">Containers</LhButton>
        <LhButton v-if="canShell && server.online && server.caps.includes('desktop') && has('desktop')" icon="monitor" :to="`/desktop/${encodeURIComponent(server.name)}`">Desktop</LhButton>
        <LhButton v-if="!winSkin && isWindows(server) && server.online" icon="shield" :to="`/servers/${encodeURIComponent(server.name)}/health`">Health</LhButton>
        <LhButton v-if="isOwner && !confirming" variant="danger" icon="x" @click="confirming = true">Remove</LhButton>
      </div>
    </header>

    <p v-if="waking === 'waiting'" class="muted" role="status" style="margin: 0">Wake signal sent. Waiting for {{ server.name }} to start and connect. This can take a few minutes.</p>
    <p v-else-if="waking === 'timeout'" class="err" role="alert">{{ server.name }} hasn't connected after 3 minutes. Check that Wake-on-LAN is turned on in its BIOS, that it's plugged into the network by cable, and that its agent starts at boot.</p>

    <form v-if="editingMac" class="card confirm" style="border-color: var(--line2)" @submit.prevent="saveMac">
      <div style="flex: 1; min-width: 260px">
        <label for="mac" style="font-weight: 600">MAC address of {{ server.name }}</label>
        <p class="muted" style="margin: 4px 0 8px">Its wired network card, shown by <span class="mono">ip link</span>. Leave empty to use what the agent reports.</p>
        <input id="mac" v-model="macInput" class="field mono" placeholder="3c:52:82:aa:bb:cc" autocomplete="off" spellcheck="false">
      </div>
      <div style="display: flex; gap: 8px">
        <LhButton @click="editingMac = false">Cancel</LhButton>
        <LhButton type="submit" variant="primary" :disabled="savingMac">{{ savingMac ? 'Saving…' : 'Save' }}</LhButton>
      </div>
    </form>
    <p v-if="powerError" class="err" role="alert">{{ powerError }}</p>

    <div v-if="confirming" class="card confirm" role="alertdialog" aria-labelledby="rm-title">
      <div>
        <h2 id="rm-title" style="font-size: 16px">Remove {{ server.name }}?</h2>
        <p class="muted" style="margin: 4px 0 0">Its agent is disconnected now and its secret stops working. To add it back, enroll it again with a new join token. Its sync jobs are deleted too.</p>
      </div>
      <div style="display: flex; gap: 8px">
        <LhButton @click="confirming = false">Cancel</LhButton>
        <LhButton variant="danger" :disabled="removing" @click="removeServer">{{ removing ? 'Removing…' : 'Remove server' }}</LhButton>
      </div>
    </div>

    <LhModal v-if="updating" title="Update the agent now?" @close="updating = false">
      <p style="margin: 0">Terminals and the remote desktop on {{ server.name }} will be closed, and what runs in them ends.</p>
      <div style="display: flex; justify-content: flex-end; gap: 8px"><LhButton autofocus @click="updating = false">Cancel</LhButton><LhButton variant="primary" @click="updateAgent">Update</LhButton></div>
    </LhModal>
    <p v-if="error" class="err" role="alert">{{ error }}</p>

    <WinMonitor v-if="winSkin && server.online" :server="server" />
    <ServerStats v-else :server="server" />

    <div class="grid">
      <section class="card" aria-labelledby="sys">
        <h2 id="sys" class="bar-title">System</h2>
        <dl style="margin: 0; padding: 4px 16px">
          <div class="kv"><dt>Hostname</dt><dd>{{ server.info.hostname || '—' }}</dd></div>
          <div class="kv"><dt>OS</dt><dd>{{ server.info.os || '—' }}</dd></div>
          <div class="kv"><dt>Architecture</dt><dd>{{ server.info.arch || '—' }}</dd></div>
          <div class="kv"><dt>Memory</dt><dd>{{ fmtBytes(server.info.mem_used) }} of {{ fmtBytes(server.info.mem_total) }}<template v-if="mem != null"> · {{ Math.round(mem) }}%</template></dd></div>
          <div class="kv"><dt>MAC address</dt><dd><span class="mono">{{ server.wake_macs.join(', ') || '—' }}</span> <a v-if="isOwner" href="#" style="margin-left: 8px" @click.prevent="editMac">Edit</a></dd></div>
          <div v-if="server.info.user" class="kv"><dt>Labhub's access</dt><dd :style="{ color: full ? 'var(--warn)' : undefined }">{{ full ? `Full admin (${server.info.user})` : `Limited to the user ${server.info.user}` }}</dd></div>
          <div class="kv"><dt>Agent</dt><dd>{{ server.agent_update === 'manual' ? 'Old: install it again to bring it up to date' : server.agent_update === 'waiting' ? 'Updates when nothing is running' : server.info.build ? 'Up to date' : server.info.version }}
            <a v-if="isOwner && server.agent_update === 'waiting'" href="#" style="margin-left: 8px" @click.prevent="updating = true">Update now</a></dd></div>
          <div class="kv"><dt>Last seen</dt><dd>{{ fmtAgo(server.last_seen) }}</dd></div>
          <div class="kv"><dt>Allowed</dt><dd>{{ server.caps.length ? server.caps.join(', ') : 'nothing' }}</dd></div>
        </dl>
      </section>
      <section class="card" aria-labelledby="ses">
        <h2 id="ses" class="bar-title">Sessions</h2>
        <div style="padding: 16px; display: flex; flex-direction: column; gap: 12px">
        <p style="margin: 0">{{ server.sessions }} open shell {{ server.sessions === 1 ? 'session' : 'sessions' }}</p>
        <p class="muted" style="margin: 0; font-size: 13px; line-height: 1.5">Sessions are written to the audit log. Ending a session kills its shell on the server.</p>
        <RouterLink to="/audit" style="font-size: 13px; font-weight: 500">View audit log</RouterLink>
        </div>
      </section>
    </div>
  </template>

  <p v-else-if="error" class="err" role="alert">{{ error }}</p>
  <p v-else class="muted">Loading {{ name }}…</p>
</template>

<style scoped>
.crumbs { display: flex; align-items: center; gap: 6px; color: var(--muted); }
.crumbs a { color: var(--muted); text-decoration: none; }
.crumbs a:hover { color: var(--text); }
.crumbs span { color: var(--text); font-weight: 500; }
.head { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 16px; }
.badge { width: 52px; height: 52px; border-radius: 8px; background: var(--surface); border: 1px solid var(--line2); color: var(--text); display: inline-flex; align-items: center; justify-content: center; }
.grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(340px, 1fr)); gap: 16px; }
.kv { display: flex; justify-content: space-between; gap: 12px; padding: 10px 0; border-bottom: 1px solid var(--line); }
.kv:last-child { border-bottom: 0; }
.kv dt { color: var(--muted); }
.kv dd { margin: 0; text-align: right; }
.confirm { padding: 16px 20px; display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 16px; border-color: var(--danger-line); }
</style>

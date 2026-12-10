<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import RFB from '@novnc/novnc'
import LhPrompt from '@/components/LhPrompt.vue'
import LhButton from '@/components/LhButton.vue'
import LhModal from '@/components/LhModal.vue'
import { api, ApiError, desktopUrl } from '@/api/client'
import { useServersStore } from '@/stores/servers'
import { useAuthStore } from '@/stores/auth'

const NOT_INSTALLED = 412

const route = useRoute()
const router = useRouter()
const store = useServersStore()
const allowed = useAuthStore().can('operator')
onBeforeUnmount(store.startPolling())

const server = computed(() => typeof route.params.name === 'string' ? route.params.name : '')
const choices = computed(() => store.list.filter((s) => s.online && s.caps.includes('desktop')))
const pick = ref('')

const state = ref<'idle' | 'connecting' | 'open' | 'closed' | 'missing'>('idle')
const error = ref('')
const screen = ref<HTMLDivElement | null>(null)
const frame = ref<HTMLElement | null>(null)
let rfb: RFB | null = null
let attempt = 0 // newer attempts and disconnects cancel older ones

async function connect() {
  disconnect()
  if (!server.value || !allowed.value) return
  const mine = ++attempt
  state.value = 'connecting'
  error.value = ''
  try {
    await api.startDesktop(server.value)
  } catch (e) {
    if (mine !== attempt) return
    if (e instanceof ApiError && e.status === NOT_INSTALLED) {
      state.value = 'missing'
    } else {
      state.value = 'closed'
      error.value = e instanceof Error ? e.message : 'Could not start the remote desktop'
    }
    return
  }
  await nextTick()
  if (mine !== attempt || !screen.value) return
  const r = new RFB(screen.value, desktopUrl(server.value))
  rfb = r
  r.background = '#000000'
  r.scaleViewport = true
  r.resizeSession = true // the remote screen takes the size of this one
  r.addEventListener('connect', () => {
    if (rfb !== r) return
    state.value = 'open'
    r.focus()
  })
  r.addEventListener('clipboard', (e) => {
    if (rfb === r) clip.value = e.detail.text
  })
  r.addEventListener('disconnect', () => {
    if (rfb !== r) return
    rfb = null
    error.value = state.value === 'connecting' ? 'Could not connect to the remote desktop.' : 'The remote desktop was disconnected.'
    state.value = 'closed'
  })
}

function disconnect() {
  attempt++
  const r = rfb
  rfb = null
  r?.disconnect()
  state.value = 'idle'
}

function leave() {
  disconnect()
  void router.push('/desktop')
}

watch([server, allowed], ([name]) => { if (name) void connect(); else disconnect() }, { immediate: true })
onBeforeUnmount(disconnect)

// ---- toolbar ----

const clip = ref('')
const showClip = ref(false)
function sendClip() {
  rfb?.clipboardPasteFrom(clip.value)
  showClip.value = false
  rfb?.focus()
}

function fullscreen() {
  if (document.fullscreenElement) void document.exitFullscreen()
  else void frame.value?.requestFullscreen()
  rfb?.focus()
}

const keep = ref(false)
const saving = ref(false)
watch(() => store.list.find((s) => s.name === server.value)?.desktop_keep, (k) => { if (k !== undefined && !saving.value) keep.value = k }, { immediate: true })
async function saveKeep() {
  saving.value = true
  try {
    await api.keepDesktop(server.value, keep.value)
    await store.refresh()
  } catch (e) {
    keep.value = !keep.value
    error.value = e instanceof Error ? e.message : 'Could not save that'
  } finally {
    saving.value = false
  }
}

const confirming = ref(false)
const stopping = ref(false)
async function shutDown() {
  stopping.value = true
  try {
    await api.stopDesktop(server.value)
    leave()
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Could not shut it down'
  } finally {
    stopping.value = false
    confirming.value = false
  }
}
</script>

<template>
  <header class="head">
    <div>
      <LhPrompt :path="server ? `~/desktop/${server}` : '~/desktop'">{{ server || 'Remote desktop' }}</LhPrompt>
      <p class="muted" style="margin: 4px 0 0">{{ server ? 'Remote desktop · a virtual screen, not the one plugged into it' : 'Run programs with windows on a server, even one with no screen' }}</p>
    </div>
    <div v-if="state === 'open'" class="tools">
      <label class="keep"><input v-model="keep" type="checkbox" :disabled="saving" @change="saveKeep">Keep running when I leave</label>
      <LhButton size="sm" icon="clip" :aria-expanded="showClip" @click="showClip = !showClip">Clipboard</LhButton>
      <LhButton size="sm" icon="expand" @click="fullscreen">Full screen</LhButton>
      <LhButton size="sm" @click="leave">Disconnect</LhButton>
      <LhButton size="sm" variant="danger" icon="power" @click="confirming = true">Shut down</LhButton>
    </div>
  </header>

  <p v-if="error && state === 'open'" class="err" role="alert">{{ error }}</p>

  <form v-if="showClip && state === 'open'" class="card clip" @submit.prevent="sendClip">
    <label for="clip">Text copied on the server appears here. To paste there, type or paste it here and send it, then paste in the server's program.</label>
    <textarea id="clip" v-model="clip" class="field mono" rows="3" spellcheck="false" />
    <div style="display: flex; gap: 8px"><LhButton type="submit" size="sm" variant="primary">Send to server</LhButton><LhButton size="sm" @click="showClip = false">Close</LhButton></div>
  </form>

  <section v-if="state === 'connecting' || state === 'open'" ref="frame" class="frame" :aria-label="`Screen of ${server}`">
    <div ref="screen" class="screen" />
    <p v-if="state === 'connecting'" class="wait" role="status">Starting the remote desktop…</p>
  </section>

  <div v-else-if="!allowed" class="card box"><p class="muted">Your account can't use remote desktop.</p></div>

  <div v-else-if="state === 'missing'" class="card box">
    <h2>{{ server }} needs two programs first</h2>
    <p class="muted">Run this on {{ server }} with an account that can use <span class="mono">sudo</span>, then try again.</p>
    <p class="muted">Ubuntu, Debian or Raspberry Pi:</p>
    <pre class="mono">sudo apt install --no-install-recommends tigervnc-standalone-server openbox xterm</pre>
    <p class="muted">Fedora:</p>
    <pre class="mono">sudo dnf install tigervnc-server-minimal openbox xterm</pre>
    <div class="row"><LhButton variant="primary" @click="connect">Try again</LhButton><LhButton @click="leave">Back</LhButton></div>
  </div>

  <div v-else-if="state === 'closed'" class="card box">
    <p role="alert">{{ error }}</p>
    <div class="row"><LhButton variant="primary" @click="connect">Connect again</LhButton><LhButton @click="leave">Back</LhButton></div>
  </div>

  <div v-else class="card box">
    <form class="row" @submit.prevent="router.push(`/desktop/${encodeURIComponent(pick)}`)">
      <label class="sr-only" for="srv">Server</label>
      <select id="srv" v-model="pick" class="field" style="min-width: 220px">
        <option value="" disabled>Choose a server…</option>
        <option v-for="s in choices" :key="s.name" :value="s.name">{{ s.name }}</option>
      </select>
      <LhButton type="submit" variant="primary" icon="monitor" :disabled="!pick">Connect</LhButton>
    </form>
    <p v-if="store.updatedAt && !choices.length" class="muted">No server that allows remote desktop is online. You choose that when you add a server.</p>
    <p class="muted">Right-click the empty screen for a menu of programs. It shuts down 30 minutes after everyone leaves, unless you choose to keep it running.</p>
  </div>

  <LhModal v-if="confirming" title="Shut down the remote desktop?" :busy="stopping" @close="confirming = false">
    <p class="muted" style="margin: 0">Programs open on it close, and unsaved work in them is lost. {{ server }} itself stays on.</p>
    <div class="row" style="justify-content: flex-end">
      <LhButton :disabled="stopping" @click="confirming = false">Cancel</LhButton>
      <LhButton variant="danger" :disabled="stopping" @click="shutDown">{{ stopping ? 'Shutting down…' : 'Shut down' }}</LhButton>
    </div>
  </LhModal>
</template>

<style scoped>
.head { display: flex; flex-wrap: wrap; align-items: flex-end; justify-content: space-between; gap: 12px; }
.tools, .row { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; }
.keep { display: inline-flex; align-items: center; gap: 8px; margin-right: 8px; font-size: 13px; cursor: pointer; }
.keep input { width: 16px; height: 16px; accent-color: var(--primary); }
.clip { padding: 14px 16px; display: flex; flex-direction: column; gap: 10px; font-size: 13px; }
.clip textarea { width: 100%; box-sizing: border-box; resize: vertical; padding: 8px 10px; }
.frame { position: relative; flex: 1; min-height: 320px; border: 1px solid var(--line); border-radius: 8px; overflow: hidden; background: #000000; }
.screen { position: absolute; inset: 0; }
.wait { position: absolute; inset: 0; margin: 0; display: flex; align-items: center; justify-content: center; color: #D4D4D8; }
.box { padding: 32px; display: flex; flex-direction: column; gap: 14px; align-items: flex-start; }
.box p { margin: 0; }
.box h2 { font-size: 18px; }
.box pre { margin: 0; padding: 12px 14px; border-radius: 8px; background: #000000; color: #D4D4D8; font-size: 13px; white-space: pre-wrap; align-self: stretch; }
.err { color: var(--danger); margin: 0; }
</style>

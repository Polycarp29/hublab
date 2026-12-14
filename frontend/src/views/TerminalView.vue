<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import LhPrompt from '@/components/LhPrompt.vue'
import LhButton from '@/components/LhButton.vue'
import LhTerminal from '@/components/LhTerminal.vue'
import { api } from '@/api/client'
import type { Term } from '@/api/types'
import { embedded } from '@/desk/embed'
import { winSkin } from '@/desk/skin'
import { useServersStore } from '@/stores/servers'

interface Tab { id: number; server: string; term: string; state: 'connecting' | 'open' | 'closed' }

const route = useRoute()
const router = useRouter()
const store = useServersStore()
const stop = store.startPolling()
onBeforeUnmount(stop)

const tabs = ref<Tab[]>([])
const activeId = ref<number | null>(null)
const pick = ref('')
let nextId = 1

const online = computed(() => store.list.filter((s) => s.online))
const active = computed(() => tabs.value.find((t) => t.id === activeId.value) ?? null)

const newTerm = () => [...crypto.getRandomValues(new Uint8Array(16))].map((b) => b.toString(16).padStart(2, '0')).join('')

function open(server: string, term = newTerm()) {
  const t: Tab = { id: nextId++, server, term, state: 'connecting' }
  tabs.value.push(t)
  activeId.value = t.id
}

// Picks up terminals left running on a server, or else starts one.
async function resume(server: string) {
  let left: Term[] = []
  try {
    left = await api.terminals(server)
    if (left.some((t) => t.watched)) { // perhaps by this very page, before it was reloaded
      await new Promise((r) => setTimeout(r, 800))
      left = await api.terminals(server)
    }
  } catch { /* opening one will say what is wrong */ }
  left = left.filter((t) => !t.watched && !tabs.value.some((x) => x.term === t.id)).sort((a, b) => a.started - b.started)
  if (left.length) for (const t of left) open(server, t.id)
  else open(server)
}

const els = new Map<number, InstanceType<typeof LhTerminal>>()
const keep = (id: number) => (c: unknown) => { if (c) els.set(id, c as InstanceType<typeof LhTerminal>); else els.delete(id) }

function close(id: number) {
  els.get(id)?.kill()
  const i = tabs.value.findIndex((t) => t.id === id)
  if (i < 0) return
  tabs.value.splice(i, 1)
  if (activeId.value === id) activeId.value = tabs.value[Math.max(0, i - 1)]?.id ?? null
}

const own = ref('')

// /terminal/:name opens (or focuses) a session on that server.
watch(() => route.params.name, (n) => {
  if (typeof n !== 'string' || !n) return
  const existing = tabs.value.find((t) => t.server === n && t.state !== 'closed')
  if (existing) activeId.value = existing.id
  else void resume(n)
  if (embedded) own.value = n // a window on this server's screen
  else void router.replace({ name: 'terminal' })
}, { immediate: true })

function openPicked() {
  const server = own.value || pick.value
  if (server) open(server)
}

const dot = (s: Tab['state']) => s === 'open' ? 'var(--ok)' : s === 'connecting' ? 'var(--warn)' : '#71717A'
</script>

<template>
  <header v-if="!winSkin || !tabs.length" class="head" :class="{ pad: winSkin }">
    <div>
      <LhPrompt path="~/terminal">Terminal</LhPrompt>
      <p class="muted" style="margin: 4px 0 0">
        {{ tabs.length }} open {{ tabs.length === 1 ? 'session' : 'sessions' }} · keystrokes go through the hub, no SSH port needed
      </p>
    </div>
    <form class="pick" @submit.prevent="openPicked">
      <label v-if="!own" class="sr-only" for="srv">Server</label>
      <select v-if="!own" id="srv" v-model="pick" class="field" style="min-width: 200px">
        <option value="" disabled>Choose a server…</option>
        <option v-for="s in online" :key="s.name" :value="s.name">{{ s.name }}</option>
      </select>
      <LhButton type="submit" variant="primary" icon="plus" :disabled="!pick && !own">New session</LhButton>
    </form>
  </header>

  <section v-if="tabs.length" class="term" aria-label="Terminal sessions">
    <div class="tabs" role="tablist" aria-label="Open sessions">
      <div v-for="t in tabs" :key="t.id" class="tab" :class="{ on: t.id === activeId }">
        <button role="tab" :aria-selected="t.id === activeId" class="tab-btn" @click="activeId = t.id">
          <span class="dot" :style="{ background: dot(t.state) }" />{{ winSkin ? 'PowerShell' : t.server }}
        </button>
        <button class="x" :aria-label="`Close session on ${t.server}`" @click="close(t.id)">×</button>
      </div>
      <button v-if="winSkin" type="button" class="x" aria-label="New session" title="New session" @click="openPicked">+</button>
    </div>
    <div class="screens">
      <div v-for="t in tabs" v-show="t.id === activeId" :key="t.id" class="screen" role="tabpanel">
        <LhTerminal :ref="keep(t.id)" :server="t.server" :term="t.term" :active="t.id === activeId" @status="(s) => (t.state = s)" />
      </div>
    </div>
    <div v-if="active" class="status mono">
      <span>{{ active.server }} · {{ active.state }}</span><span>Keeps running if you leave; × ends it</span>
    </div>
  </section>

  <div v-else class="card empty">
    <h2 style="font-size: 18px">No open sessions</h2>
    <p class="muted" style="margin: 0"><template v-if="own">Press New session to open one.</template><template v-else>Choose a server above, or use <b>Shell</b> on the overview.</template></p>
    <p v-if="!online.length" class="muted" style="margin: 0">No servers are online right now.</p>
  </div>
</template>

<style scoped>
.head { display: flex; flex-wrap: wrap; align-items: flex-end; justify-content: space-between; gap: 12px; }
.head.pad { padding: 16px; }
.pick { display: flex; flex-wrap: wrap; gap: 8px; }
/* max-h-screen: fills the space under the header and never pushes the page to scroll
   (the layout pins this screen to the window). Output scrolls inside xterm. */
.term { flex: 1; min-height: 320px; max-height: 100vh; display: flex; flex-direction: column; border: 1px solid var(--line); border-radius: 8px; overflow: hidden; background: #000000; }
.tabs { display: flex; flex-wrap: wrap; gap: 2px; padding: 8px 8px 0; background: #31363B; border-bottom: 1px solid #43494F; }
.tab { display: flex; align-items: center; border-radius: 6px 6px 0 0; }
.tab.on { background: #000000; }
.tab-btn { display: inline-flex; align-items: center; gap: 8px; min-height: 40px; padding: 0 6px 0 14px; border: 0; background: transparent; color: #A1A9B1; font: 500 13px 'JetBrains Mono', monospace; cursor: pointer; }
.tab.on .tab-btn { color: #2ECC71; }
.x { min-width: 32px; min-height: 40px; border: 0; background: transparent; color: #A1A9B1; font-size: 16px; cursor: pointer; }
.x:hover { color: #F4F4F5; }
.dot { width: 7px; height: 7px; border-radius: 50%; }
.screens { flex: 1; min-height: 0; display: flex; }
.screen { flex: 1; min-width: 0; min-height: 0; display: flex; overflow: hidden; }
.status { display: flex; flex-wrap: wrap; justify-content: space-between; gap: 12px; padding: 8px 16px; font-size: 12px; color: #A1A9B1; background: #31363B; border-top: 1px solid #43494F; }
.empty { padding: 40px; display: flex; flex-direction: column; gap: 10px; align-items: flex-start; }
</style>

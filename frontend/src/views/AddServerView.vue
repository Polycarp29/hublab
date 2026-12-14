<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { RouterLink, useRouter } from 'vue-router'
import { useServersStore } from '@/stores/servers'
import LhPrompt from '@/components/LhPrompt.vue'
import LhIcon from '@/components/LhIcon.vue'
import LhButton from '@/components/LhButton.vue'
import { api, ApiError } from '@/api/client'
import type { Capability, JoinToken } from '@/api/types'

type Step = 1 | 2 | 3
const step = ref<Step>(1)
const store = useServersStore()

// ---- step 1: name it ----
const name = ref('')
const tags = ref('')
const caps = ref<Capability[]>(['shell', 'files', 'sync'])
const allCaps: { id: Capability; label: string; hint: string }[] = [
  { id: 'shell', label: 'Shell', hint: 'Web terminal, as the agent user' },
  { id: 'files', label: 'Files', hint: 'Browse, upload, download' },
  { id: 'sync', label: 'Sync', hint: 'Source or target of sync jobs' },
  { id: 'desktop', label: 'Remote desktop', hint: 'Also installs TigerVNC and Openbox' },
]
const os = ref<'linux' | 'windows'>('linux')
const access = ref<'limited' | 'control' | 'admin'>('limited')
const accessOptions = [
  { id: 'limited', label: 'Limited', hint: 'Runs as a user of its own. Can\'t open other people\'s files or become administrator.' },
  { id: 'control', label: 'Programs and services', hint: 'Limited, and can also end programs and manage services and containers.' },
  { id: 'admin', label: 'Full admin (root)', hint: 'Everything: every file, every command. Only for servers that are yours.' },
] as const
// What Windows can't do yet isn't offered.
const capOptions = computed(() => os.value === 'windows' ? allCaps.filter((c) => c.id !== 'desktop').map((c) => c.id === 'shell' ? { ...c, hint: 'PowerShell, programs and services' } : c) : allCaps)
const accessChoices = computed(() => os.value === 'windows' ? [
  { id: 'limited' as const, label: 'Limited', hint: "Runs as an account of its own. Can't open other people's files or become administrator." },
  { id: 'admin' as const, label: 'Full admin', hint: 'Everything: every file, program and service. Only for computers that are yours.' },
] : accessOptions)
watch(os, (o) => {
  if (o !== 'windows') return
  caps.value = caps.value.filter((c) => c !== 'desktop')
  if (access.value === 'control') access.value = 'limited'
  method.value = 'script'
})
const nameOk = computed(() => /^[a-zA-Z0-9._-]{1,63}$/.test(name.value.trim()))
const busy = ref(false)
const error = ref('')
const jt = ref<JoinToken | null>(null)

async function createToken() {
  if (!nameOk.value) return
  busy.value = true
  error.value = ''
  try {
    const t = tags.value.split(',').map((s) => s.trim()).filter(Boolean)
    jt.value = await api.createJoinToken(name.value.trim().toLowerCase(), t, caps.value, access.value)
    step.value = 2
    startCountdown()
  } catch (e) {
    error.value = e instanceof ApiError ? e.message : 'Could not create a join token'
  } finally {
    busy.value = false
  }
}

// ---- or a demo ----
const router = useRouter()
async function addDemo() {
  busy.value = true
  error.value = ''
  try {
    const { name: n } = await api.addDemo()
    for (let i = 0; i < 20; i++) { // it connects in a moment
      if ((await api.server(n)).online) break
      await new Promise((r) => setTimeout(r, 300))
    }
    await store.refresh() // so that its screen is known
    await router.push(`/servers/${n}`)
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Could not add the demo'
  } finally {
    busy.value = false
  }
}

// ---- step 2: install ----
const method = ref<'script' | 'manual'>('script')
// Use the hub's advertised address (stable for agents), not however this page was opened.
const origin = computed(() => jt.value?.hub_url || location.origin)
const oneLiner = computed(() => jt.value ? os.value === 'windows' ? `$env:LABHUB_JOIN='${jt.value.token}'; ${access.value === 'admin' ? "$env:LABHUB_ADMIN='1'; " : ''}irm ${origin.value}/api/v1/agent/install.ps1 | iex` : `curl -fsSL ${origin.value}/api/v1/agent/install.sh | sudo LABHUB_JOIN=${jt.value.token}${caps.value.includes('desktop') ? ' LABHUB_DESKTOP=1' : ''}${access.value === 'control' ? ' LABHUB_CONTROL=1' : access.value === 'admin' ? ' LABHUB_ADMIN=1' : ''} sh` : '')
const manual = computed(() => jt.value ? [
  'mkdir -p ~/.local/bin',
  `curl -fsSL ${origin.value}/api/v1/agent/download/amd64 -o ~/.local/bin/labhub-agent   # arm64 for a Pi`,
  'chmod +x ~/.local/bin/labhub-agent',
  `~/.local/bin/labhub-agent enroll -hub ${origin.value} -token ${jt.value.token}`,
  '~/.local/bin/labhub-agent install-service',
].join('\n') : '')
const shown = computed(() => method.value === 'script' ? oneLiner.value : manual.value)

const copied = ref(false)
async function copy() {
  try {
    await navigator.clipboard.writeText(shown.value)
    copied.value = true
    setTimeout(() => (copied.value = false), 2000)
  } catch {
    copied.value = false // clipboard blocked (e.g. plain http on a LAN IP): select the text instead
  }
}

const now = ref(Date.now())
let tick: ReturnType<typeof setInterval> | null = null
function startCountdown() {
  tick ??= setInterval(() => (now.value = Date.now()), 1000)
}
const remaining = computed(() => jt.value ? Math.max(0, Date.parse(jt.value.expires_at) - now.value) : 0)
const remainingLabel = computed(() => {
  const s = Math.floor(remaining.value / 1000)
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`
})

// ---- step 3: wait for the agent ----
const enrolled = ref(false)
const online = ref(false)
let poll: ReturnType<typeof setInterval> | null = null
function startWaiting() {
  step.value = 3
  const check = async () => {
    if (!jt.value) return
    try {
      const s = await api.server(jt.value.name)
      enrolled.value = true
      online.value = s.online
      if (s.online && poll) { clearInterval(poll); poll = null }
    } catch { /* 404 until the agent enrolls */ }
  }
  void check()
  poll = setInterval(check, 2000)
}
const expiredUnused = computed(() => step.value === 3 && !enrolled.value && remaining.value === 0)

onBeforeUnmount(() => {
  if (tick) clearInterval(tick)
  if (poll) clearInterval(poll)
})

function back() {
  if (step.value === 3) { if (poll) clearInterval(poll); poll = null; step.value = 2 }
  else if (step.value === 2) step.value = 1
}

const steps = [
  { n: 1, label: 'Name it', sub: 'name, tags, access' },
  { n: 2, label: 'Install the agent', sub: 'one command' },
  { n: 3, label: 'Connect', sub: 'first heartbeat' },
]
const stepState = (n: number) => n < step.value ? 'done' : n === step.value ? 'current' : 'todo'
</script>

<template>
  <nav aria-label="Breadcrumb" class="crumbs">
    <RouterLink to="/">Overview</RouterLink><LhIcon name="chevr" :size="14" /><span aria-current="page">Add server</span>
  </nav>
  <div>
    <LhPrompt path="~/servers/new">Add a server</LhPrompt>
    <p class="muted" style="margin: 6px 0 0">Three steps. The agent dials out to this hub, so you don't open any ports on the server.</p>
  </div>

  <ol class="card stepper" aria-label="Steps">
    <li v-for="s in steps" :key="s.n" :aria-current="stepState(s.n) === 'current' ? 'step' : undefined">
      <span class="num" :class="stepState(s.n)">
        <LhIcon v-if="stepState(s.n) === 'done'" name="check" :size="16" /><template v-else>{{ s.n }}</template>
      </span>
      <div><div class="sl">{{ s.label }}</div><div class="muted small">{{ s.sub }}</div></div>
    </li>
  </ol>

  <section class="card panel">
    <!-- step 1 -->
    <form v-if="step === 1" class="stack" @submit.prevent="createToken">
      <div class="demo"><div><div class="sl">Just want to look around?</div><div class="muted small">Adds demo-pc, a make-believe Windows computer inside labhub. Nothing on it is real, and you can remove it at any time.</div></div><LhButton :disabled="busy" @click="addDemo">Add the Windows demo</LhButton></div>
      <div class="two">
        <label class="lab">Server name
          <input v-model="name" class="field mono" placeholder="docker-02" autocomplete="off" spellcheck="false" required maxlength="63">
          <span class="muted small" :style="{ color: name && !nameOk ? 'var(--danger)' : undefined }">Letters, digits, dots, dashes, underscores.</span>
        </label>
        <label class="lab">Tags
          <input v-model="tags" class="field" placeholder="apps, rack-2" autocomplete="off">
          <span class="muted small">Comma separated. Used for search and sync targets.</span>
        </label>
      </div>
      <fieldset class="caps">
        <legend class="lab">What it runs</legend>
        <label class="cap"><input v-model="os" type="radio" name="os" value="linux"><span><span class="sl">Linux</span><span class="muted small" style="display: block">Ubuntu, Debian, Raspberry Pi and others</span></span></label>
        <label class="cap"><input v-model="os" type="radio" name="os" value="windows"><span><span class="sl">Windows</span><span class="muted small" style="display: block">Windows 10, 11, or Server 2019 and newer</span></span></label>
      </fieldset>
      <fieldset class="caps">
        <legend class="lab">Allow on this server</legend>
        <label v-for="c in capOptions" :key="c.id" class="cap">
          <input v-model="caps" type="checkbox" :value="c.id">
          <span><span class="sl">{{ c.label }}</span><span class="muted small" style="display: block">{{ c.hint }}</span></span>
        </label>
      </fieldset>
      <fieldset class="caps">
        <legend class="lab">How much access</legend>
        <label v-for="a in accessChoices" :key="a.id" class="cap">
          <input v-model="access" type="radio" name="access" :value="a.id">
          <span><span class="sl">{{ a.label }}</span><span class="muted small" style="display: block">{{ a.hint }}</span></span>
        </label>
      </fieldset>
      <p v-if="access === 'admin'" class="admin" role="status"><b>Every labhub owner and operator will be able to read, change and delete anything on this server.</b> If it is someone else's computer, get their agreement first.</p>
      <p v-if="error" class="err" role="alert">{{ error }}</p>
      <div class="foot">
        <LhButton to="/">Cancel</LhButton>
        <LhButton type="submit" variant="primary" :disabled="!nameOk || busy">{{ busy ? 'Creating token…' : 'Continue' }}</LhButton>
      </div>
    </form>

    <!-- step 2 -->
    <div v-else-if="step === 2 && jt" class="stack">
      <ol v-if="os === 'windows'" style="margin: 0; padding-left: 20px; display: grid; gap: 6px">
        <li>On <b>{{ jt.name }}</b>, right-click <b>Start</b> and choose <b>Terminal (Admin)</b>. On Windows 10 it is called <b>Windows PowerShell (Admin)</b>.</li>
        <li>Paste this and press Enter:</li>
      </ol>
      <div v-if="os === 'linux'" class="seg" role="tablist" aria-label="Install method" style="align-self: flex-start">
        <button role="tab" class="btn btn-sm" :class="{ on: method === 'script' }" :aria-selected="method === 'script'" @click="method = 'script'">One-line install</button>
        <button role="tab" class="btn btn-sm" :class="{ on: method === 'manual' }" :aria-selected="method === 'manual'" @click="method = 'manual'">Manual</button>
      </div>
      <p v-if="os === 'windows'" class="muted" style="margin: 0">It installs the agent and starts it with Windows, <template v-if="access === 'admin'"><b style="color: var(--warn)">with full access</b> to the computer</template><template v-else>as an account of its own</template>. No ports are opened. Windows may ask whether you trust it, as labhub isn't signed by a company.</p>
      <p v-else class="muted" style="margin: 0">
        <template v-if="method === 'script'">Run this on <b style="color: var(--text)">{{ jt.name }}</b>. It installs the agent and starts it <template v-if="access === 'admin'">as <b style="color: var(--warn)">root, with full access</b></template><template v-else>under a <span class="mono">labhub</span> user of its own</template>.</template>
        <template v-else><template v-if="access !== 'limited'"><b style="color: var(--warn)">The access you chose only comes with the one-line install.</b> </template>No root? This installs the agent for your user and runs it as a systemd <i>user</i> service, so it keeps running after you close the terminal. Shells run as you. To keep it running after you log out and at boot, also run <span class="mono">sudo loginctl enable-linger $USER</span> once.<template v-if="caps.includes('desktop')"> The remote desktop's own programs need root: its page shows the command.</template></template>
      </p>
      <div class="code">
        <pre class="mono" tabindex="0" aria-label="Command to run on the server">{{ shown }}</pre>
        <button class="btn btn-sm copy" @click="copy"><LhIcon :name="copied ? 'check' : 'copy'" :size="15" />{{ copied ? 'Copied' : 'Copy' }}</button>
      </div>
      <div class="meta">
        <span :style="{ color: remaining < 60000 ? 'var(--warn)' : undefined }"><LhIcon name="key" :size="15" />
          <template v-if="remaining > 0">Token works once and expires in {{ remainingLabel }}</template>
          <template v-else>Token expired. Go back and create a new one.</template>
        </span>
        <span><LhIcon name="lock" :size="15" />The agent gets its own secret. Only its hash is stored here.</span>
      </div>
      <div class="foot">
        <LhButton @click="back">Back</LhButton>
        <LhButton variant="primary" @click="startWaiting">I ran it</LhButton>
      </div>
    </div>

    <!-- step 3 -->
    <div v-else-if="step === 3 && jt" class="stack">
      <div class="check"><span class="mark ok"><LhIcon name="check" :size="16" /></span><div><div class="sl">Join token created</div><div class="muted small">for {{ jt.name }}</div></div></div>
      <div class="check">
        <span v-if="enrolled" class="mark ok"><LhIcon name="check" :size="16" /></span><span v-else class="mark spin" aria-hidden="true" />
        <div><div class="sl">{{ enrolled ? 'Agent enrolled' : 'Waiting for the agent to enroll…' }}</div><div class="muted small">the install command trades the token for the agent's own secret</div></div>
      </div>
      <div class="check">
        <span v-if="online" class="mark ok"><LhIcon name="check" :size="16" /></span><span v-else class="mark" :class="{ spin: enrolled }" aria-hidden="true" />
        <div><div class="sl">{{ online ? 'Connected' : 'Waiting for first heartbeat…' }}</div><div class="muted small">usually a few seconds after enrolling</div></div>
      </div>
      <p v-if="expiredUnused" class="err" role="alert">The token expired before the agent enrolled. Go back, then create a new one.</p>
      <p class="sr-only" aria-live="polite">{{ online ? `${jt.name} is connected` : enrolled ? 'Agent enrolled' : '' }}</p>
      <div class="foot">
        <LhButton @click="back">Back</LhButton>
        <LhButton v-if="online" variant="primary" :to="`/servers/${encodeURIComponent(jt.name)}`">Open {{ jt.name }}</LhButton>
      </div>
    </div>
  </section>
</template>

<style scoped>
.crumbs { display: flex; align-items: center; gap: 6px; color: var(--muted); }
.crumbs a { color: var(--muted); text-decoration: none; }
.crumbs span { color: var(--text); font-weight: 500; }
.small { font-size: 13px; }
.sl { font-size: 14px; font-weight: 600; }
.stepper { list-style: none; margin: 0; padding: 18px 22px; display: flex; flex-wrap: wrap; gap: 16px; }
.stepper li { flex: 1 1 180px; display: flex; align-items: center; gap: 12px; }
.num { width: 34px; height: 34px; flex: none; border-radius: 50%; display: inline-flex; align-items: center; justify-content: center; font-weight: 600; font-size: 14px; border: 2px solid var(--line2); color: var(--muted); }
.num.current { border-color: var(--text); color: var(--text); }
.num.done { background: var(--primary); border-color: var(--primary); color: var(--on-primary); }
.panel { padding: 28px; max-width: 880px; }
.stack { display: flex; flex-direction: column; gap: 20px; }
.demo { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 12px; padding: 14px 16px; border-radius: 8px; background: var(--hover); }
.demo > div { flex: 1 1 300px; }
.two { display: grid; grid-template-columns: repeat(auto-fit, minmax(260px, 1fr)); gap: 16px; }
.lab { display: flex; flex-direction: column; gap: 6px; font-size: 13px; font-weight: 500; }
.caps { border: 0; margin: 0; padding: 0; display: grid; grid-template-columns: repeat(auto-fit, minmax(240px, 1fr)); gap: 10px; }
.caps legend { margin-bottom: 10px; }
.cap { display: flex; gap: 12px; align-items: flex-start; padding: 14px 16px; border: 1px solid var(--line2); border-radius: 8px; cursor: pointer; }
.cap input { width: 18px; height: 18px; margin: 2px 0 0; accent-color: var(--primary); }
.admin { margin: 0; padding: 12px 14px; border: 1px solid var(--warn); border-radius: 8px; background: var(--warn-soft); font-size: 14px; }
.foot { display: flex; justify-content: space-between; gap: 12px; padding-top: 18px; border-top: 1px solid var(--line); }
.seg .btn { background: transparent; border-color: transparent; color: var(--muted); box-shadow: none; }
.seg .btn.on { background: var(--surface); border-color: var(--line2); color: var(--text); }
.code { display: flex; align-items: flex-start; gap: 12px; background: #000000; border-radius: 8px; padding: 14px 16px; }
.code pre { flex: 1; margin: 0; font-size: 13px; line-height: 1.6; color: #18F018; white-space: pre-wrap; word-break: break-all; }
.copy { background: #27272A; border-color: #3F3F46; color: #F4F4F5; box-shadow: none; }
.meta { display: flex; flex-wrap: wrap; gap: 16px; font-size: 13px; color: var(--muted); }
.meta span { display: inline-flex; gap: 6px; align-items: center; }
.check { display: flex; gap: 14px; align-items: center; }
.mark { width: 28px; height: 28px; flex: none; border-radius: 50%; border: 3px solid var(--line2); box-sizing: border-box; display: inline-flex; align-items: center; justify-content: center; }
.mark.ok { border: 0; background: var(--ok-soft); color: var(--ok); }
.mark.spin { border-top-color: var(--text); animation: spin 0.9s linear infinite; }
@keyframes spin { to { transform: rotate(360deg); } }
@media (prefers-reduced-motion: reduce) { .mark.spin { animation: none; } }
.err { color: var(--danger); margin: 0; }
</style>

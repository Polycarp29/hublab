<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, reactive, ref, watch } from 'vue'
import LabFiles from '@/lab/LabFiles.vue'
import LabScreen from '@/lab/LabScreen.vue'
import ServerFile from '@/lab/ServerFile.vue'
import LhButton from '@/components/LhButton.vue'
import LhIcon from '@/components/LhIcon.vue'
import LhModal from '@/components/LhModal.vue'
import LhPrompt from '@/components/LhPrompt.vue'
import { api, ApiError, labUrl, putRaw } from '@/api/client'
import { fmtAgo, fmtRate, fmtSize } from '@/api/format'
import type { LabApp, LabHome, LabLive, LabThreat } from '@/api/types'

const msg = (e: unknown) => e instanceof Error ? e.message : 'That did not work'
const home = ref<LabHome | null>(null)
const device = ref('')
const live = ref<LabLive | null>(null)
const error = ref('')
const said = ref('')
const ready = computed(() => home.value?.devices.filter((d) => d.state === 'device') ?? [])
const waiting = computed(() => home.value?.devices.filter((d) => d.state === 'unauthorized') ?? [])
const title = (d: LabHome['devices'][number]) => `${d.model || d.serial} (${{ usb: 'cable', wifi: 'Wi-Fi', emulator: 'emulator' }[d.kind]})`

async function look() {
  try {
    home.value = await api.lab()
    if (!ready.value.some((d) => d.serial === device.value)) device.value = ready.value[0]?.serial ?? ''
    if (!device.value) error.value = ''
  } catch (e) { error.value = msg(e) }
}
let gone = false
async function watchOver() {
  let n = 0
  while (!gone) {
    if (!document.hidden) {
      if (n++ % 3 === 0 || !device.value) await look()
      const d = device.value
      if (d) {
        try {
          const v = await api.labLive(d)
          if (d === device.value) { live.value = v; error.value = '' }
        } catch (e) { if (d === device.value) { error.value = msg(e); if (e instanceof ApiError && e.status === 410) { live.value = null; n = 0 } } }
      }
    }
    await new Promise((r) => setTimeout(r, 3500))
  }
}
void watchOver()
onBeforeUnmount(() => { gone = true })
watch(device, () => { live.value = null; open.value = ''; logs.value = ''; logApp.value = ''; said.value = '' })

// ---- connecting ----
const connecting = ref(false)
const con = reactive({ pair: '', code: '', address: '', busy: false, error: '', done: '' })
async function doPair() {
  con.busy = true; con.error = con.done = ''
  try { await api.labPair(con.pair, con.code); con.done = 'Paired. Now step 2.'; con.code = ''; con.address ||= con.pair.split(':')[0] + ':' } catch (e) { con.error = msg(e) } finally { con.busy = false }
}
async function doConnect() {
  con.busy = true; con.error = con.done = ''
  try { await api.labConnect(con.address); await look(); connecting.value = false } catch (e) { con.error = msg(e) } finally { con.busy = false }
}
async function emulator(name: string, stop: boolean) {
  con.busy = true; con.error = con.done = ''
  try { await api.labEmulator(name, stop); con.done = stop ? 'Stopping it.' : 'Starting. It takes a minute or so to show up.'; await look() } catch (e) { con.error = msg(e) } finally { con.busy = false }
}

// ---- apps ----
const open = ref('') // the app whose details show
const mine = ref(false)
const apps = computed(() => (live.value?.apps ?? []).filter((a) => !mine.value || a.added))
const worst = (a: LabApp) => live.value?.threats.filter((t) => t.app === a.id && t.level !== 'info').sort((x) => x.level === 'bad' ? -1 : 1)[0]?.level
const asking = ref<{ id: string; action: 'uninstall' } | null>(null)
async function act(id: string, action: 'start' | 'stop' | 'uninstall') {
  asking.value = null
  error.value = said.value = ''
  try { await api.labDo(device.value, 'app', { id, action }); said.value = `${id} was ${{ start: 'opened', stop: 'stopped', uninstall: 'uninstalled' }[action]}.` } catch (e) { error.value = msg(e) }
}

// ---- sending an app ----
const sending = ref(false)
const app = reactive({ from: 'server' as 'server' | 'here', pick: null as { server: string; path: string } | null, busy: false, error: '' })
const LAST = 'labhub.lab.last'
const last = ref<{ server: string; path: string } | null>(null)
try { last.value = JSON.parse(localStorage.getItem(LAST) ?? 'null') } catch { /* none */ }
async function install(p: { server: string; path: string }) {
  app.busy = true; app.error = said.value = ''
  try {
    await api.labDo(device.value, 'install', p)
    last.value = { ...p }
    try { localStorage.setItem(LAST, JSON.stringify(p)) } catch { /* storage unavailable */ }
    said.value = `${p.path.split('/').pop()} is on the phone.`
    sending.value = false
  } catch (e) { app.error = msg(e); if (!sending.value) error.value = msg(e) } finally { app.busy = false }
}
async function installHere(ev: Event) {
  const f = (ev.target as HTMLInputElement).files?.[0]
  if (!f) return
  app.busy = true; app.error = ''
  try { await putRaw(`${labUrl(device.value)}/apk/files/content`, f); said.value = `${f.name} is on the phone.`; sending.value = false } catch (e) { app.error = msg(e) } finally { app.busy = false; (ev.target as HTMLInputElement).value = '' }
}

// ---- threats ----
const color = (l?: string) => l === 'bad' ? 'var(--danger)' : l === 'warn' ? 'var(--warn)' : 'var(--muted)'
async function scan(stop: boolean) {
  error.value = ''
  try { await api.labDo(device.value, 'scan', { stop }); live.value = await api.labLive(device.value) } catch (e) { error.value = msg(e) }
}
async function dismiss(t: LabThreat) {
  try { await api.labDo(device.value, 'dismiss', { key: t.key }); if (live.value) live.value.threats = live.value.threats.filter((x) => x.key !== t.key) } catch (e) { error.value = msg(e) }
}

// ---- logs ----
const logs = ref('')
const logApp = ref('')
const logLevel = ref('I')
const logFind = ref('')
const logOn = ref(false)
const pre = ref<HTMLElement | null>(null)
const logLines = computed(() => {
  const q = logFind.value.toLowerCase()
  return logs.value.split('\n').filter((l) => l && (!q || l.toLowerCase().includes(q))).slice(-400)
})
const lineColor = (l: string) => / [EF]\//.test(l) ? '#FF7A7A' : / W\//.test(l) ? '#FFB454' : undefined
async function readLogs() {
  const d = device.value
  if (!d) return
  let text: string
  try { text = await api.labLogs(d, logApp.value, logLevel.value) } catch (e) { text = msg(e) }
  if (d !== device.value) return
  const el = pre.value, low = !el || el.scrollHeight - el.scrollTop - el.clientHeight < 40
  logs.value = text
  if (low) { await nextTick(); pre.value?.scrollTo(0, pre.value.scrollHeight) }
}
let logTimer: ReturnType<typeof setInterval> | null = setInterval(() => { if (logOn.value && !document.hidden) void readLogs() }, 3000)
onBeforeUnmount(() => { if (logTimer) clearInterval(logTimer); logTimer = null })
watch([logApp, logLevel], () => { if (logOn.value) void readLogs() })
watch(logOn, (o) => { if (o) void readLogs() })

const used = (free: number, all: number) => all ? `${Math.round((all - free) / all * 100)}%` : '—'
</script>

<template>
  <header class="top">
    <LhPrompt path="~/lab">App lab</LhPrompt>
    <select v-if="ready.length" v-model="device" class="field" aria-label="Phone or emulator"><option v-for="d in ready" :key="d.serial" :value="d.serial">{{ title(d) }}</option></select>
    <template v-if="live">
      <dl class="nums">
        <div><dt>CPU</dt><dd>{{ Math.round(live.cpu) }}%</dd></div><div><dt>Memory</dt><dd>{{ used(live.mem_free, live.mem_total) }}</dd></div><div><dt>Storage</dt><dd>{{ used(live.disk_free, live.disk_size) }}</dd></div>
        <div v-if="live.battery >= 0"><dt>Battery</dt><dd>{{ live.battery }}%</dd></div><div><dt>Download</dt><dd>{{ fmtRate(live.rx_rate) }}</dd></div><div><dt>Upload</dt><dd>{{ fmtRate(live.tx_rate) }}</dd></div>
      </dl>
    </template>
    <span style="flex: 1" />
    <LhButton v-if="device && last" size="sm" icon="sync" :disabled="app.busy" :title="`${last.server}: ${last.path}`" @click="install(last)">{{ app.busy && !sending ? 'Sending…' : 'Send again' }}</LhButton>
    <LhButton v-if="device" size="sm" variant="primary" icon="upload" @click="app.error = ''; sending = true">Send app</LhButton>
    <LhButton size="sm" icon="plus" @click="con.error = con.done = ''; connecting = true">Connect</LhButton>
  </header>
  <p v-if="error" class="err line" role="alert">{{ error }}</p>
  <p v-else-if="said" class="line" role="status" style="color: var(--ok)">{{ said }}</p>

  <div v-if="home && !home.adb" class="card empty"><h2>adb isn't installed</h2><p class="muted">It is how this computer talks to phones. Install it on the computer labhub runs on, then come back:</p><pre class="mono">sudo apt install adb</pre></div>
  <div v-else-if="home && !device" class="card empty">
    <h2>{{ waiting.length ? 'Look at your phone' : 'No phone or emulator is connected' }}</h2>
    <p class="muted">{{ waiting.length ? 'It asks whether to allow USB debugging. Tap Allow.' : 'Plug a phone in with USB debugging on, or connect one over Wi-Fi.' }}</p>
    <LhButton v-if="!waiting.length" variant="primary" icon="plus" @click="connecting = true">Connect</LhButton>
  </div>
  <p v-else-if="!live && !error" class="muted line">Looking at the phone…</p>

  <div v-if="device && live" class="lab">
    <section class="card pane screen" aria-label="Screen"><h2 class="bar-title">Screen</h2><LabScreen :device="device" /></section>

    <section class="card pane apps" aria-label="Apps and traffic">
      <div class="bar-title"><h2>Apps and traffic</h2><label class="chk"><input v-model="mine" type="checkbox">Only added apps</label></div>
      <div class="scroll">
        <table class="t">
          <thead><tr><th scope="col">App</th><th scope="col" class="r">CPU</th><th scope="col" class="r">Memory</th><th scope="col" class="r">Received</th><th scope="col" class="r">Sent</th><th scope="col" class="r">Talking to</th></tr></thead>
          <tbody>
            <template v-for="a in apps" :key="a.id">
              <tr>
                <th scope="row"><button type="button" class="name" :aria-expanded="open === a.id" @click="open = open === a.id ? '' : a.id"><LhIcon name="chevr" :size="12" :style="{ transform: open === a.id ? 'rotate(90deg)' : undefined }" /><LhIcon v-if="worst(a)" name="alert" :size="14" :style="{ color: color(worst(a)) }" /><span>{{ a.id === 'Android' ? 'Android itself' : a.id }}</span><span v-if="a.id === live.front" class="chip">on screen</span><span v-if="!a.shop" class="chip">not from a store</span></button></th>
                <td class="r">{{ a.procs ? `${a.cpu.toFixed(1)}%` : '—' }}</td><td class="r">{{ a.procs ? fmtSize(a.mem) : 'not running' }}</td>
                <td class="r" :title="a.rx >= 0 ? `${fmtRate(a.rx_rate)} now` : undefined">{{ a.rx < 0 ? '—' : fmtSize(a.rx) }}</td><td class="r" :title="a.tx >= 0 ? `${fmtRate(a.tx_rate)} now` : undefined">{{ a.tx < 0 ? '—' : fmtSize(a.tx) }}</td>
                <td class="r" :style="{ color: a.conns.some((c) => c.bad) ? 'var(--danger)' : undefined }">{{ a.conns.length || '—' }}</td>
              </tr>
              <tr v-if="open === a.id"><td colspan="6" class="more">
                <div class="acts"><template v-if="a.id !== 'Android'"><LhButton size="sm" @click="act(a.id, 'start')">Open</LhButton><LhButton v-if="a.procs" size="sm" @click="act(a.id, 'stop')">Stop</LhButton><LhButton size="sm" @click="logApp = a.id; logOn = true">Its logs</LhButton><LhButton v-if="a.added" size="sm" variant="danger" @click="asking = { id: a.id, action: 'uninstall' }">Uninstall</LhButton></template></div>
                <p v-if="!a.conns.length" class="muted">No connections seen since you opened this page.</p>
                <ul v-else><li v-for="c in a.conns" :key="c.to + c.port"><span class="mono">{{ c.to }}:{{ c.port }}</span><span :style="{ color: c.bad ? 'var(--danger)' : c.note === 'not encrypted' || c.note?.startsWith('unusual') ? 'var(--warn)' : 'var(--muted)' }">{{ c.note || (c.port === 443 ? 'encrypted' : '') }}</span><span class="muted">{{ c.open ? 'now' : fmtAgo(new Date(c.last * 1000).toISOString()) }}</span></li></ul>
              </td></tr>
            </template>
          </tbody>
        </table>
      </div>
    </section>

    <section class="card pane threats" aria-label="Threats">
      <div class="bar-title"><h2>Threats</h2><LhButton v-if="live.scan.running" size="sm" @click="scan(true)">Stop</LhButton><LhButton v-else size="sm" icon="shield" @click="scan(false)">Scan phone</LhButton></div>
      <div class="scroll pad">
        <p v-if="live.scan.running" role="status">{{ live.scan.doing }}… <span class="muted">{{ live.scan.apps }} apps, {{ live.scan.files }} files so far</span></p>
        <p v-else-if="live.scan.error" class="err">The scan failed: {{ live.scan.error }}</p>
        <p v-else-if="live.scan.at" class="muted">Scanned {{ fmtAgo(new Date(live.scan.at * 1000).toISOString()) }}: {{ live.scan.apps }} apps, {{ live.scan.files }} files.</p>
        <p v-else class="muted">Traffic is watched while this page is open. Scan to check files and apps too.</p>
        <p v-if="!live.threats.length && live.scan.at && !live.scan.running && !live.scan.error" style="color: var(--ok)">Nothing harmful was found.</p>
        <ul class="finds"><li v-for="t in live.threats" :key="t.key"><LhIcon :name="t.level === 'info' ? 'eye' : 'alert'" :size="16" :style="{ color: color(t.level) }" /><div><b :style="{ color: t.level === 'info' ? undefined : color(t.level) }">{{ t.title }}</b><div class="muted">{{ t.text }}</div><div v-if="t.file" class="mono muted">{{ t.file.replace('/sdcard', 'Phone') }}</div><button type="button" class="link" @click="dismiss(t)">This is fine</button></div></li></ul>
        <p class="muted small">{{ live.lists.at ? `Compared with ${live.lists.nets} dangerous networks, ${live.lists.apps} spying apps and ${live.lists.files} harmful files, from lists of ${fmtAgo(new Date(live.lists.at * 1000).toISOString())}. New threats may not be on them.` : 'The lists of known threats are still being fetched.' }}</p>
      </div>
    </section>

    <section class="card pane procs" aria-label="Processes">
      <div class="bar-title"><h2>Processes</h2><span class="muted">{{ live.procs.length }}</span></div>
      <div class="scroll"><table class="t"><thead><tr><th scope="col">Name</th><th scope="col">User</th><th scope="col" class="r">CPU</th><th scope="col" class="r">Memory</th></tr></thead><tbody><tr v-for="p in live.procs.slice(0, 150)" :key="p.pid"><th scope="row" class="one" :title="p.name">{{ p.name }} <span class="muted">{{ p.pid }}</span></th><td class="muted">{{ p.user }}</td><td class="r">{{ p.cpu.toFixed(1) }}%</td><td class="r">{{ fmtSize(p.mem) }}</td></tr></tbody></table></div>
    </section>

    <section class="card pane logs" aria-label="Logs">
      <div class="bar-title"><h2>Logs</h2><LhButton size="sm" @click="logOn = !logOn">{{ logOn ? 'Pause' : 'Show' }}</LhButton></div>
      <div class="logbar">
        <select v-model="logApp" class="field" aria-label="Whose logs"><option value="">Everything</option><option v-for="a in live.apps.filter((x) => x.added || x.id === live!.front)" :key="a.id" :value="a.id">{{ a.id }}</option></select>
        <select v-model="logLevel" class="field" aria-label="How serious"><option value="D">All</option><option value="I">Info</option><option value="W">Warnings</option><option value="E">Errors</option></select>
        <input v-model="logFind" class="field" placeholder="Find" aria-label="Find in the logs">
      </div>
      <pre ref="pre" class="mono" tabindex="0" aria-label="Log lines"><span v-if="!logOn && !logs" class="off">Press Show to read the phone's logs.</span><span v-for="(l, i) in logLines" :key="i" :style="{ color: lineColor(l) }">{{ l }}{{ '\n' }}</span></pre>
    </section>

    <section class="card pane files" aria-label="Files"><h2 class="bar-title">Files</h2><LabFiles :device="device" /></section>
  </div>

  <LhModal v-if="sending" title="Send an app to the phone" :busy="app.busy" wide @close="sending = false">
    <div class="seg" role="group" aria-label="Where from"><button type="button" class="btn btn-sm" :aria-pressed="app.from === 'server'" @click="app.from = 'server'">From a server</button><button type="button" class="btn btn-sm" :aria-pressed="app.from === 'here'" @click="app.from = 'here'">From this computer</button></div>
    <ServerFile v-if="app.from === 'server'" ext=".apk" @pick="app.pick = $event" />
    <label v-else class="lab2">App file (.apk)<input type="file" accept=".apk" :disabled="app.busy" @change="installHere"></label>
    <p class="muted small" style="margin: 0">Built apps are usually in build/app/outputs. Labhub remembers the last one, so next time you only press Send again.</p>
    <p v-if="app.busy" class="muted" role="status" style="margin: 0">Sending and installing… Look at the phone too: it may ask.</p>
    <p v-if="app.error" class="err" role="alert" style="margin: 0">{{ app.error }}</p>
    <div class="btns"><LhButton :disabled="app.busy" @click="sending = false">Cancel</LhButton><LhButton v-if="app.from === 'server'" variant="primary" :disabled="app.busy || !app.pick" @click="install(app.pick!)">Send</LhButton></div>
  </LhModal>

  <LhModal v-if="connecting" title="Connect a phone or emulator" :busy="con.busy" wide @close="connecting = false">
    <p style="margin: 0"><b>With a cable:</b> turn on USB debugging in the phone's Developer options and plug it into the computer labhub runs on.</p>
    <p style="margin: 0"><b>Over Wi-Fi</b> (Android 11 or newer): open Developer options, Wireless debugging.</p>
    <form class="con" @submit.prevent="doPair"><span class="muted small">1. The first time only: tap <i>Pair device with pairing code</i> and copy what it shows.</span><input v-model="con.pair" class="field mono" placeholder="192.168.1.20:37123" aria-label="Pairing address" autocomplete="off"><input v-model="con.code" class="field mono" placeholder="Code" aria-label="Pairing code" inputmode="numeric" maxlength="6" autocomplete="off" style="max-width: 110px"><LhButton type="submit" :disabled="con.busy || !con.pair || con.code.length !== 6">Pair</LhButton></form>
    <form class="con" @submit.prevent="doConnect"><span class="muted small">2. Copy the address on the Wireless debugging page itself. Its port is a different one.</span><input v-model="con.address" class="field mono" placeholder="192.168.1.20:41234" aria-label="Address to connect to" autocomplete="off"><LhButton type="submit" variant="primary" :disabled="con.busy || !con.address">Connect</LhButton></form>
    <template v-if="home?.emulators.length"><p style="margin: 0"><b>Emulators</b> on the computer labhub runs on. Each needs 2 to 4 GB of memory.</p>
      <div v-for="e in home.emulators" :key="e.name" class="con"><span class="mono" style="flex: 1">{{ e.name }}</span><LhButton size="sm" :disabled="con.busy" @click="emulator(e.name, e.ours)">{{ e.ours ? 'Stop' : 'Start' }}</LhButton></div></template>
    <p v-if="con.done" role="status" style="margin: 0; color: var(--ok)">{{ con.done }}</p>
    <p v-if="con.error" class="err" role="alert" style="margin: 0">{{ con.error }}</p>
    <p class="muted small" style="margin: 0">While it is on, this computer can fully control the phone. Turn debugging off when you are done.</p>
    <div class="btns"><LhButton :disabled="con.busy" @click="connecting = false">Close</LhButton></div>
  </LhModal>
  <LhModal v-if="asking" :title="`Uninstall ${asking.id}?`" @close="asking = null">
    <p style="margin: 0">The app and everything saved in it are deleted from the phone.</p>
    <div class="btns"><LhButton autofocus @click="asking = null">Cancel</LhButton><LhButton variant="danger" @click="act(asking.id, 'uninstall')">Uninstall</LhButton></div>
  </LhModal>
</template>

<style scoped>
.top { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 14px; }
.top .field { min-height: 36px; }
.nums { margin: 0; display: flex; flex-wrap: wrap; gap: 4px 18px; }
.nums dt { font-size: 11px; color: var(--muted); } .nums dd { margin: 0; font: 500 14px 'JetBrains Mono', monospace; }
.line { margin: 0; font-size: 13px; }
.empty { padding: 28px; display: flex; flex-direction: column; align-items: flex-start; gap: 12px; } .empty p { margin: 0; }
.empty pre { margin: 0; padding: 10px 12px; border-radius: 6px; background: #000; color: #18F018; }
.lab { flex: 1; min-height: 0; display: grid; gap: 10px; grid-template-columns: 1fr; }
.pane { min-width: 0; min-height: 0; height: 420px; display: flex; flex-direction: column; overflow: hidden; }
.pane .bar-title { flex: none; flex-wrap: nowrap; } .pane h2 { font: 600 13px Inter, sans-serif; }
@media (min-width: 1150px) {
  .lab { grid-template: 'screen apps apps threats' minmax(240px, 1.1fr) 'screen procs logs files' minmax(240px, 1fr) / 240px minmax(0, 1.1fr) minmax(0, 1.3fr) minmax(300px, 1.2fr); }
  .pane { height: auto; }
  .screen { grid-area: screen; } .apps { grid-area: apps; } .threats { grid-area: threats; } .procs { grid-area: procs; } .logs { grid-area: logs; } .files { grid-area: files; }
}
.scroll { flex: 1; min-height: 0; overflow: auto; position: relative; }
.pad { padding: 12px 14px; display: flex; flex-direction: column; gap: 10px; font-size: 13px; } .pad p { margin: 0; }
th, td { padding: 5px 10px; text-align: left; font-weight: 400; font-size: 12.5px; }
thead th { position: sticky; top: 0; z-index: 1; background: var(--surface); color: var(--muted); }
.r { text-align: right; white-space: nowrap; font-variant-numeric: tabular-nums; }
.one { max-width: 0; width: 60%; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.name { padding: 2px 0; min-height: 28px; display: inline-flex; flex-wrap: wrap; align-items: center; gap: 6px; border: 0; background: transparent; text-align: left; cursor: pointer; overflow-wrap: anywhere; }
.name .chip { font-size: 11px; padding: 0 6px; }
.more { padding: 6px 10px 12px 28px; } .more p { margin: 6px 0 0; }
.more ul { margin: 8px 0 0; padding: 0; list-style: none; display: grid; gap: 4px; } .more li { display: flex; flex-wrap: wrap; gap: 4px 14px; }
.acts { display: flex; flex-wrap: wrap; gap: 4px; }
.chk { display: inline-flex; align-items: center; gap: 6px; font-weight: 400; font-size: 12px; }
.finds { margin: 0; padding: 0; list-style: none; display: grid; gap: 12px; } .finds li { display: flex; gap: 9px; overflow-wrap: anywhere; } .finds svg { flex: none; margin-top: 2px; } .finds .mono { font-size: 11px; }
.link { min-height: 28px; padding: 0; border: 0; background: none; color: var(--accent); text-decoration: underline; font-size: 12px; cursor: pointer; }
.small { font-size: 12px; }
.logbar { flex: none; display: flex; gap: 4px; padding: 6px; } .logbar .field { flex: 1; min-width: 0; min-height: 32px; padding: 0 6px; font-size: 12px; }
pre { margin: 0; } .logs pre { flex: 1; min-height: 0; overflow: auto; padding: 8px 10px; background: #000; color: #B8C0C8; font-size: 11px; line-height: 1.45; white-space: pre-wrap; overflow-wrap: anywhere; } .off { color: #A1A9B1; }
.con { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; } .con .small { flex: 1 1 100%; } .con .field { flex: 1; min-width: 100px; }
.btns { display: flex; justify-content: flex-end; gap: 8px; }
.lab2 { display: flex; flex-direction: column; gap: 8px; font-size: 13px; }
</style>

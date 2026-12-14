<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import LhButton from '@/components/LhButton.vue'
import LhIcon from '@/components/LhIcon.vue'
import LhModal from '@/components/LhModal.vue'
import LhPrompt from '@/components/LhPrompt.vue'
import LabFiles from '@/lab/LabFiles.vue'
import PhoneDevice from '@/phone/PhoneDevice.vue'
import PhoneGallery from '@/phone/PhoneGallery.vue'
import type { Tab } from '@/phone/kinds'
import { api } from '@/api/client'
import { fmtAgo, fmtBytes } from '@/api/format'
import { useAuthStore } from '@/stores/auth'
import type { LabGallery, LabMedia, Phone, Phones } from '@/api/types'

const owner = useAuthStore().can('owner')
const data = ref<Phones | null>(null)
const error = ref('')
const msg = (e: unknown, other: string) => e instanceof Error ? e.message : other
async function load() {
  try {
    data.value = await api.phones()
    error.value = ''
    if (code.value && data.value.phones.some((p) => p.name === code.value!.name && p.last_at)) code.value = null // it is in
  } catch (e) { error.value = msg(e, 'Could not load the phones') }
}

// ---- adding one ----
const adding = ref(false)
const name = ref('')
const busy = ref(false)
const formError = ref('')
const code = ref<Awaited<ReturnType<typeof api.pairPhone>> | null>(null)
async function pair() {
  busy.value = true
  formError.value = ''
  try {
    code.value = await api.pairPhone(name.value)
    adding.value = false
    name.value = ''
  } catch (e) { formError.value = msg(e, 'That did not work') } finally { busy.value = false }
}

// ---- removing one, looking for open ports ----
const removing = ref<Phone | null>(null)
async function remove() {
  const p = removing.value
  removing.value = null
  if (!p) return
  try { await api.deletePhone(p.id); await load() } catch (e) { error.value = msg(e, 'Could not remove it') }
}
const onAndroid = /Android/i.test(navigator.userAgent)
const oldApp = (p: Phone) => ['', '0.1.0', '0.2.0', '0.3.0'].includes(p.report.app)

// ---- the phone on show ----
const at = ref(0)
const phone = computed(() => data.value?.phones.find((p) => p.id === at.value) ?? data.value?.phones[0] ?? null)
const tab = ref<Tab>('safety')
const panel = ref<HTMLElement | null>(null)
function openTab(t: Tab) {
  tab.value = t
  // On a small screen it is below the phone.
  if (window.matchMedia('(max-width: 899px)').matches) panel.value?.scrollIntoView({ block: 'start' })
}
const device = computed(() => phone.value ? `phone-${phone.value.id}` : '')
const titles: Record<Tab, string> = { safety: 'Safety', image: 'Photos', video: 'Videos', audio: 'Music', files: 'Files', about: 'About this phone' }

const media = ref<LabMedia[] | null>(null)
const kept = ref<LabGallery | null>(null) // set when it is from before
const mediaError = ref('')
let mediaOf = ''
async function loadMedia() {
  const d = device.value
  mediaError.value = ''
  if (!media.value) { // what was kept shows at once
    const l = await api.labMedia(d, true).catch(() => null)
    if (l && d === device.value && !media.value) { media.value = l.items; kept.value = l; mediaOf = d }
  }
  if (!phone.value?.sharing) return
  try {
    const l = await api.labMedia(d)
    if (d === device.value) { media.value = l.items; kept.value = l.live ? null : l; mediaOf = d }
  } catch (e) { if (d === device.value && !media.value) mediaError.value = msg(e, 'Could not read the gallery') }
}
watch([device, () => phone.value?.sharing], ([d, sharing]) => {
  if (d !== mediaOf) media.value = null
  if (media.value && !sharing && !kept.value) kept.value = { items: media.value, at: Math.round(Date.now() / 1000), live: false }
  if (d && owner.value && !oldApp(phone.value!)) void loadMedia()
})
const counts = computed(() => {
  const n: Partial<Record<Tab, number>> = {}
  if (media.value) for (const k of ['image', 'video', 'audio'] as const) n[k] = media.value.filter((m) => m.kind === k).length
  return n
})
function dropped(p: string) { media.value = (media.value ?? []).filter((m) => m.path !== p) }
const ports = ref<Record<number, { busy?: boolean; text?: string; bad?: boolean; list?: { port: number; what: string }[] }>>({})
async function checkPorts(p: Phone) {
  ports.value[p.id] = { busy: true }
  try {
    const list = await api.phonePorts(p.id)
    ports.value[p.id] = { list, bad: list.length > 0, text: list.length ? 'These answer to anyone on your network. Most phones have none:' : 'No open ports. That is how it should be.' }
  } catch (e) { ports.value[p.id] = { bad: true, text: msg(e, 'That did not work') } }
}

void load()
const timer = setInterval(load, 4000)
onBeforeUnmount(() => clearInterval(timer))

const color = (l: string) => l === 'bad' ? 'var(--danger)' : l === 'warn' ? 'var(--warn)' : 'var(--muted)'
const net = (r: Phone['report']) => r.network === 'wifi' ? `Wi-Fi${r.wifi === 'protected' ? ', with a password' : r.wifi === 'open' ? ', without a password' : ''}` : r.network === 'mobile' ? 'Mobile data' : r.network ? 'Other' : '—'
const router = computed(() => data.value?.router?.ip ? data.value.router : null)
</script>

<template>
  <header class="head">
    <div><LhPrompt path="~/phones">Phones</LhPrompt><p class="muted" style="margin: 4px 0 0">How safe your Android phones and this network are.</p></div>
    <LhButton v-if="owner" variant="primary" icon="plus" @click="adding = true">Add a phone</LhButton>
  </header>
  <p v-if="error" class="err" role="alert" style="margin: 0">{{ error }}</p>

  <section v-if="router" class="card line" aria-label="Network">
    <LhIcon name="shield" :size="22" :style="{ color: router.was ? 'var(--danger)' : 'var(--ok)' }" />
    <div v-if="router.was"><b style="color: var(--danger)">The router's hardware address has changed</b><div class="muted small">{{ router.ip }} was {{ router.was }} and is now {{ router.mac }}. If nobody replaced the router, someone may be pretending to be it. Don't sign in to anything important on this network until you know.</div></div>
    <div v-else><b>Nobody seems to be posing as the router</b><div class="muted small">{{ router.ip }} ({{ router.mac }}) has been the same since {{ fmtAgo(new Date(router.since * 1000).toISOString()) === 'just now' ? 'labhub started looking' : fmtAgo(new Date(router.since * 1000).toISOString()) }}. Watched from the computer labhub runs on.</div></div>
  </section>

  <p v-if="!data && !error" class="muted">Loading…</p>
  <div v-else-if="data && !data.phones.length" class="card pad"><h2>No phones yet</h2><p class="muted" style="margin: 0">Add your Android phone to see whether its updates, screen lock, Wi-Fi and apps are safe.</p></div>

  <template v-if="phone">
    <div v-if="data!.phones.length > 1" class="pick" role="group" aria-label="Phones"><button v-for="p in data!.phones" :key="p.id" type="button" :class="{ on: p.id === phone.id }" :aria-pressed="p.id === phone.id" @click="at = p.id; tab = 'safety'"><LhIcon name="phone" :size="16" />{{ p.name }}</button></div>
    <div class="two">
      <PhoneDevice :phone="phone" :tab="tab" :counts="counts" :owner="owner" @tab="openTab" />
      <section ref="panel" class="card panel" :aria-label="titles[tab]">
        <header class="ph"><h2>{{ titles[tab] }}</h2><button v-if="media && ['image', 'video', 'audio'].includes(tab)" type="button" class="ib" aria-label="Look again" title="Look again" @click="loadMedia"><LhIcon name="sync" :size="16" /></button></header>

        <div v-if="tab === 'safety'" class="pad">
          <p v-if="!phone.last_at" class="muted">It has not reported yet. Open the labhub app on it.</p>
          <div v-else-if="!phone.findings.length" class="fine"><LhIcon name="check" :size="34" /><b>Nothing to worry about</b><span class="muted">Its updates, screen lock, Wi-Fi and apps look safe.</span></div>
          <ul v-else class="finds"><li v-for="f in phone.findings" :key="f.key"><LhIcon :name="f.level === 'info' ? 'eye' : 'alert'" :size="18" :style="{ color: color(f.level) }" /><div><b :style="{ color: f.level === 'info' ? undefined : color(f.level) }">{{ f.title }}</b><div class="muted small">{{ f.text }}</div></div></li></ul>
        </div>

        <div v-else-if="tab === 'about'" class="pad">
          <dl>
            <div><dt>Model</dt><dd>{{ phone.report.model || '—' }}</dd></div><div><dt>Android</dt><dd>{{ phone.report.android || '—' }}</dd></div><div><dt>Security updates</dt><dd>{{ phone.report.patch || '—' }}</dd></div>
            <div><dt>Battery</dt><dd>{{ phone.report.battery == null ? '—' : `${phone.report.battery}%${phone.report.charging ? ', charging' : ''}` }}</dd></div><div><dt>Storage</dt><dd>{{ phone.report.storage_total ? `${fmtBytes(phone.report.storage_free)} free of ${fmtBytes(phone.report.storage_total)}` : '—' }}</dd></div><div><dt>Memory</dt><dd>{{ phone.report.mem_total ? `${fmtBytes(phone.report.mem_free)} free of ${fmtBytes(phone.report.mem_total)}` : '—' }}</dd></div>
            <div><dt>Network</dt><dd>{{ net(phone.report) }}{{ phone.report.vpn ? ', VPN on' : '' }}</dd></div><div><dt>Address</dt><dd>{{ phone.ip || '—' }}</dd></div><div><dt>Apps added</dt><dd>{{ phone.report.apps }}</dd></div><div><dt>Last report</dt><dd>{{ phone.last_at ? fmtAgo(phone.last_at) : 'none yet' }}</dd></div>
          </dl>
          <div v-if="ports[phone.id]?.text" role="status"><p style="margin: 0" :style="{ color: ports[phone.id]!.bad ? 'var(--warn)' : 'var(--ok)' }">{{ ports[phone.id]!.text }}</p><ul v-if="ports[phone.id]!.list?.length" class="small"><li v-for="x in ports[phone.id]!.list" :key="x.port"><span class="mono">{{ x.port }}</span> {{ x.what }}</li></ul></div>
          <div v-if="owner" class="btns"><LhButton v-if="phone.last_at" size="sm" icon="shield" :disabled="ports[phone.id]?.busy" @click="checkPorts(phone)">{{ ports[phone.id]?.busy ? 'Checking…' : 'Check for open ports' }}</LhButton><LhButton size="sm" variant="danger" @click="removing = phone">Remove phone</LhButton></div>
        </div>

        <template v-else-if="(!phone.sharing && (tab === 'files' || !media)) || (tab !== 'files' && oldApp(phone))">
      <div v-if="oldApp(phone)" class="how"><b>The labhub app on {{ phone.name }} is too old for this</b><ol><li>On the phone, <a href="/api/v1/phone/labhub.apk">download the newest app</a> (Android 11 or newer) and install it over the old one.</li><li>Open it once, so that labhub knows.</li></ol></div>
      <div v-else class="how">
        <b>File sharing is off on {{ phone.name }}</b>
        <p v-if="phone.report.share_error" style="color: var(--warn)">The phone says: {{ phone.report.share_error }}</p>
        <p v-else-if="phone.report.files_allowed === false" class="muted">Android hasn't allowed labhub to open its files yet.</p>
        <p v-else-if="phone.report.files_allowed" class="muted">Android allows it. It only needs to be turned on.</p>
        <template v-if="onAndroid"><p>If this is {{ phone.name }}, turn it on here:</p><a class="btn btn-p" href="labhub://share">Share this phone's files</a></template>
        <ol v-else><li>On the phone itself, tap the <b>labhub icon</b> among its apps. (Not this page in a browser.)</li><li>Tap <b>Share this phone's files</b>.</li><li>If Android asks, allow labhub to manage all files, then go back.</li></ol>
        <p v-if="phone.report.unrestricted === false" class="muted">If it stops whenever the phone locks: in the app, press <b>Keep it running when locked</b>.</p>
        <p class="muted small">It shows up here within a few seconds.</p>
      </div>
        </template>
        <LabFiles v-else-if="tab === 'files'" :key="device" :device="device" class="tall" />
        <p v-else-if="mediaError" class="pad err" role="alert">{{ mediaError }}</p>
        <p v-else-if="!media" class="pad muted">Reading the phone's gallery…</p>
        <template v-else>
        <p v-if="kept" class="kept" role="status"><LhIcon name="lock" :size="16" /><span><b>{{ phone.name }} is locked, away or not sharing.</b> This is what labhub kept, from {{ fmtAgo(new Date(kept.at * 1000).toISOString()) }}. Photos you have opened before can be opened again; videos and music need the phone.</span></p>
        <PhoneGallery :key="device" :device="device" :kind="tab" :media="media" @deleted="dropped" />
        </template>
      </section>
    </div>
  </template>

  <LhModal v-if="adding" title="Add a phone" :busy="busy" @close="adding = false">
    <form class="form" @submit.prevent="pair">
      <label>What to call it<input v-model="name" class="field" placeholder="my-phone" maxlength="63" autocomplete="off" spellcheck="false" autofocus required></label>
      <p class="muted small" style="margin: 0">Only add a phone that is yours, or whose owner agrees. The app shows them what it shares.</p>
      <p v-if="formError" class="err" role="alert" style="margin: 0">{{ formError }}</p>
      <div class="btns"><LhButton :disabled="busy" @click="adding = false">Cancel</LhButton><LhButton type="submit" variant="primary" :disabled="busy || !name.trim()">Continue</LhButton></div>
    </form>
  </LhModal>
  <LhModal v-if="code" :title="`Scan this with ${code.name}`" wide @close="code = null">
    <p style="margin: 0">Open the phone's camera, point it here and follow the link. The phone must be on the same Wi-Fi as labhub.</p>
    <img :src="code.qr" alt="Code to scan with the phone's camera" class="qr">
    <details class="small"><summary>The camera doesn't see a link?</summary><p>Open this address in the phone's browser:</p><p class="mono" style="overflow-wrap: anywhere; user-select: all">{{ code.link }}</p></details>
    <p class="muted small" style="margin: 0">It works once, for 15 minutes. Don't let anyone else scan it.</p>
    <div class="btns"><LhButton @click="code = null">Close</LhButton></div>
  </LhModal>
  <LhModal v-if="removing" :title="`Remove ${removing.name}?`" @close="removing = null">
    <p style="margin: 0">It stops reporting to labhub. The app stays on the phone until you uninstall it there.</p>
    <div class="btns"><LhButton autofocus @click="removing = null">Cancel</LhButton><LhButton variant="danger" @click="remove">Remove</LhButton></div>
  </LhModal>
</template>

<style scoped>
.head { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 12px; }
h2 { font-size: 17px; }
.small { font-size: 13px; }
.pad { padding: 18px 20px; display: flex; flex-direction: column; gap: 16px; }
.line { padding: 14px 18px; display: flex; align-items: center; gap: 16px; }
.line svg { flex: none; }
.finds { margin: 0; padding: 0; list-style: none; display: grid; gap: 12px; }
.finds li { display: flex; gap: 12px; overflow-wrap: anywhere; }
.finds svg { flex: none; margin-top: 2px; }
.two { display: grid; grid-template-columns: 290px minmax(0, 1fr); gap: 24px; align-items: start; }
.two > :first-child { position: sticky; top: 16px; }
@media (max-width: 899px) { .two { grid-template-columns: minmax(0, 1fr); gap: 16px; } .two > :first-child { position: static; } }
.panel { min-width: 0; min-height: 548px; overflow: hidden; } .ph { display: flex; align-items: center; justify-content: space-between; min-height: 50px; padding: 0 18px; background: var(--bar); }
.ib { width: 38px; height: 38px; border: 0; border-radius: 6px; background: transparent; cursor: pointer; } .ib:hover { background: var(--hover); }
.tall { height: 600px; }
.kept { margin: 0; padding: 12px 18px; display: flex; gap: 10px; font-size: 13px; background: var(--warn-soft); } .kept svg { flex: none; margin-top: 2px; color: var(--warn); }
.fine { padding: 60px 0; display: flex; flex-direction: column; align-items: center; gap: 6px; text-align: center; color: var(--ok); } .fine b { font-size: 17px; }
.pick { display: flex; flex-wrap: wrap; gap: 8px; } .pick button { min-height: 40px; padding: 0 16px; display: inline-flex; align-items: center; gap: 8px; border: 0; border-radius: 20px; background: var(--surface); cursor: pointer; } .pick button.on { background: var(--accent-soft); }
.how { padding: 16px 18px; font-size: 14px; } .how p { margin: 8px 0; } .how ol { margin: 8px 0 0; padding-left: 20px; display: grid; gap: 6px; }
dl { margin: 0; display: grid; grid-template-columns: repeat(auto-fit, minmax(150px, 1fr)); gap: 12px; }
dt { font-size: 12px; color: var(--muted); }
dd { margin: 0; font-size: 14px; }
.btns { display: flex; flex-wrap: wrap; justify-content: flex-end; gap: 8px; }
.form, .form label { display: flex; flex-direction: column; gap: 10px; }
.qr { align-self: center; width: min(320px, 100%); border: 14px solid #fff; border-radius: 8px; background: #fff; image-rendering: pixelated; }
</style>

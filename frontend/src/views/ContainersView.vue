<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import { RouterLink } from 'vue-router'
import ControlNote from '@/components/ControlNote.vue'
import LhButton from '@/components/LhButton.vue'
import LhIcon from '@/components/LhIcon.vue'
import LhModal from '@/components/LhModal.vue'
import LhPrompt from '@/components/LhPrompt.vue'
import LhStatus from '@/components/LhStatus.vue'
import { api, ApiError } from '@/api/client'
import { fmtSize } from '@/api/format'
import type { Container, ContainerUse, Control } from '@/api/types'

const props = defineProps<{ name: string }>()
const list = ref<Container[] | null>(null)
const error = ref('')
const control = ref<Control | null>(null) // set if it lacks permission
const query = ref('')
const all = ref(true)

const rows = computed(() => {
  const q = query.value.trim().toLowerCase()
  return (list.value ?? []).filter((c) => (all.value || c.state === 'running') && (!q || c.name.toLowerCase().includes(q) || c.image.toLowerCase().includes(q)))
    .sort((a, b) => Number(b.state === 'running') - Number(a.state === 'running'))
})
const running = computed(() => list.value?.filter((c) => c.state === 'running').length ?? 0)
const state = (c: Container) => c.state === 'running'
  ? (c.status.includes('(unhealthy)') ? { state: 'warn' as const, label: 'Unhealthy' } : { state: 'online' as const, label: 'Running' })
  : c.state === 'restarting' ? { state: 'warn' as const, label: 'Restarting' } : { state: 'offline' as const, label: c.state === 'paused' ? 'Paused' : 'Stopped' }

async function load() {
  const name = props.name
  try {
    const l = await api.containers(name)
    if (name !== props.name) return
    list.value = l
    error.value = ''
    control.value = null
    void count()
  } catch (e) {
    if (name !== props.name) return
    error.value = e instanceof Error ? e.message : 'Could not load the containers'
    if (e instanceof ApiError && e.status === 403 && !control.value) control.value = await api.control(name).catch(() => null)
  }
}

// What each one uses. Counting takes Docker a couple of seconds, so it comes apart from the list.
const use = ref<Map<string, ContainerUse> | null>(null)
let counting = false
let retryAt = 0 // agents too old for this always refuse: don't keep asking
async function count() {
  const name = props.name
  if (counting || document.hidden || Date.now() < retryAt || !running.value) return
  counting = true
  try {
    const l = await api.containerStats(name)
    if (name === props.name) use.value = new Map(l.map((u) => [u.name, u]))
  } catch {
    if (name === props.name) { use.value = null; retryAt = Date.now() + 120000 }
  } finally {
    counting = false
  }
}
const usage = (c: Container) => c.state === 'running' ? use.value?.get(c.name) : undefined

const busy = ref('')
const said = ref<{ text: string; bad: boolean } | null>(null)
const asking = ref<{ c: Container; action: 'stop' | 'restart' } | null>(null)
async function act(c: Container, action: 'start' | 'stop' | 'restart') {
  asking.value = null
  if (busy.value) return
  busy.value = c.name
  said.value = null
  try {
    await api.controlContainer(props.name, c.name, action)
    said.value = { text: `${c.name} was ${action === 'stop' ? 'stopped' : action + 'ed'}.`, bad: false }
  } catch (e) {
    said.value = { text: `${c.name}: ${e instanceof Error ? e.message : 'that did not work'}`, bad: true }
  } finally {
    busy.value = ''
    void load()
  }
}

// ---- logs ----

const reading = ref<Container | null>(null)
const logs = ref<string | null>(null)
const logError = ref('')
const pre = ref<HTMLElement | null>(null)
async function read(c: Container) {
  reading.value = c
  logs.value = null
  logError.value = ''
  try {
    const text = await api.containerLogs(props.name, c.name)
    if (reading.value !== c) return
    logs.value = text
    await nextTick()
    pre.value?.scrollTo(0, pre.value.scrollHeight) // the newest
  } catch (e) {
    logError.value = e instanceof Error ? e.message : 'Could not load the logs'
  }
}

watch(() => props.name, () => { retryAt = 0; list.value = use.value = control.value = said.value = asking.value = reading.value = null; error.value = ''; void load() }, { immediate: true })
const timer = setInterval(load, 6000)
onBeforeUnmount(() => clearInterval(timer))
</script>

<template>
  <nav aria-label="Breadcrumb" class="crumbs">
    <RouterLink to="/">Overview</RouterLink><LhIcon name="chevr" :size="14" />
    <RouterLink :to="`/servers/${encodeURIComponent(name)}`">{{ name }}</RouterLink><LhIcon name="chevr" :size="14" /><span aria-current="page">Containers</span>
  </nav>
  <header class="head">
    <LhPrompt :path="`~/servers/${name}/containers`">Containers</LhPrompt>
    <input v-if="list?.length" v-model="query" class="field search" placeholder="Search containers" aria-label="Search containers">
  </header>

  <p v-if="error" :class="control ? 'muted' : 'err'" role="alert" style="margin: 0">{{ control ? `${control.user} isn't allowed to use Docker on ${name}.` : error }}</p>
  <ControlNote v-if="control" :control="control" :server="name" />
  <p v-if="said" :role="said.bad ? 'alert' : 'status'" style="margin: 0" :style="{ color: said.bad ? 'var(--danger)' : 'var(--ok)' }">{{ said.text }}</p>

  <p v-if="use" class="sr-only">CPU is a share of one processor thread.</p>
  <section v-if="list || !error" class="card" aria-label="Containers">
    <div class="bar-title" style="padding: 6px 8px 6px 16px">
      <h2 style="font: inherit">{{ name }}</h2>
      <div class="seg" role="group" aria-label="Which containers">
        <button class="btn btn-sm" :aria-pressed="all" @click="all = true">All {{ list?.length ?? '' }}</button>
        <button class="btn btn-sm" :aria-pressed="!all" @click="all = false">Running {{ list ? running : '' }}</button>
      </div>
    </div>
    <p v-if="!list" class="muted msg">Loading containers…</p>
    <p v-else-if="!rows.length" class="muted msg">{{ list.length ? 'No containers match.' : 'There are no containers on this server.' }}</p>
    <div v-else style="overflow-x: auto">
      <table class="t" style="min-width: 820px">
        <thead><tr><th scope="col" class="lbl">Container</th><th scope="col" class="lbl" style="width: 15%">State</th><th scope="col" class="lbl num" style="width: 80px">CPU</th><th scope="col" class="lbl num" style="width: 110px">Memory</th><th scope="col" class="lbl" style="width: 18%">Ports</th><th scope="col" style="width: 260px"><span class="sr-only">Actions</span></th></tr></thead>
        <tbody>
          <tr v-for="c in rows" :key="c.name">
            <th scope="row"><div class="mono">{{ c.name }}</div><div class="muted small">{{ c.image }}</div></th>
            <td><LhStatus v-bind="state(c)" /><div class="muted small">{{ c.status }}</div></td>
            <td class="mono num">{{ usage(c) ? `${usage(c)!.cpu.toFixed(1)}%` : '—' }}</td><td class="mono num">{{ usage(c) ? fmtSize(usage(c)!.mem) : '—' }}</td>
            <td class="muted small">{{ c.ports || '—' }}</td>
            <td class="acts">
              <span v-if="busy === c.name" class="muted">Working…</span>
              <template v-else>
                <LhButton size="sm" :aria-label="`Logs of ${c.name}`" @click="read(c)">Logs</LhButton>
                <template v-if="c.state === 'running' || c.state === 'restarting'">
                  <LhButton size="sm" :disabled="!!busy" :aria-label="`Restart ${c.name}`" @click="asking = { c, action: 'restart' }">Restart</LhButton>
                  <LhButton size="sm" variant="danger" :disabled="!!busy" :aria-label="`Stop ${c.name}`" @click="asking = { c, action: 'stop' }">Stop</LhButton>
                </template>
                <LhButton v-else-if="c.state !== 'paused'" size="sm" :disabled="!!busy" :aria-label="`Start ${c.name}`" @click="act(c, 'start')">Start</LhButton>
              </template>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </section>

  <LhModal v-if="asking" :title="`${asking.action === 'stop' ? 'Stop' : 'Restart'} ${asking.c.name}?`" @close="asking = null">
    <p style="margin: 0">What it provides on <b>{{ name }}</b> will be {{ asking.action === 'stop' ? 'unavailable until it is started again' : 'interrupted for a moment' }}. Its files are kept.</p>
    <div class="btns"><LhButton autofocus @click="asking = null">Cancel</LhButton><LhButton variant="danger" @click="act(asking.c, asking.action)">{{ asking.action === 'stop' ? 'Stop it' : 'Restart it' }}</LhButton></div>
  </LhModal>

  <LhModal v-if="reading" :title="`Logs of ${reading.name}`" wide @close="reading = null">
    <p v-if="logError" class="err" role="alert" style="margin: 0">{{ logError }}</p>
    <p v-else-if="logs === null" class="muted" style="margin: 0">Loading…</p>
    <pre v-else ref="pre" class="mono logs" tabindex="0" aria-label="Latest log lines">{{ logs || 'It has written nothing.' }}</pre>
    <div class="btns"><LhButton icon="sync" @click="read(reading)">Refresh</LhButton><LhButton variant="primary" @click="reading = null">Close</LhButton></div>
  </LhModal>
</template>

<style scoped>
.crumbs { display: flex; flex-wrap: wrap; align-items: center; gap: 6px; color: var(--muted); }
.crumbs a { color: var(--muted); text-decoration: none; }
.crumbs a:hover { color: var(--text); }
.crumbs span { color: var(--text); font-weight: 500; }
.head { display: flex; flex-wrap: wrap; align-items: flex-end; justify-content: space-between; gap: 16px; }
.search { width: min(100%, 300px); }
.msg { margin: 0; padding: 32px 20px; text-align: center; }
th, td { padding: 10px 16px; text-align: left; font-weight: 400; overflow-wrap: anywhere; }
.small { font-size: 12px; }
th.num, td.num { text-align: right; white-space: nowrap; }
.acts { white-space: nowrap; text-align: right; }
.acts > * + * { margin-left: 6px; }
.btns { display: flex; justify-content: flex-end; gap: 8px; margin-top: 8px; }
.logs { margin: 0; max-height: 60vh; overflow: auto; padding: 12px; border-radius: 6px; background: #000; color: #D4D4D8; font-size: 12px; line-height: 1.5; white-space: pre-wrap; }
</style>

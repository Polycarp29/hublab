<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref } from 'vue'
import LhButton from '@/components/LhButton.vue'
import LhModal from '@/components/LhModal.vue'
import LhPrompt from '@/components/LhPrompt.vue'
import LhStatus from '@/components/LhStatus.vue'
import RunOutput from '@/components/RunOutput.vue'
import ScheduleField from '@/components/ScheduleField.vue'
import { api } from '@/api/client'
import { fmtAgo, fmtSchedule, runChip } from '@/api/format'
import { useServersStore } from '@/stores/servers'
import type { Job, Run, ScriptSpec } from '@/api/types'

const store = useServersStore()
onBeforeUnmount(store.startPolling())
const choices = computed(() => store.list.filter((s) => s.caps.includes('shell')))

const jobs = ref<Job<ScriptSpec>[] | null>(null)
const error = ref('')
const msg = (e: unknown, other: string) => e instanceof Error ? e.message : other
async function load() {
  try { jobs.value = await api.jobs<ScriptSpec>('script'); error.value = '' } catch (e) { error.value = msg(e, 'Could not load the scripts') }
}
void load()
const timer = setInterval(load, 3000)
onBeforeUnmount(() => clearInterval(timer))
const lastOn = (j: Job, server: string): Run | null => j.last.find((r) => r.server === server) ?? null
const going = (j: Job) => j.servers.length > 0 && j.servers.every((s) => lastOn(j, s)?.status === 'running')

const watching = ref<{ id: number; title: string } | null>(null)
const asking = ref<Job<ScriptSpec> | null>(null)
async function run(j: Job) {
  asking.value = null
  error.value = ''
  try {
    const { runs } = await api.runJob(j.id)
    if (runs.length === 1) watching.value = { id: runs[0]!, title: j.name }
    await load()
  } catch (e) { error.value = msg(e, 'Could not start it') }
}
// On many servers at once, a slip is costly: ask.
const press = (j: Job<ScriptSpec>) => { if (j.servers.length > 1) asking.value = j; else void run(j) }

const history = ref<{ job: Job; runs: Run[] } | null>(null)
async function showHistory(j: Job) {
  try { history.value = { job: j, runs: await api.runs(j.id) } } catch (e) { error.value = msg(e, 'Could not load it') }
}

const form = reactive({ name: '', text: '', servers: [] as string[], schedule: '' })
const editing = ref<null | 'new' | Job<ScriptSpec>>(null)
const saving = ref(false)
const formError = ref('')
function edit(j: 'new' | Job<ScriptSpec>) {
  Object.assign(form, j === 'new' ? { name: '', text: '', servers: choices.value.length === 1 ? [choices.value[0]!.name] : [], schedule: '' } : { name: j.name, text: j.spec.text, servers: [...j.servers], schedule: j.schedule })
  formError.value = ''
  editing.value = j
}
async function save() {
  const was = editing.value
  saving.value = true
  formError.value = ''
  const job = { kind: 'script' as const, name: form.name, servers: form.servers, schedule: form.schedule, spec: { text: form.text } }
  try {
    if (was === 'new') await api.createJob(job)
    else if (was) await api.updateJob(was.id, job)
    editing.value = null
    await load()
  } catch (e) { formError.value = msg(e, 'Could not save it') } finally { saving.value = false }
}
const deleting = ref<Job | null>(null)
async function remove() {
  const j = deleting.value
  deleting.value = null
  if (!j) return
  try { await api.deleteJob(j.id); await load() } catch (e) { error.value = msg(e, 'Could not delete it') }
}
const summary = (t: string) => t.split('\n').map((l) => l.trim()).find((l) => l && !l.startsWith('#')) ?? ''
</script>

<template>
  <header class="head">
    <div><LhPrompt path="~/run">Run</LhPrompt><p class="muted" style="margin: 4px 0 0">Commands for one server or many, now or on a schedule.</p></div>
    <LhButton v-if="!editing" variant="primary" icon="plus" @click="edit('new')">New script</LhButton>
  </header>
  <p v-if="error" class="err" role="alert" style="margin: 0">{{ error }}</p>

  <form v-if="editing" class="card form" @submit.prevent="save">
    <h2>{{ editing === 'new' ? 'New script' : `Change ${editing.name}` }}</h2>
    <label>Name<input v-model="form.name" class="field" required maxlength="80" placeholder="Nightly backup" autocomplete="off"></label>
    <label>Commands<textarea v-model="form.text" class="field mono" rows="8" required placeholder="df -h&#10;docker ps" spellcheck="false" /><small class="muted">Run with bash, as the user labhub runs as there, from its home folder. They can't ask questions, and may take up to two hours.</small></label>
    <fieldset><legend>Where</legend><label v-for="s in choices" :key="s.name" class="chk"><input v-model="form.servers" type="checkbox" :value="s.name">{{ s.name }}<span v-if="!s.online" class="muted">(offline)</span></label></fieldset>
    <div class="lab">When<ScheduleField v-model="form.schedule" /></div>
    <p v-if="formError" class="err" role="alert" style="margin: 0">{{ formError }}</p>
    <div class="btns"><LhButton @click="editing = null">Cancel</LhButton><LhButton type="submit" variant="primary" :disabled="saving || !form.servers.length">{{ saving ? 'Saving…' : 'Save' }}</LhButton></div>
  </form>

  <p v-if="!jobs && !error" class="muted">Loading…</p>
  <div v-else-if="jobs && !jobs.length && !editing" class="card form"><h2>No scripts yet</h2><p class="muted" style="margin: 0">Save something you run often, such as a backup or an update check.</p></div>

  <section v-for="j in jobs ?? []" :key="j.id" class="card job" :aria-label="j.name">
    <div class="top">
      <div style="min-width: 0"><h2>{{ j.name }}</h2><div class="mono muted one">{{ summary(j.spec.text) }}</div></div>
      <div class="btns"><LhButton variant="primary" icon="chevr" :disabled="going(j)" @click="press(j)">{{ going(j) ? 'Running…' : 'Run' }}</LhButton><LhButton @click="showHistory(j)">History</LhButton><LhButton @click="edit(j)">Change</LhButton><LhButton variant="danger" @click="deleting = j">Delete</LhButton></div>
    </div>
    <div class="state"><span class="muted">{{ fmtSchedule(j.schedule) }}</span></div>
    <ul class="servers">
      <li v-for="s in j.servers" :key="s"><b>{{ s }}</b>
        <template v-if="lastOn(j, s)"><LhStatus v-bind="runChip(lastOn(j, s)!.status)" /><span class="muted">{{ lastOn(j, s)!.status === 'failed' ? lastOn(j, s)!.summary + ' · ' : '' }}{{ fmtAgo(lastOn(j, s)!.started_at) }}</span><button type="button" class="link" @click="watching = { id: lastOn(j, s)!.id, title: `${j.name} on ${s}` }">Output</button></template>
        <span v-else class="muted">Never run</span>
      </li>
    </ul>
  </section>

  <RunOutput v-if="watching" v-bind="watching" @close="watching = null; load()" />
  <LhModal v-if="history && !watching" :title="`History of ${history.job.name}`" wide @close="history = null">
    <p v-if="!history.runs.length" class="muted" style="margin: 0">Nothing yet.</p>
    <ul v-else class="hist"><li v-for="r in history.runs" :key="r.id"><LhStatus v-bind="runChip(r.status)" /><div style="flex: 1; min-width: 160px"><b>{{ r.server }}</b> {{ r.summary }}<div class="muted small">{{ fmtAgo(r.started_at) }} · {{ r.by || 'on schedule' }}</div></div><LhButton size="sm" @click="watching = { id: r.id, title: `${history.job.name} on ${r.server}` }">Output</LhButton></li></ul>
  </LhModal>
  <LhModal v-if="asking" :title="`Run ${asking.name} on ${asking.servers.length} servers?`" @close="asking = null">
    <p style="margin: 0">On {{ asking.servers.join(', ') }}, all at once:</p><pre class="mono">{{ asking.spec.text }}</pre>
    <div class="btns"><LhButton autofocus @click="asking = null">Cancel</LhButton><LhButton variant="primary" @click="run(asking)">Run</LhButton></div>
  </LhModal>
  <LhModal v-if="deleting" :title="`Delete ${deleting.name}?`" @close="deleting = null">
    <p style="margin: 0">The script and its history are deleted. If it is running, it is stopped.</p>
    <div class="btns"><LhButton autofocus @click="deleting = null">Cancel</LhButton><LhButton variant="danger" @click="remove">Delete</LhButton></div>
  </LhModal>
</template>

<style scoped>
.head, .top { display: flex; flex-wrap: wrap; align-items: flex-end; justify-content: space-between; gap: 12px; }
.top { align-items: flex-start; }
h2 { font-size: 16px; }
.form, .job { padding: 18px 20px; display: flex; flex-direction: column; gap: 14px; }
.form > label, .lab { display: flex; flex-direction: column; gap: 6px; font-size: 13px; font-weight: 500; }
.form small { font-weight: 400; }
textarea.field { padding: 10px 12px; resize: vertical; background: #000; color: #D4D4D8; font-size: 13px; line-height: 1.5; }
fieldset { margin: 0; padding: 0; border: 0; display: flex; flex-wrap: wrap; gap: 8px 18px; } legend { margin-bottom: 6px; font-size: 13px; font-weight: 500; }
.chk { display: inline-flex; align-items: center; gap: 8px; font-size: 14px; } .chk input { width: 17px; height: 17px; }
.btns { display: flex; flex-wrap: wrap; justify-content: flex-end; gap: 8px; }
.one { margin-top: 4px; font-size: 12px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.state { font-size: 13px; }
.servers, .hist { margin: 0; padding: 0; list-style: none; }
.servers li, .hist li { display: flex; flex-wrap: wrap; align-items: center; gap: 4px 12px; padding: 7px 0; border-top: 1px solid var(--line); font-size: 13px; overflow-wrap: anywhere; }
.hist { max-height: 55vh; overflow: auto; } .small { font-size: 12px; }
.link { padding: 0; border: 0; background: none; color: var(--accent); text-decoration: underline; cursor: pointer; font: inherit; }
pre { margin: 0; max-height: 30vh; overflow: auto; padding: 10px; border-radius: 6px; background: #000; color: #D4D4D8; font-size: 12px; white-space: pre-wrap; }
</style>

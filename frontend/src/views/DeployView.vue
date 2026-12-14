<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import EnvEditor from '@/components/EnvEditor.vue'
import FolderPicker from '@/components/FolderPicker.vue'
import LhButton from '@/components/LhButton.vue'
import LhModal from '@/components/LhModal.vue'
import LhPrompt from '@/components/LhPrompt.vue'
import LhStatus from '@/components/LhStatus.vue'
import RunOutput from '@/components/RunOutput.vue'
import { api } from '@/api/client'
import { fmtAgo, runChip } from '@/api/format'
import { useServersStore } from '@/stores/servers'
import type { DeploySpec, GitInfo, Job, Run } from '@/api/types'

const store = useServersStore()
onBeforeUnmount(store.startPolling())
const choices = computed(() => store.list.filter((s) => s.caps.includes('shell')))
const folderServer = computed(() => form.source === 'folder' ? form.from : form.server)
const canBrowse = computed(() => { const s = store.list.find((x) => x.name === folderServer.value); return !!s?.online && s.caps.includes('files') })

const jobs = ref<Job<DeploySpec>[] | null>(null)
const error = ref('')
const msg = (e: unknown, other: string) => e instanceof Error ? e.message : other
async function load() {
  try { jobs.value = await api.jobs<DeploySpec>('deploy'); error.value = '' } catch (e) { error.value = msg(e, 'Could not load the projects') }
}
void load()
const timer = setInterval(load, 3000)
onBeforeUnmount(() => clearInterval(timer))
const last = (j: Job): Run | null => j.last[0] ?? null
const running = (j: Job) => last(j)?.status === 'running'

const watching = ref<{ id: number; title: string } | null>(null)
async function deploy(j: Job, commit = '') {
  error.value = ''
  try {
    const { runs } = await api.runJob(j.id, commit)
    history.value = null
    watching.value = { id: runs[0]!, title: commit ? `Taking ${j.name} back` : `Deploying ${j.name}` }
    void load()
  } catch (e) { error.value = msg(e, 'Could not start it') }
}

// ---- earlier versions ----

const history = ref<{ job: Job; runs: Run[] } | null>(null)
async function showHistory(j: Job) {
  try { history.value = { job: j, runs: await api.runs(j.id) } } catch (e) { error.value = msg(e, 'Could not load it') }
}
// What is live: where the last attempt ended up.
const live = computed(() => {
  const r = history.value?.runs.find((x) => x.status !== 'running' && x.commit_to)
  return r ? (r.status === 'ok' ? r.commit_to : r.summary.includes('previous one is running') ? r.commit_from : '') : ''
})
const canReturn = (r: Run) => r.status === 'ok' && !!r.commit_to && r.commit_to !== live.value
  && history.value!.runs.find((x) => x.status === 'ok' && x.commit_to === r.commit_to) === r
const returning = ref<Run | null>(null)
function goBack() {
  const r = returning.value, h = history.value
  returning.value = null
  if (r && h) void deploy(h.job, r.commit_to)
}

// ---- adding and changing ----

const blank = () => ({ name: '', server: '', source: 'folder' as DeploySpec['source'], from: '', repo: '', folder: '', branch: '', command: '', health: '', project: '', keep: '', undo: true, auto: false })
const form = reactive(blank())
const editing = ref<null | 'new' | Job<DeploySpec>>(null)
const saving = ref(false)
const formError = ref('')
function edit(j: 'new' | Job<DeploySpec>) {
  Object.assign(form, blank(), j === 'new' ? { server: choices.value.length === 1 ? choices.value[0]!.name : '' } : { ...j.spec, from: j.spec.from_server, keep: (j.spec.keep ?? []).join('\n'), name: j.name, server: j.servers[0] })
  formError.value = ''
  editing.value = j
}
async function save() {
  const was = editing.value
  saving.value = true
  formError.value = ''
  const folder = form.folder.trim().replace(/(.)\/+$/, '$1')
  const job = { kind: 'deploy' as const, name: form.name.trim() || (form.source === 'repo' ? form.repo.replace(/\.git$/, '').split(/[/:]/).pop() : folder.split('/').pop()) || '', servers: [form.server], schedule: '',
    spec: { source: form.source, from_server: form.source === 'folder' ? form.from : '', repo: form.source === 'repo' ? form.repo.trim() : '', project: form.source ? form.project.trim() : '', keep: form.source ? form.keep.split('\n').map((k) => k.trim()).filter(Boolean) : [],
      folder: form.source === 'repo' ? '' : folder, branch: form.branch.trim(), command: form.command.trim(), health: form.health.trim(), undo: form.undo, auto: form.auto } }
  try {
    if (was === 'new') {
      const made = await api.createJob(job) as Job<DeploySpec>
      if (made.spec.source) settings.value = made // the next thing to see to
    }
    else if (was) await api.updateJob(was.id, job)
    editing.value = null
    await load()
  } catch (e) { formError.value = msg(e, 'Could not save it') } finally { saving.value = false }
}
const settings = ref<Job<DeploySpec> | null>(null)

// What that folder would deploy.
const git = ref<GitInfo | null>(null)
const gitError = ref('')
let gitTimer: ReturnType<typeof setTimeout> | null = null
watch(() => [editing.value, form.source, form.from, form.folder, form.branch] as const, ([on, source, from, folder, branch]) => {
  git.value = null
  gitError.value = ''
  if (gitTimer) clearTimeout(gitTimer)
  if (!on || source !== 'folder' || !from || !folder.startsWith('/')) return
  gitTimer = setTimeout(async () => {
    try {
      const g = await api.git(from, folder.trim().replace(/(.)\/+$/, '$1'), branch.trim())
      if (form.folder === folder && form.from === from) git.value = g
    } catch (e) { if (form.folder === folder && form.from === from) gitError.value = msg(e, 'Could not look at that folder') }
  }, 500)
})
onBeforeUnmount(() => { if (gitTimer) clearTimeout(gitTimer) })
const browsing = ref(false)
const seen = ref('')
const deleting = ref<Job | null>(null)
const alsoStop = ref(false)
async function remove() {
  const j = deleting.value
  deleting.value = null
  if (!j) return
  error.value = ''
  try { await api.deleteJob(j.id, alsoStop.value && !!(j.spec as DeploySpec).source); await load() } catch (e) { error.value = msg(e, 'Could not remove it') }
}
</script>

<template>
  <header class="head">
    <div><LhPrompt path="~/deploy">Deploy</LhPrompt><p class="muted" style="margin: 4px 0 0">Send a project's code to a server, build it and start it.</p></div>
    <LhButton v-if="!editing" variant="primary" icon="plus" @click="edit('new')">Add project</LhButton>
  </header>
  <p v-if="error" class="err" role="alert" style="margin: 0">{{ error }}</p>

  <form v-if="editing" class="card form" @submit.prevent="save">
    <h2>{{ editing === 'new' ? 'Add a project' : `Change ${editing.name}` }}</h2>
    <fieldset v-if="editing === 'new'"><legend>Where is the code?</legend>
      <label class="chk"><input v-model="form.source" type="radio" value="folder"><span>In a folder on my laptop or another server<small class="muted">Labhub sends what you have committed. Nothing else is needed.</small></span></label>
      <label class="chk"><input v-model="form.source" type="radio" value="repo"><span>On GitHub or another git address<small class="muted">The server fetches it itself.</small></span></label>
      <label class="chk"><input v-model="form.source" type="radio" value=""><span>Already on the server, as a git project<small class="muted">It is updated where it is.</small></span></label>
    </fieldset>
    <template v-if="form.source === 'folder'">
      <div class="two"><label>The code is on<select v-model="form.from" class="field" required><option value="" disabled>Choose…</option><option v-for="s in choices" :key="s.name" :value="s.name">{{ s.name }}{{ s.online ? '' : ' (offline)' }}</option></select></label>
        <label>Branch<input v-model="form.branch" class="field mono" placeholder="The one checked out" autocomplete="off" spellcheck="false"></label></div>
      <label>Folder<span class="pick"><input v-model="form.folder" class="field mono" required pattern="/.*" title="A full path starting with /" placeholder="/home/me/my-project" autocomplete="off" spellcheck="false"><LhButton v-if="canBrowse" icon="folder" @click="seen = ''; browsing = true">Browse</LhButton></span>
        <small v-if="git" style="color: var(--ok)">Will send <span class="mono">{{ git.commit.slice(0, 7) }}</span> “{{ git.subject }}”<span v-if="git.changed" style="color: var(--warn)"> · {{ git.changed }} changed {{ git.changed === 1 ? 'file is' : 'files are' }} not committed, so not sent</span></small>
        <small v-else-if="gitError" style="color: var(--warn)">{{ gitError }}</small></label>
    </template>
    <div v-else-if="form.source === 'repo'" class="two"><label>Git address<input v-model="form.repo" class="field mono" required placeholder="https://github.com/me/project.git" autocomplete="off" spellcheck="false"></label><label>Branch<input v-model="form.branch" class="field mono" placeholder="The main one" autocomplete="off" spellcheck="false"></label></div>
    <div class="two">
      <label>{{ form.source ? 'Deploy to' : 'Server' }}<select v-model="form.server" class="field" required :disabled="editing !== 'new' && !!form.source"><option value="" disabled>Choose a server…</option><option v-for="s in choices" :key="s.name" :value="s.name">{{ s.name }}</option></select></label>
      <label>Name<input v-model="form.name" class="field" maxlength="80" placeholder="The folder's name" autocomplete="off"></label>
    </div>
    <label v-if="!form.source">Project folder<span class="pick"><input v-model="form.folder" class="field mono" required pattern="/.*" title="A full path starting with /" placeholder="/home/me/my-project" autocomplete="off" spellcheck="false"><LhButton v-if="canBrowse" icon="folder" @click="seen = ''; browsing = true">Browse</LhButton></span><small class="muted">A git project that is already on the server.</small></label>
    <label>How to build and start it<textarea v-model="form.command" class="field mono" rows="2" placeholder="docker compose up -d --build" spellcheck="false" /><small class="muted">Runs in the project's folder. Empty: docker compose up -d --build</small></label>
    <label>Check this address afterwards<input v-model="form.health" class="field mono" type="url" placeholder="http://localhost:8000" autocomplete="off"><small class="muted">From the server itself. Without one, starting without an error counts as working.</small></label>
    <details v-if="form.source"><summary>More</summary>
      <label>Folders to keep between versions<textarea v-model="form.keep" class="field mono" rows="2" placeholder="storage/app&#10;uploads" spellcheck="false" /><small class="muted">Where the app saves files, one per line. Labhub notices the obvious ones itself. Docker's own volumes are always kept.</small></label>
      <label>Docker project name<input v-model="form.project" class="field mono" :disabled="editing !== 'new'" placeholder="One of its own" autocomplete="off" spellcheck="false"><small class="muted">Only to take over an app that already runs on that server with its data: give the name <span class="mono">docker compose ls</span> shows there.</small></label>
    </details>
    <label class="chk"><input v-model="form.undo" type="checkbox"><span>If it doesn't work, go back to the previous version<small class="muted">The code goes back. Changes to a database don't.</small></span></label>
    <label class="chk"><input v-model="form.auto" type="checkbox"><span>Deploy by itself when there is new code<small class="muted">Looks every 5 minutes. A version that failed isn't tried again.</small></span></label>
    <p v-if="formError" class="err" role="alert" style="margin: 0">{{ formError }}</p>
    <div class="btns"><LhButton @click="editing = null">Cancel</LhButton><LhButton type="submit" variant="primary" :disabled="saving">{{ saving ? 'Saving…' : 'Save' }}</LhButton></div>
  </form>

  <p v-if="!jobs && !error" class="muted">Loading…</p>
  <div v-else-if="jobs && !jobs.length && !editing" class="card form"><h2>No projects yet</h2><p class="muted" style="margin: 0">Add one, then deploying it takes a single press.</p></div>

  <section v-for="j in jobs ?? []" :key="j.id" class="card job" :aria-label="j.name">
    <div class="top">
      <div style="min-width: 0"><h2>{{ j.name }}</h2><div class="mono muted where"><template v-if="j.spec.source">{{ j.spec.source === 'repo' ? j.spec.repo : `${j.spec.from_server}:${j.spec.folder}` }} → {{ j.servers[0] }}</template><template v-else>{{ j.servers[0] }}:{{ j.spec.folder }}</template></div></div>
      <div class="btns">
        <LhButton v-if="running(j)" variant="primary" @click="watching = { id: last(j)!.id, title: `Deploying ${j.name}` }">See progress</LhButton>
        <LhButton v-else variant="primary" icon="upload" @click="deploy(j)">Deploy</LhButton>
        <LhButton v-if="j.spec.source" icon="key" @click="settings = j">Settings{{ j.env_names.length ? ` (${j.env_names.length})` : '' }}</LhButton><LhButton @click="showHistory(j)">History</LhButton><LhButton @click="edit(j)">Change</LhButton><LhButton variant="danger" @click="deleting = j; alsoStop = false">Remove</LhButton>
      </div>
    </div>
    <div class="state">
      <template v-if="last(j)"><LhStatus v-bind="runChip(last(j)!.status)" /><span>{{ running(j) ? '' : last(j)!.summary }}</span><span class="muted">{{ fmtAgo(last(j)!.started_at) }}</span><button v-if="!running(j)" type="button" class="link" @click="watching = { id: last(j)!.id, title: j.name }">Output</button></template>
      <span v-else class="muted">Never deployed from here</span>
      <span v-if="j.spec.auto" class="chip">automatic</span>
    </div>
  </section>

  <EnvEditor v-if="settings" :job="settings" @close="settings = null" @saved="settings = null; load()" />
  <RunOutput v-if="watching" v-bind="watching" @close="watching = null; load()" />

  <LhModal v-if="history && !watching && !returning" :title="`History of ${history.job.name}`" wide @close="history = null">
    <p v-if="!history.runs.length" class="muted" style="margin: 0">Nothing yet.</p>
    <ul v-else class="hist">
      <li v-for="r in history.runs" :key="r.id">
        <LhStatus v-bind="runChip(r.status)" /><div class="grow"><div><span v-if="r.commit_to" class="mono">{{ r.commit_to.slice(0, 7) }} </span>{{ r.summary }}</div><div class="muted small">{{ fmtAgo(r.started_at) }} · {{ r.by || 'by itself' }}</div></div>
        <LhButton size="sm" @click="watching = { id: r.id, title: history.job.name }">Output</LhButton><LhButton v-if="canReturn(r)" size="sm" @click="returning = r">Go back to this</LhButton>
      </li>
    </ul>
  </LhModal>
  <LhModal v-if="returning && history" :title="`Go back to ${returning.commit_to.slice(0, 7)}?`" @close="returning = null">
    <p style="margin: 0"><b>{{ history.job.name }}</b> will be built and started as it was {{ fmtAgo(returning.started_at) }}. Changes to its database since then stay, which an older version may not expect.</p>
    <p v-if="(history.job.spec as DeploySpec).auto" class="muted" style="margin: 0">It deploys by itself, so the next new code will replace this again.</p>
    <div class="btns"><LhButton autofocus @click="returning = null">Cancel</LhButton><LhButton variant="danger" @click="goBack">Go back</LhButton></div>
  </LhModal>
  <LhModal v-if="browsing" :title="`Choose the project on ${folderServer}`" wide @close="browsing = false">
    <FolderPicker :server="folderServer" :start="form.folder" @change="seen = $event?.path ?? ''" />
    <div class="btns"><LhButton @click="browsing = false">Cancel</LhButton><LhButton variant="primary" :disabled="!seen" @click="form.folder = seen; browsing = false">Use this folder</LhButton></div>
  </LhModal>
  <LhModal v-if="deleting" :title="`Remove ${deleting.name}?`" @close="deleting = null">
    <p style="margin: 0">Labhub forgets this project, its settings and its history.{{ (deleting.spec as DeploySpec).source ? '' : ' The project itself stays on the server, running as it is.' }}</p>
    <label v-if="(deleting.spec as DeploySpec).source" class="chk row"><input v-model="alsoStop" type="checkbox"><span>Also stop it and delete its code on {{ deleting.servers[0] }}<small class="muted">Its data in Docker volumes and kept folders stays.</small></span></label>
    <div class="btns"><LhButton autofocus @click="deleting = null">Cancel</LhButton><LhButton variant="danger" @click="remove">Remove</LhButton></div>
  </LhModal>
</template>

<style scoped>
.head, .top { display: flex; flex-wrap: wrap; align-items: flex-end; justify-content: space-between; gap: 12px; }
.top { align-items: flex-start; }
h2 { font-size: 16px; }
.form, .job { padding: 18px 20px; display: flex; flex-direction: column; gap: 14px; }
.form label { display: flex; flex-direction: column; gap: 6px; font-size: 13px; font-weight: 500; }
.form small { font-weight: 400; }
.two { display: grid; grid-template-columns: repeat(auto-fit, minmax(220px, 1fr)); gap: 14px; }
.pick { display: flex; gap: 8px; } .pick .field { flex: 1; min-width: 0; }
textarea.field { padding: 10px 12px; resize: vertical; }
.form .chk { flex-direction: row; align-items: flex-start; gap: 10px; }
.chk span { display: flex; flex-direction: column; } .chk input { width: 17px; height: 17px; margin-top: 2px; }
.btns { display: flex; flex-wrap: wrap; justify-content: flex-end; gap: 8px; }
fieldset { margin: 0; padding: 0; border: 0; display: flex; flex-direction: column; gap: 10px; } legend { margin-bottom: 8px; font-size: 13px; font-weight: 600; }
details { font-size: 13px; } summary { cursor: pointer; color: var(--accent); } details label { margin-top: 12px; }
.chk.row { display: flex; gap: 10px; font-size: 14px; } small { font-size: 12px; }
.where { margin-top: 4px; font-size: 12px; overflow-wrap: anywhere; }
.state { display: flex; flex-wrap: wrap; align-items: center; gap: 6px 12px; font-size: 13px; overflow-wrap: anywhere; }
.link { padding: 0; border: 0; background: none; color: var(--accent); text-decoration: underline; cursor: pointer; font: inherit; }
.hist { margin: 0; padding: 0; list-style: none; max-height: 55vh; overflow: auto; }
.hist li { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 12px; padding: 10px 2px; border-top: 1px solid var(--line); font-size: 13px; }
.grow { flex: 1 1 200px; min-width: 0; } .small { font-size: 12px; }
</style>

<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import LhPrompt from '@/components/LhPrompt.vue'
import LhButton from '@/components/LhButton.vue'
import LhIcon from '@/components/LhIcon.vue'
import FolderPicker from '@/components/FolderPicker.vue'
import LhModal from '@/components/LhModal.vue'
import { api } from '@/api/client'
import { fmtAgo, schedules, syncProgress } from '@/api/format'
import { useServersStore } from '@/stores/servers'
import { useAuthStore } from '@/stores/auth'
import type { SyncJob } from '@/api/types'

const route = useRoute()
const router = useRouter()
const store = useServersStore()
const canEdit = useAuthStore().can('operator')
onBeforeUnmount(store.startPolling())
const choices = computed(() => store.list.filter((s) => s.caps.includes('sync')))

// ---- list ----

const jobs = ref<SyncJob[]>([])
const loaded = ref(false)
const error = ref('')
const jobError = ref<Record<number, string>>({})
async function load() {
  try {
    jobs.value = await api.syncJobs()
    loaded.value = true
    error.value = ''
  } catch (e) {
    error.value = msg(e, 'Could not load sync jobs')
  }
}
const msg = (e: unknown, other: string) => e instanceof Error ? e.message : other
void load()
const timer = setInterval(load, 2000)
onBeforeUnmount(() => clearInterval(timer))

async function act(j: SyncJob, what: () => Promise<void>) {
  jobError.value = { ...jobError.value, [j.id]: '' }
  try { await what() } catch (e) { jobError.value = { ...jobError.value, [j.id]: msg(e, 'That did not work') } }
  await load()
}
const setSchedule = (j: SyncJob, e: Event) => act(j, () => api.scheduleSync(j.id, Number((e.target as HTMLSelectElement).value)))

const isOff = (name: string) => store.updatedAt != null && !store.list.find((s) => s.name === name)?.online
const waitingFor = (j: SyncJob) => [...new Set([j.src_server, j.dst_server])].filter(isOff)

function state(j: SyncJob): { text: string; color: string } {
  if (j.run) {
    return { text: syncProgress(j.run), color: 'var(--text)' }
  }
  const off = waitingFor(j)
  if (off.length && j.status !== 'failed') return { text: `${off.join(' and ')} ${off.length > 1 ? 'are' : 'is'} offline${j.every_minutes ? ". This runs when they're back" : ''}`, color: 'var(--warn)' }
  if (!j.status) return { text: j.every_minutes ? 'Starts within a minute' : 'Never run', color: 'var(--muted)' }
  const when = j.finished_at ? ` · ${fmtAgo(j.finished_at)}` : ''
  const color = j.status === 'ok' ? 'var(--ok)' : j.status === 'failed' ? 'var(--danger)' : 'var(--warn)'
  return { text: (j.status === 'failed' ? 'Failed: ' : '') + j.message + when, color }
}

// ---- new job ----

const str = (v: unknown) => typeof v === 'string' ? v : ''
const adding = ref(!!route.query.server)
const saving = ref(false)
const formError = ref('')
const blank = () => ({ name: '', src_server: '', src_path: '', dst_server: '', dst_path: '', every_minutes: 0 })
const form = reactive({ ...blank(), src_server: str(route.query.server), src_path: str(route.query.path) })

// "/home/me/" and "/home//me" mean "/home/me".
const tidy = (p: string) => p.trim().replace(/\/{2,}/g, '/').replace(/(.)\/$/, '$1')
function closeForm() {
  adding.value = false
  formError.value = ''
  Object.assign(form, blank())
  if (route.query.server) void router.replace({ name: 'sync' })
}
async function create() {
  saving.value = true
  formError.value = ''
  try {
    const src_path = tidy(form.src_path)
    await api.createSync({
      ...form, src_path, dst_path: tidy(form.dst_path),
      name: form.name.trim() || `${src_path.split('/').pop() || form.src_server} to ${form.dst_server}`,
    })
    closeForm()
    await load()
  } catch (e) {
    formError.value = msg(e, 'Could not create the job')
  } finally {
    saving.value = false
  }
}

// ---- choosing a folder by clicking ----

const browsing = ref<'' | 'src' | 'dst'>('')
const seen = ref('')
function browse(which: 'src' | 'dst') {
  seen.value = ''
  browsing.value = which
}
function useFolder() {
  if (browsing.value === 'src') form.src_path = seen.value
  else if (browsing.value === 'dst') form.dst_path = seen.value
  browsing.value = ''
}

const deleting = ref<SyncJob | null>(null)
async function remove() {
  const j = deleting.value
  deleting.value = null
  if (j) await act(j, () => api.deleteSync(j.id))
}
</script>

<template>
  <header class="head">
    <div>
      <LhPrompt path="~/sync">Sync</LhPrompt>
      <p class="muted" style="margin: 4px 0 0">Copy new and changed files from one server's folder to another's. Nothing is ever deleted.</p>
    </div>
    <LhButton v-if="canEdit && !adding" variant="primary" icon="plus" @click="adding = true">New sync</LhButton>
  </header>

  <form v-if="adding && canEdit" class="card form" @submit.prevent="create">
    <h2 style="font-size: 16px">New sync</h2>
    <div class="pair">
      <fieldset>
        <legend>Copy from</legend>
        <select v-model="form.src_server" class="field" aria-label="Copy from server" required>
          <option value="" disabled>Choose a server…</option>
          <option v-for="s in choices" :key="s.name" :value="s.name">{{ s.name }}</option>
        </select>
        <div class="pathrow">
          <input v-model="form.src_path" class="field mono" aria-label="Copy from folder" placeholder="/home/me/photos" spellcheck="false" autocomplete="off" required pattern="\s*/.*" title="A full path starting with /">
          <LhButton size="sm" icon="folder" :disabled="!form.src_server" @click="browse('src')">Browse</LhButton>
        </div>
      </fieldset>
      <fieldset>
        <legend>Copy to</legend>
        <select v-model="form.dst_server" class="field" aria-label="Copy to server" required>
          <option value="" disabled>Choose a server…</option>
          <option v-for="s in choices" :key="s.name" :value="s.name">{{ s.name }}</option>
        </select>
        <div class="pathrow">
          <input v-model="form.dst_path" class="field mono" aria-label="Copy to folder" placeholder="/backup/photos" spellcheck="false" autocomplete="off" required pattern="\s*/.*" title="A full path starting with /">
          <LhButton size="sm" icon="folder" :disabled="!form.dst_server" @click="browse('dst')">Browse</LhButton>
        </div>
      </fieldset>
      <fieldset>
        <legend>When</legend>
        <select v-model="form.every_minutes" class="field" aria-label="Schedule">
          <option v-for="s in schedules" :key="s.v" :value="s.v">{{ s.label }}</option>
        </select>
        <input v-model="form.name" class="field" aria-label="Name" placeholder="Name (optional)" maxlength="80" autocomplete="off">
      </fieldset>
    </div>
    <p class="muted" style="margin: 0; font-size: 13px">Both folders must already exist. If a file was changed in the destination, the source's version replaces it.</p>
    <p v-if="formError" class="err" role="alert" style="margin: 0">{{ formError }}</p>
    <div style="display: flex; gap: 8px">
      <LhButton type="submit" variant="primary" :disabled="saving">{{ saving ? 'Saving…' : 'Create' }}</LhButton>
      <LhButton @click="closeForm">Cancel</LhButton>
    </div>
  </form>

  <p v-if="error" class="err" role="alert" style="margin: 0">{{ error }}</p>

  <div v-if="loaded && !jobs.length && !adding" class="card form">
    <h2 style="font-size: 18px">No sync jobs yet</h2>
    <p class="muted" style="margin: 0">Use one to keep a backup of a folder on another server, for example.</p>
  </div>

  <section v-for="j in jobs" :key="j.id" class="card job" :aria-label="j.name">
    <div class="top">
      <div style="min-width: 0">
        <h2 style="font-size: 16px">{{ j.name }}</h2>
        <div class="mono route">
          <span>{{ j.src_server }}:{{ j.file ? `${j.src_path === '/' ? '' : j.src_path}/${j.file}` : j.src_path }}</span><LhIcon name="chevr" :size="14" /><span>{{ j.dst_server }}:{{ j.dst_path }}</span>
        </div>
      </div>
      <div v-if="canEdit" class="acts">
        <select class="field small" :value="j.every_minutes" :aria-label="`Schedule of ${j.name}`" @change="setSchedule(j, $event)">
          <option v-for="s in schedules" :key="s.v" :value="s.v">{{ s.label }}</option>
          <option v-if="!schedules.some((s) => s.v === j.every_minutes)" :value="j.every_minutes">Every {{ j.every_minutes }} minutes</option>
        </select>
        <LhButton v-if="j.run" size="sm" icon="x" @click="act(j, () => api.stopSync(j.id))">Stop</LhButton>
        <LhButton v-else size="sm" variant="primary" icon="sync" :disabled="waitingFor(j).length > 0" @click="act(j, () => api.runSync(j.id))">Run now</LhButton>
        <LhButton size="sm" variant="danger" @click="deleting = j">Delete</LhButton>
      </div>
    </div>
    <progress v-if="j.run?.phase === 'copying'" :value="j.run.bytes" :max="j.run.total_bytes || 1" :aria-label="`Progress of ${j.name}`" />
    <div role="status" style="font-size: 13px; overflow-wrap: anywhere" :style="{ color: state(j).color }">{{ state(j).text }}</div>
    <p v-if="jobError[j.id]" class="err" role="alert" style="margin: 0">{{ jobError[j.id] }}</p>
  </section>

  <LhModal v-if="browsing" :title="`Choose a folder on ${browsing === 'src' ? form.src_server : form.dst_server}`" wide @close="browsing = ''">
    <FolderPicker :server="browsing === 'src' ? form.src_server : form.dst_server" :start="tidy(browsing === 'src' ? form.src_path : form.dst_path)" :can-create="browsing === 'dst'" @change="seen = $event?.path ?? ''" />
    <div style="display: flex; justify-content: flex-end; gap: 8px">
      <LhButton @click="browsing = ''">Cancel</LhButton>
      <LhButton variant="primary" :disabled="!seen" @click="useFolder">Use this folder</LhButton>
    </div>
  </LhModal>

  <LhModal v-if="deleting" title="Delete this sync job?" @close="deleting = null">
    <p style="margin: 0"><b>{{ deleting.name }}</b> will stop running. Files that were already copied stay where they are.</p>
    <div style="display: flex; justify-content: flex-end; gap: 8px; margin-top: 8px">
      <LhButton autofocus @click="deleting = null">Cancel</LhButton>
      <LhButton variant="danger" @click="remove">Delete job</LhButton>
    </div>
  </LhModal>
</template>

<style scoped>
.head, .top { display: flex; flex-wrap: wrap; align-items: flex-end; justify-content: space-between; gap: 12px; }
.top { align-items: flex-start; }
.form, .job { padding: 20px 24px; display: flex; flex-direction: column; gap: 12px; }
.pair { display: grid; grid-template-columns: repeat(auto-fit, minmax(240px, 1fr)); gap: 16px; }
fieldset { border: 0; padding: 0; margin: 0; min-width: 0; display: flex; flex-direction: column; gap: 8px; }
legend { padding: 0; margin-bottom: 8px; font-weight: 600; }
.route { display: flex; flex-wrap: wrap; align-items: center; gap: 6px; margin-top: 6px; font-size: 13px; color: var(--muted); overflow-wrap: anywhere; }
.pathrow { display: flex; gap: 8px; align-items: center; }
.pathrow .field { flex: 1; min-width: 0; }
.acts { display: flex; flex-wrap: wrap; gap: 8px; }
.small { min-height: 36px; font-size: 13px; }
progress { width: 100%; height: 6px; accent-color: var(--accent); }
</style>

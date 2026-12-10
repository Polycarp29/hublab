<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import FolderPicker from './FolderPicker.vue'
import LhButton from './LhButton.vue'
import LhModal from './LhModal.vue'
import { api } from '@/api/client'
import { schedules, syncProgress } from '@/api/format'
import { useServersStore } from '@/stores/servers'
import type { Listing, SyncJob } from '@/api/types'

// Copy a file or folder to another server, once or again and again, from the file manager.
const props = defineProps<{ server: string; path: string; file?: boolean; mode: 'copy' | 'sync' }>()
const emit = defineEmits<{ close: [] }>()
const store = useServersStore()

const base = computed(() => props.path.split('/').pop() || '')
const folder = computed(() => props.file ? '' : base.value) // '' for a file, or for /
const verb = computed(() => props.mode === 'copy' ? 'Copy' : 'Sync')
const source = computed(() => props.file ? { src_path: props.path.slice(0, -base.value.length - 1) || '/', file: base.value } : { src_path: props.path, file: '' })
const choices = computed(() => store.list.filter((s) => s.online && s.caps.includes('sync') && s.caps.includes('files')))
const others = computed(() => choices.value.filter((s) => s.name !== props.server))

const to = ref('')
watch(others, (o) => { if (!to.value && o.length) to.value = o[0]!.name }, { immediate: true })
const at = ref<Listing | null>(null)
const inOwn = ref(!!folder.value) // in a folder of the same name
const every = ref(props.mode === 'sync' ? 60 : 0)
const busy = ref(false)
const error = ref('')

const join = (dir: string, n: string) => dir === '/' ? `/${n}` : `${dir}/${n}`
const target = computed(() => !at.value ? '' : inOwn.value && folder.value ? join(at.value.path, folder.value) : at.value.path)
const there = computed(() => at.value && inOwn.value ? at.value.entries.find((e) => e.name === folder.value) ?? null : null)
const clash = computed(() => props.file ? at.value?.entries.find((e) => e.name === base.value) ?? null : null)
const isNew = computed(() => inOwn.value && !!folder.value && !there.value)

// ---- start, then watch it run ----

const job = ref<SyncJob | null>(null)
let timer: ReturnType<typeof setInterval> | null = null
onBeforeUnmount(() => { if (timer) clearInterval(timer) })

async function start() {
  const dst_server = to.value, dst_path = target.value
  busy.value = true
  error.value = ''
  try {
    if (there.value && there.value.type !== 'dir') throw new Error(`A file named ${folder.value} is already there. Choose another folder.`)
    if (clash.value && clash.value.type !== 'file') throw new Error(`Something else named ${base.value} is already there. Choose another folder.`)
    if (isNew.value) await api.makeFolder(dst_server, dst_path)
    // Sending the same folder to the same place again uses the job that is already there.
    const jobs = await api.syncJobs()
    const { src_path, file } = source.value
    const once = props.mode === 'copy'
    let j = jobs.find((x) => x.src_server === props.server && x.src_path === src_path && x.file === file && x.dst_server === dst_server && x.dst_path === dst_path && (once || !x.once))
    if (!j) {
      j = await api.createSync({ name: `${(base.value || props.server).slice(0, 40)} to ${dst_server}`.slice(0, 80), src_server: props.server, src_path, file, dst_server, dst_path, every_minutes: every.value, once })
    } else if (!once && j.every_minutes !== every.value) await api.scheduleSync(j.id, every.value)
    if (!j.run) await api.runSync(j.id)
    const id = j.id
    job.value = { ...j, run: { phase: 'waiting', files: 0, total_files: 0, bytes: 0, total_bytes: 0, current: '' } }
    const look = async () => {
      try {
        const now = (await api.syncJobs()).find((x) => x.id === id)
        // A one-off copy disappears once it has worked.
        if (now) job.value = now
        else if (job.value?.once) job.value = { ...job.value, run: null, status: 'ok', message: 'Copied' }
        if (job.value && !job.value.run && timer) { clearInterval(timer); timer = null }
      } catch { /* try again */ }
    }
    timer = setInterval(look, 1000)
    await look()
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Could not start the sync'
  } finally {
    busy.value = false
  }
}

const resultColor = computed(() => job.value?.status === 'ok' ? 'var(--ok)' : job.value?.status === 'failed' ? 'var(--danger)' : 'var(--warn)')
const headline = computed(() => {
  const j = job.value
  if (!j || j.run) return `${props.mode === 'copy' ? 'Copying' : 'Syncing'} ${base.value || '/'}`
  return j.status === 'ok' ? `${verb.value} finished` : j.status === 'partial' ? `${verb.value} finished with problems` : j.status === 'stopped' ? `${verb.value} stopped` : `${verb.value} failed`
})
async function stop() {
  try { if (job.value) await api.stopSync(job.value.id) } catch (e) { error.value = e instanceof Error ? e.message : 'Could not stop it' }
}
</script>

<template>
  <LhModal :title="job ? headline : `${verb} ${base || '/'} to…`" :busy="busy" wide @close="emit('close')">
    <template v-if="!job">
      <p class="muted mono" style="margin: 0; font-size: 12px">From {{ server }}:{{ path }}</p>
      <p v-if="!others.length" class="warn" role="status">No other server that allows sync and files is online. You can still copy to another folder on {{ server }}.</p>
      <label class="lab">Server
        <select v-model="to" class="field">
          <option value="" disabled>Choose a server…</option>
          <option v-for="s in choices" :key="s.name" :value="s.name">{{ s.name }}{{ s.name === server ? ' (this server)' : '' }}</option>
        </select>
      </label>
      <template v-if="to">
        <div class="lab">Put it in<FolderPicker :server="to" @change="at = $event" /></div>
        <label v-if="folder" class="chk"><input v-model="inOwn" type="checkbox"> In its own folder, named {{ folder }}</label>
        <label v-if="mode === 'sync'" class="lab">Keep it up to date
          <select v-model="every" class="field">
            <option v-for="s in schedules" :key="s.v" :value="s.v">{{ s.v ? `Now, then ${s.label.toLowerCase()}` : 'Now, and when I press Run' }}</option>
          </select>
        </label>
        <p v-if="target" class="goes">{{ file ? 'The file goes' : 'Files go' }} to <b class="mono">{{ to }}:{{ target }}</b>.
          <template v-if="isNew">That folder will be made.</template>
          <template v-else-if="file">{{ clash ? `The ${base} already there will be replaced.` : '' }}</template>
          <template v-else>Files there with the same names but different contents will be replaced.</template>
        </p>
      </template>
      <p v-if="error" class="err" role="alert" style="margin: 0">{{ error }}</p>
      <div class="btns">
        <LhButton :disabled="busy" @click="emit('close')">Cancel</LhButton>
        <LhButton variant="primary" :icon="mode === 'copy' ? 'copy' : 'sync'" :disabled="busy || !target" @click="start">{{ busy ? 'Starting…' : mode === 'copy' ? 'Copy' : 'Start sync' }}</LhButton>
      </div>
    </template>

    <template v-else>
      <p class="muted mono" style="margin: 0; font-size: 12px">{{ server }}:{{ path }} → {{ job.dst_server }}:{{ job.dst_path }}</p>
      <progress v-if="job.run" :value="job.run.phase === 'copying' ? job.run.bytes : undefined" :max="job.run.total_bytes || 1" aria-label="Sync progress" />
      <p role="status" style="margin: 0" :style="{ color: job.run ? undefined : resultColor }">{{ job.run ? syncProgress(job.run) : job.message || 'Finished' }}</p>
      <p class="muted" style="margin: 0; font-size: 13px">{{ job.run ? 'You can close this: it keeps going.' : job.once && job.status === 'ok' ? '' : 'It is on the Sync page, where you can run it again.' }}</p>
      <p v-if="error" class="err" role="alert" style="margin: 0">{{ error }}</p>
      <div class="btns">
        <LhButton v-if="job.run" @click="stop">Stop</LhButton>
        <LhButton v-else :to="`/files/${encodeURIComponent(job.dst_server)}?path=${encodeURIComponent(job.dst_path)}`" icon="folder" @click="emit('close')">{{ file ? 'See it there' : 'See the files there' }}</LhButton>
        <LhButton variant="primary" @click="emit('close')">Close</LhButton>
      </div>
    </template>
  </LhModal>
</template>

<style scoped>
.lab { display: flex; flex-direction: column; gap: 6px; font-size: 13px; font-weight: 500; }
.lab > * { font-weight: 400; }
.chk { display: flex; align-items: center; gap: 8px; font-size: 13px; }
.chk input { width: 16px; height: 16px; }
.goes { margin: 0; font-size: 13px; }
.goes b { font-size: 12px; }
.warn { margin: 0; font-size: 13px; color: var(--warn); }
.btns { display: flex; flex-wrap: wrap; justify-content: flex-end; gap: 8px; margin-top: 4px; }
progress { width: 100%; height: 8px; accent-color: var(--accent); }
</style>

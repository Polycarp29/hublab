<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { RouterLink } from 'vue-router'
import ControlNote from '@/components/ControlNote.vue'
import LhButton from '@/components/LhButton.vue'
import LhIcon from '@/components/LhIcon.vue'
import LhModal from '@/components/LhModal.vue'
import LhPrompt from '@/components/LhPrompt.vue'
import { api, ApiError } from '@/api/client'
import { fmtSize } from '@/api/format'
import { isWindowsName } from '@/desk/skin'
import type { Task, TaskList } from '@/api/types'

const props = defineProps<{ name: string }>()

const list = ref<TaskList | null>(null)
const error = ref('')
const said = ref('')
const query = ref('')
const whose = ref<'can' | 'all'>('all')
const sort = ref<'cpu' | 'mem' | 'name'>('cpu')
const win = computed(() => isWindowsName(props.name))
const SHOWN = 200
const session = ['explorer.exe', 'sihost.exe', 'gnome-shell', 'gnome-session-b', 'gnome-session-i', 'Xorg', 'Xwayland', 'kwin_wayland', 'kwin_x11', 'plasmashell', 'gdm3', 'gdm-wayland-ses', 'sddm', 'lightdm', 'Xtigervnc', 'openbox']

const id = (t: Task) => `${t.pid}:${t.start}`
const can = (t: Task) => !t.protected && (t.mine || !!list.value?.control.all)
const rows = computed(() => {
  const q = query.value.trim().toLowerCase()
  return (list.value?.tasks ?? [])
    .filter((t) => (whose.value === 'all' || can(t)) && (!q || t.name.toLowerCase().includes(q) || t.user.toLowerCase().includes(q) || String(t.pid) === q))
    .sort((a, b) => sort.value === 'name' ? a.name.localeCompare(b.name) || a.pid - b.pid : sort.value === 'cpu' ? b.cpu - a.cpu || b.mem - a.mem : b.mem - a.mem)
})

let busyLoading = false
async function load() {
  if (busyLoading || asking.value) return // don't move things about while someone decides
  busyLoading = true
  const name = props.name
  try {
    const l = await api.tasks(name)
    if (name !== props.name) return
    list.value = l
    error.value = ''
  } catch (e) {
    if (name === props.name) error.value = e instanceof Error ? e.message : 'Could not load the programs'
  } finally {
    busyLoading = false
  }
}

// ---- ending one ----

const asking = ref<Task | null>(null)
const force = ref(false)
const busy = ref(false)
const failed = ref('')
function ask(t: Task) {
  asking.value = t
  force.value = false
  failed.value = said.value = ''
}
async function end() {
  const t = asking.value
  if (!t || busy.value) return
  busy.value = true
  failed.value = ''
  try {
    const { gone } = await api.endTask(props.name, t, force.value)
    if (gone) {
      said.value = `${t.name} has ended.`
      asking.value = null
    } else if (force.value) {
      failed.value = `${t.name} still hasn't ended. It may be waiting for a disk or the network.`
    } else {
      force.value = true
      failed.value = `${t.name} was asked to close but is still running. You can force it: it won't get to save anything.`
    }
  } catch (e) {
    if (e instanceof ApiError && e.status === 410) { said.value = `${t.name} had already ended.`; asking.value = null }
    else failed.value = e instanceof Error ? e.message : 'That did not work'
  } finally {
    busy.value = false
    void load()
  }
}

watch(() => props.name, () => { list.value = null; error.value = said.value = ''; asking.value = null; void load() }, { immediate: true })
const timer = setInterval(load, 3000)
onBeforeUnmount(() => clearInterval(timer))
</script>

<template>
  <nav aria-label="Breadcrumb" class="crumbs">
    <RouterLink to="/">Overview</RouterLink><LhIcon name="chevr" :size="14" />
    <RouterLink :to="`/servers/${encodeURIComponent(name)}`">{{ name }}</RouterLink><LhIcon name="chevr" :size="14" /><span aria-current="page">Task manager</span>
  </nav>
  <header class="head">
    <LhPrompt :path="`~/servers/${name}/tasks`">Task manager</LhPrompt>
    <input v-model="query" class="field search" placeholder="Search programs or users" aria-label="Search programs">
  </header>

  <p v-if="error" class="err" role="alert" style="margin: 0">{{ error }}<template v-if="list"> · showing the last list</template></p>
  <p v-if="said" class="ok" role="status">{{ said }}</p>
  <ControlNote v-if="list" :windows="win" :control="list.control" :server="name" />

  <section v-if="list || !error" class="card" aria-label="Programs">
    <div class="bar-title" style="padding: 6px 8px 6px 16px">
      <h2 style="font: inherit">{{ rows.length }} running</h2>
      <div class="seg" role="group" aria-label="Which programs">
        <button class="btn btn-sm" :aria-pressed="whose === 'all'" @click="whose = 'all'">All</button>
        <button class="btn btn-sm" :aria-pressed="whose === 'can'" @click="whose = 'can'">Ones I can end</button>
      </div>
    </div>
    <p v-if="!list" class="muted msg">Loading programs…</p>
    <p v-else-if="!rows.length" class="muted msg">No programs match.</p>
    <div v-else style="position: relative; overflow-x: auto">
      <table class="t" style="min-width: 560px">
        <thead>
          <tr>
            <th scope="col" :aria-sort="sort === 'name' ? 'ascending' : 'none'"><button type="button" @click="sort = 'name'">Program<LhIcon v-if="sort === 'name'" name="up" :size="12" /></button></th>
            <th scope="col" style="width: 18%"><span>User</span></th>
            <th scope="col" class="r" style="width: 14%" :aria-sort="sort === 'cpu' ? 'descending' : 'none'"><button type="button" @click="sort = 'cpu'">CPU<LhIcon v-if="sort === 'cpu'" name="up" :size="12" style="transform: rotate(180deg)" /></button></th>
            <th scope="col" class="r" style="width: 16%" :aria-sort="sort === 'mem' ? 'descending' : 'none'"><button type="button" @click="sort = 'mem'">Memory<LhIcon v-if="sort === 'mem'" name="up" :size="12" style="transform: rotate(180deg)" /></button></th>
            <th scope="col" :style="{ width: win ? '130px' : '100px' }"><span class="sr-only">Action</span></th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="t in rows.slice(0, SHOWN)" :key="id(t)">
            <th scope="row"><span class="mono">{{ t.name }}</span> <span class="muted num">{{ t.pid }}</span></th>
            <td class="muted">{{ t.user }}</td>
            <td class="mono r" :style="{ color: t.cpu >= 25 ? 'var(--warn)' : undefined }">{{ t.cpu.toFixed(1) }}%</td>
            <td class="mono r">{{ fmtSize(t.mem) }}</td>
            <td class="r">
              <LhButton v-if="can(t)" size="sm" variant="danger" :aria-label="`End ${t.name}, number ${t.pid}`" @click="ask(t)">{{ win ? 'End task' : 'End' }}</LhButton>
              <span v-else class="muted lock" :title="t.protected ? 'The server or labhub depends on it' : `Belongs to ${t.user}`"><LhIcon name="lock" :size="14" /><span class="sr-only">{{ t.protected ? 'Protected' : `Belongs to ${t.user}` }}</span></span>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
    <p v-if="rows.length > SHOWN" class="muted more">Showing the first {{ SHOWN }}. Search to find the others.</p>
  </section>

  <LhModal v-if="asking" :title="force ? `Force ${asking.name} to end?` : `End ${asking.name}?`" :busy="busy" @close="asking = null">
    <p style="margin: 0">It runs on <b>{{ name }}</b><template v-if="asking.user"> as <b>{{ asking.user }}</b></template> (number {{ asking.pid }}). Unsaved work in it is lost.</p>
    <p v-if="session.includes(asking.name)" class="warn">{{ win ? "This is part of the desktop on that computer's own screen. Ending it can leave its taskbar or whole screen blank." : "This runs the whole desktop on that computer's own screen. Ending it signs that person out and closes everything they have open." }}</p>
    <p v-else-if="!asking.mine" class="warn">This belongs to the system or another person. Ending the wrong one can stop things others rely on.</p>
    <p v-if="failed" class="err" role="alert" style="margin: 0">{{ failed }}</p>
    <div style="display: flex; justify-content: flex-end; gap: 8px; margin-top: 8px">
      <LhButton autofocus :disabled="busy" @click="asking = null">Cancel</LhButton>
      <LhButton variant="danger" :disabled="busy" @click="end">{{ busy ? 'Ending…' : force ? 'Force it to end' : 'End it' }}</LhButton>
    </div>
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
.ok { margin: 0; color: var(--ok); }
.warn { margin: 0; color: var(--warn); font-size: 13px; }
.more { margin: 0; padding: 10px 16px; font-size: 13px; }
th, td { padding: 6px 16px; text-align: left; font-weight: 400; font-size: 13px; overflow-wrap: anywhere; }
thead th { font-size: 12px; color: var(--muted); }
thead button { display: inline-flex; align-items: center; gap: 4px; min-height: 30px; padding: 0; border: 0; background: none; color: inherit; font: inherit; cursor: pointer; }
.r { text-align: right; }
.num { font-size: 11px; }
.lock { display: inline-flex; padding: 10px; }
tbody tr { height: 49px; }
</style>

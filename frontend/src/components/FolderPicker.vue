<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import FileGlyph from './FileGlyph.vue'
import LhIcon from './LhIcon.vue'
import { api } from '@/api/client'
import { isWindowsName } from '@/desk/skin'
import type { Listing } from '@/api/types'

// Choose a folder on a server by clicking through it: the one on screen is the one chosen.
const props = withDefaults(defineProps<{ server: string; start?: string; canCreate?: boolean }>(), { start: '', canCreate: false })
const emit = defineEmits<{ change: [listing: Listing | null] }>()

const path = ref(props.start)
const listing = ref<Listing | null>(null)
const loading = ref(false)
const error = ref('')
const newName = ref('')
let seq = 0

const win = computed(() => isWindowsName(props.server))
const join = (dir: string, n: string) => dir === '/' ? `/${n}` : `${dir}/${n}`
const folders = computed(() => (listing.value?.entries ?? []).filter((e) => e.type === 'dir' && !(e.hidden ?? (!win.value && e.name.startsWith('.'))))
  .sort((a, b) => a.name.localeCompare(b.name, undefined, { numeric: true })))
const crumbs = computed(() => {
  const parts = (listing.value?.path ?? '').split('/').filter(Boolean)
  return [{ label: win.value ? 'This PC' : '/', path: '/' }, ...parts.map((p, i) => ({ label: p, path: '/' + parts.slice(0, i + 1).join('/') }))]
})

async function go(to: string) {
  const mine = ++seq
  loading.value = true
  try {
    const l = await api.files(props.server, to)
    if (mine !== seq) return
    path.value = l.path
    listing.value = l
    error.value = ''
    emit('change', l)
  } catch (e) {
    if (mine !== seq) return
    error.value = e instanceof Error ? e.message : 'Could not open the folder'
    if (!listing.value && to) return void go('') // where it should start isn't there: use the home folder
    if (!listing.value) emit('change', null)
  } finally {
    if (mine === seq) loading.value = false
  }
}
async function create() {
  const n = newName.value.trim()
  if (!listing.value || !n) return
  if (n === '.' || n === '..' || n.includes('/')) { error.value = 'Enter a name without any slashes'; return }
  const to = join(listing.value.path, n)
  try {
    await api.makeFolder(props.server, to)
    newName.value = ''
    await go(to)
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Could not make the folder'
  }
}

watch(() => props.server, (now, before) => {
  seq++
  listing.value = null
  error.value = ''
  emit('change', null)
  if (now) void go(before === undefined ? props.start : '')
}, { immediate: true })
</script>

<template>
  <div class="picker">
    <nav class="crumbs" aria-label="Chosen folder">
      <template v-for="(c, i) in crumbs" :key="c.path">
        <LhIcon v-if="i" name="chevr" :size="11" class="muted" />
        <button type="button" :aria-current="i === crumbs.length - 1 ? 'true' : undefined" @click="go(c.path)">{{ c.label }}</button>
      </template>
    </nav>
    <p v-if="error" class="err note" role="alert">{{ error }}</p>
    <ul v-if="listing" :aria-busy="loading">
      <li v-for="f in folders" :key="f.name"><button type="button" @click="go(join(listing.path, f.name))"><FileGlyph dir :name="f.name" :size="20" /><span>{{ f.name }}</span></button></li>
      <li v-if="!folders.length" class="muted note">No folders inside this one.</li>
    </ul>
    <p v-else-if="!error" class="muted note">Loading…</p>
    <div v-if="canCreate && listing && !(win && listing.path === '/')" class="new">
      <input v-model="newName" class="field" aria-label="New folder name" placeholder="New folder name" autocomplete="off" spellcheck="false" @keydown.enter.prevent="create">
      <button type="button" class="btn btn-sm" :disabled="!newName.trim()" @click="create">Make folder</button>
    </div>
  </div>
</template>

<style scoped>
.picker { border: 1px solid var(--line2); border-radius: 6px; overflow: hidden; }
.crumbs { display: flex; flex-wrap: wrap; align-items: center; gap: 1px; min-height: 40px; padding: 2px 8px; background: var(--bar); font-size: 13px; }
.crumbs button { min-height: 32px; padding: 0 5px; border: 0; border-radius: 4px; background: transparent; cursor: pointer; overflow-wrap: anywhere; }
.crumbs button:hover { background: var(--accent-soft); }
.crumbs [aria-current] { font-weight: 600; color: var(--accent); }
ul { margin: 0; padding: 4px; list-style: none; height: 190px; overflow: auto; }
li button { width: 100%; min-height: 36px; padding: 2px 8px; display: flex; align-items: center; gap: 9px; border: 0; border-radius: 4px; background: transparent; text-align: left; font-size: 13px; cursor: pointer; overflow-wrap: anywhere; }
li button:hover { background: var(--accent-soft); }
.note { margin: 0; padding: 10px 12px; font-size: 13px; }
.new { display: flex; gap: 8px; padding: 8px; border-top: 1px solid var(--line); }
.new .field { flex: 1; min-width: 0; min-height: 36px; }
</style>

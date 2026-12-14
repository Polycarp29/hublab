<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import FileGlyph from '@/components/FileGlyph.vue'
import LhIcon from '@/components/LhIcon.vue'
import { api } from '@/api/client'
import { fmtSize } from '@/api/format'
import { useServersStore } from '@/stores/servers'
import type { Listing } from '@/api/types'

// Choose a file on one of the servers.
const props = defineProps<{ ext?: string }>()
const emit = defineEmits<{ pick: [v: { server: string; path: string } | null] }>()
const store = useServersStore()
if (!store.list.length) void store.refresh()
const choices = computed(() => store.list.filter((s) => s.online && s.caps.includes('files')))
const server = ref('')
watch(choices, (c) => { if (!server.value && c.length) server.value = c[0]!.name }, { immediate: true })

const listing = ref<Listing | null>(null)
const error = ref('')
const chosen = ref('')
let seq = 0
async function go(path: string) {
  const mine = ++seq
  chosen.value = ''
  emit('pick', null)
  try {
    const l = await api.files(server.value, path)
    if (mine === seq) { listing.value = l; error.value = '' }
  } catch (e) { if (mine === seq) error.value = e instanceof Error ? e.message : 'Could not open the folder' }
}
watch(server, (s) => { listing.value = null; if (s) void go('') }, { immediate: true })
const join = (n: string) => listing.value!.path === '/' ? `/${n}` : `${listing.value!.path}/${n}`
const rows = computed(() => (listing.value?.entries ?? []).filter((e) => e.type === 'dir' || e.type === 'file' && (!props.ext || e.name.toLowerCase().endsWith(props.ext)))
  .sort((a, b) => Number(b.type === 'dir') - Number(a.type === 'dir') || b.mtime - a.mtime))
const up = computed(() => { const p = listing.value?.path ?? '/'; return p === '/' ? '' : p.slice(0, p.lastIndexOf('/')) || '/' })
function pick(n: string) {
  chosen.value = n
  emit('pick', { server: server.value, path: join(n) })
}
</script>

<template>
  <div class="sf">
    <label>Server<select v-model="server" class="field"><option v-for="s in choices" :key="s.name" :value="s.name">{{ s.name }}</option></select></label>
    <div class="box">
      <div class="where"><button type="button" :disabled="!up" aria-label="Up one folder" @click="go(up)"><LhIcon name="up" :size="16" /></button><span class="mono">{{ listing?.path ?? '…' }}</span></div>
      <p v-if="error" class="err">{{ error }}</p>
      <ul>
        <li v-for="e in rows" :key="e.name"><button type="button" :class="{ on: chosen === e.name }" :aria-pressed="e.type === 'file' ? chosen === e.name : undefined" @click="e.type === 'dir' ? go(join(e.name)) : pick(e.name)"><FileGlyph :dir="e.type === 'dir'" :name="e.name" :size="20" /><span>{{ e.name }}</span><small v-if="e.type === 'file'" class="muted">{{ fmtSize(e.size) }}</small></button></li>
        <li v-if="listing && !rows.length" class="muted none">{{ ext ? `No folders or ${ext} files here.` : 'This folder is empty.' }}</li>
      </ul>
    </div>
  </div>
</template>

<style scoped>
.sf, label { display: flex; flex-direction: column; gap: 8px; font-size: 13px; }
.box { border: 1px solid var(--line2); border-radius: 6px; overflow: hidden; }
.where { display: flex; align-items: center; gap: 8px; padding: 4px 8px; background: var(--bar); overflow-wrap: anywhere; }
.where button { width: 32px; height: 32px; flex: none; border: 0; background: transparent; cursor: pointer; }
.where button:disabled { opacity: .4; }
ul { margin: 0; padding: 4px; list-style: none; height: 210px; overflow: auto; }
li button { width: 100%; min-height: 36px; padding: 2px 8px; display: flex; align-items: center; gap: 9px; border: 0; border-radius: 4px; background: transparent; text-align: left; cursor: pointer; overflow-wrap: anywhere; }
li button span { flex: 1; }
li button:hover, li button.on { background: var(--accent-soft); }
.none, .err { margin: 0; padding: 10px; }
</style>

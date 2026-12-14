<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { RouterLink } from 'vue-router'
import FileGlyph from './FileGlyph.vue'
import LhIcon from './LhIcon.vue'
import { api } from '@/api/client'
import { isWindowsName } from '@/desk/skin'

// One folder and, once opened, the folders inside it.
const props = defineProps<{ server: string; path: string; label: string; current: string; hidden: boolean; rev: number }>()

const open = ref(false)
const names = ref<string[] | null>(null)
const failed = ref(false)
let seq = 0
let hid = new Set<string>()

const join = (n: string) => props.path === '/' ? `/${n}` : `${props.path}/${n}`
const shown = computed(() => (names.value ?? []).filter((n) => props.hidden || !hid.has(n)))

async function load() {
  const mine = ++seq
  try {
    const l = await api.files(props.server, props.path)
    if (mine !== seq) return
    // Links are left out: they could lead round in circles.
    hid = new Set(l.entries.filter((e) => e.hidden ?? (!isWindowsName(props.server) && e.name.startsWith('.'))).map((e) => e.name))
    names.value = l.entries.filter((e) => e.type === 'dir' && !e.link).map((e) => e.name).sort((a, b) => a.localeCompare(b, undefined, { numeric: true }))
    failed.value = false
  } catch {
    if (mine === seq) { names.value = []; failed.value = true }
  }
}
function toggle() {
  open.value = !open.value
  if (open.value && !names.value) void load()
}

// Open the way down to the folder on screen.
watch(() => props.current, (c) => {
  if (c.startsWith(props.path === '/' ? '/' : props.path + '/') || c === props.path) {
    if (!open.value) toggle()
  }
}, { immediate: true })
watch(() => props.rev, () => { if (open.value) void load(); else names.value = null })
</script>

<template>
  <li>
    <div class="node" :class="{ on: current === path }">
      <button type="button" class="tw" :aria-expanded="open" :aria-label="`${open ? 'Close' : 'Open'} ${label}`" @click="toggle">
        <LhIcon v-if="!names || shown.length || !open" name="chevr" :size="13" :style="{ transform: open ? 'rotate(90deg)' : undefined }" />
      </button>
      <RouterLink :to="{ name: 'files', params: { name: server }, query: { path } }" :aria-current-value="current === path ? 'page' : 'false'" :title="path">
        <FileGlyph dir :name="label" :size="18" /><span>{{ label }}</span>
      </RouterLink>
    </div>
    <p v-if="open && failed" class="muted no">Can't be opened</p>
    <ul v-else-if="open && shown.length">
      <FolderTree v-for="n in shown" :key="n" :server="server" :path="join(n)" :label="n" :current="current" :hidden="hidden" :rev="rev" />
    </ul>
  </li>
</template>

<style scoped>
li { list-style: none; }
ul { margin: 0 0 0 11px; padding: 0 0 0 4px; border-left: 1px solid var(--line); }
.node { display: flex; align-items: center; border-radius: 4px; min-width: 0; }
.node:hover { background: var(--hover); }
.node.on { background: var(--accent-soft); }
.node.on a { color: var(--accent); }
.tw { flex: none; width: 24px; height: 32px; display: inline-flex; align-items: center; justify-content: center; padding: 0; border: 0; background: transparent; color: var(--muted); cursor: pointer; }
a { flex: 1; min-width: 0; min-height: 32px; display: flex; align-items: center; gap: 7px; color: var(--text); text-decoration: none; font-size: 13px; }
a span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.no { margin: 0 0 4px 30px; font-size: 12px; }
</style>

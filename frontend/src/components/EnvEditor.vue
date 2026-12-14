<script setup lang="ts">
import { ref } from 'vue'
import FolderPicker from './FolderPicker.vue'
import LhButton from './LhButton.vue'
import LhModal from './LhModal.vue'
import { api, ApiError, viewUrl } from '@/api/client'
import type { DeploySpec, Job } from '@/api/types'

// An app's settings: passwords and the like. Their values only come here when asked for.
const props = defineProps<{ job: Job<DeploySpec> }>()
const emit = defineEmits<{ close: []; saved: [] }>()

const text = ref('')
const shown = ref(!props.job.env_names.length)
const busy = ref(false)
const error = ref('')
const msg = (e: unknown, other: string) => e instanceof Error ? e.message : other
async function show() {
  busy.value = true
  try { text.value = (await api.jobEnv(props.job.id)).env; shown.value = true } catch (e) { error.value = msg(e, 'Could not load them') } finally { busy.value = false }
}
async function save() {
  busy.value = true
  error.value = ''
  try { await api.setJobEnv(props.job.id, text.value); emit('saved') } catch (e) { error.value = msg(e, 'Could not save them') } finally { busy.value = false }
}

// ---- taking over a .env file ----

const from = props.job.spec.source === 'folder' ? props.job.spec.from_server : props.job.servers[0]!
const picking = ref(false)
const folder = ref(props.job.spec.folder)
const names = ref<string[]>([])
async function take(name: string) {
  busy.value = true
  error.value = ''
  try {
    const res = await fetch(viewUrl(from, `${folder.value}/${name}`), { credentials: 'same-origin' })
    if (!res.ok) throw new ApiError(res.status, (await res.json().catch(() => null) as { error?: string } | null)?.error ?? 'Could not read it')
    const t = await res.text()
    if (t.length > 65536) throw new Error('That file is too long')
    text.value = t
    picking.value = false
  } catch (e) { error.value = msg(e, 'Could not read it'); picking.value = false } finally { busy.value = false }
}
</script>

<template>
  <LhModal :title="`Settings of ${job.name}`" wide :busy="busy" @close="emit('close')">
    <template v-if="picking">
      <FolderPicker :server="from" :start="folder" @change="folder = $event?.path ?? ''; names = ($event?.entries ?? []).filter((e) => e.type === 'file' && /^\.?env|\.env/.test(e.name)).map((e) => e.name)" />
      <p v-if="!names.length" class="muted" style="margin: 0">No .env files in this folder.</p>
      <div class="btns" style="justify-content: flex-start"><LhButton v-for="n in names" :key="n" size="sm" @click="take(n)">{{ n }}</LhButton></div>
      <div class="btns"><LhButton @click="picking = false">Back</LhButton></div>
    </template>
    <template v-else>
      <p class="muted" style="margin: 0; font-size: 13px">Passwords, keys and addresses the app needs, one per line. They are kept encrypted here, saved as the app's <span class="mono">.env</span> when it is deployed, and hidden in what it prints.</p>
      <template v-if="!shown">
        <ul class="names mono"><li v-for="n in job.env_names" :key="n">{{ n }}=<span class="muted">••••••</span></li></ul>
        <div class="btns"><LhButton @click="emit('close')">Close</LhButton><LhButton variant="primary" :disabled="busy" @click="show">Show and change</LhButton></div>
      </template>
      <template v-else>
        <textarea v-model="text" class="field mono" rows="11" aria-label="Settings" placeholder="APP_ENV=production&#10;DB_PASSWORD=…" spellcheck="false" autocomplete="off" />
        <p class="muted" style="margin: 0; font-size: 13px">Changes take effect the next time you deploy.</p>
        <div class="btns"><LhButton icon="file" @click="picking = true">Take from a .env file</LhButton><span style="flex: 1" /><LhButton @click="emit('close')">Cancel</LhButton><LhButton variant="primary" :disabled="busy" @click="save">Save</LhButton></div>
      </template>
    </template>
    <p v-if="error" class="err" role="alert" style="margin: 0">{{ error }}</p>
  </LhModal>
</template>

<style scoped>
textarea.field { width: 100%; padding: 10px 12px; resize: vertical; background: #000; color: #D4D4D8; font-size: 13px; line-height: 1.5; white-space: pre; }
.names { margin: 0; padding: 12px; max-height: 40vh; overflow: auto; list-style: none; background: #000; color: #D4D4D8; border-radius: 6px; font-size: 13px; }
.btns { display: flex; flex-wrap: wrap; justify-content: flex-end; gap: 8px; }
</style>

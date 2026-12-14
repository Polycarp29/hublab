<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import LhButton from './LhButton.vue'
import LhModal from './LhModal.vue'
import LhStatus from './LhStatus.vue'
import { api } from '@/api/client'
import { fmtAgo, fmtTook, runChip } from '@/api/format'
import type { Run } from '@/api/types'

// What a run prints, as it happens.
const props = defineProps<{ id: number; title: string }>()
const emit = defineEmits<{ close: [] }>()
const run = ref<Run | null>(null)
const error = ref('')
const pre = ref<HTMLElement | null>(null)
let timer: ReturnType<typeof setTimeout> | null = null
let alive = true

async function load() {
  const id = props.id
  try {
    const r = await api.run(id)
    if (!alive || id !== props.id) return
    const el = pre.value
    const atEnd = !el || el.scrollHeight - el.scrollTop - el.clientHeight < 40
    run.value = r
    error.value = ''
    await nextTick()
    if (atEnd) pre.value?.scrollTo(0, pre.value.scrollHeight)
  } catch (e) {
    error.value = e instanceof Error ? e.message : 'Could not load it'
  }
  if (alive && (!run.value || run.value.status === 'running')) timer = setTimeout(load, 1200)
}
watch(() => props.id, () => { run.value = null; if (timer) clearTimeout(timer); void load() }, { immediate: true })
onBeforeUnmount(() => { alive = false; if (timer) clearTimeout(timer) })

const stopping = ref(false)
async function stop() {
  stopping.value = true
  try { await api.stopRun(props.id) } catch { /* it has just ended */ }
}
const went = computed(() => run.value?.finished_at ? fmtTook(run.value.started_at, run.value.finished_at) : '')
</script>

<template>
  <LhModal :title="title" wide @close="emit('close')">
    <div v-if="run" class="row"><LhStatus v-bind="runChip(run.status)" /><span>{{ run.status === 'running' ? '' : run.summary }}</span><span class="muted">{{ run.server }} · {{ run.by ? `by ${run.by}` : 'by itself' }} · {{ fmtAgo(run.started_at) }}{{ went && ` · took ${went}` }}</span></div>
    <p v-if="error" class="err" role="alert" style="margin: 0">{{ error }}</p>
    <pre ref="pre" class="mono" tabindex="0" aria-label="Output">{{ run ? run.output || (run.status === 'running' ? 'Starting…' : 'It printed nothing.') : 'Loading…' }}</pre>
    <div class="btns">
      <LhButton v-if="run?.status === 'running'" variant="danger" :disabled="stopping" @click="stop">{{ stopping ? 'Stopping…' : 'Stop it' }}</LhButton>
      <LhButton variant="primary" @click="emit('close')">Close</LhButton>
    </div>
  </LhModal>
</template>

<style scoped>
.row { display: flex; flex-wrap: wrap; align-items: center; gap: 6px 12px; font-size: 13px; }
pre { margin: 0; height: 50vh; overflow: auto; padding: 12px; border-radius: 6px; background: #000; color: #D4D4D8; font-size: 12px; line-height: 1.5; white-space: pre-wrap; overflow-wrap: anywhere; }
.btns { display: flex; justify-content: flex-end; gap: 8px; }
</style>

<script setup lang="ts">
import { computed } from 'vue'

// "" | every:MINUTES | daily:HH:MM | weekly:DAY:HH:MM
const model = defineModel<string>({ required: true })
const days = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday']
const often = [[5, 'Every 5 minutes'], [15, 'Every 15 minutes'], [60, 'Every hour'], [360, 'Every 6 hours']] as const

const parts = computed(() => model.value.split(':'))
const kind = computed({
  get: () => parts.value[0] === 'every' ? model.value : parts.value[0] ?? '',
  set: (k: string) => { model.value = k === 'daily' ? 'daily:02:00' : k === 'weekly' ? 'weekly:0:02:00' : k },
})
const at = computed({
  get: () => parts.value.slice(-2).join(':'),
  set: (t: string) => { if (t) model.value = parts.value[0] === 'weekly' ? `weekly:${parts.value[1]}:${t}` : `daily:${t}` },
})
const day = computed({
  get: () => parts.value[1] ?? '0',
  set: (d: string) => { model.value = `weekly:${d}:${at.value}` },
})
</script>

<template>
  <div class="s">
    <select v-model="kind" class="field" aria-label="When">
      <option value="">Only when I press Run</option>
      <option v-for="[n, label] in often" :key="n" :value="`every:${n}`">{{ label }}</option>
      <option v-if="kind.startsWith('every:') && !often.some(([n]) => `every:${n}` === kind)" :value="kind">Every {{ kind.slice(6) }} minutes</option>
      <option value="daily">Every day</option>
      <option value="weekly">Every week</option>
    </select>
    <select v-if="kind === 'weekly'" v-model="day" class="field" aria-label="Day"><option v-for="(d, i) in days" :key="d" :value="String(i)">{{ d }}</option></select>
    <input v-if="kind === 'daily' || kind === 'weekly'" v-model="at" type="time" class="field" aria-label="Time" required>
  </div>
</template>

<style scoped>
.s { display: flex; flex-wrap: wrap; gap: 8px; }
</style>

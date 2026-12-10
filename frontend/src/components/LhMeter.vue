<script setup lang="ts">
import { computed } from 'vue'

const props = withDefaults(defineProps<{ value: number | null; warnAt?: number; label?: string }>(), { warnAt: 85 })
const pct = computed(() => props.value == null ? 0 : Math.max(0, Math.min(100, Math.round(props.value))))
</script>

<template>
  <span v-if="value == null" class="muted">—</span>
  <div v-else class="meter" role="meter" :aria-valuenow="pct" aria-valuemin="0" aria-valuemax="100" :aria-label="label">
    <div class="track"><div class="fill" :style="{ width: pct + '%', background: pct >= warnAt ? 'var(--warn)' : 'var(--s1)' }" /></div>
    <span class="num">{{ pct }}%</span>
  </div>
</template>

<style scoped>
.meter { display: flex; align-items: center; gap: 10px; }
.track { flex: 1; max-width: 90px; height: 6px; background: var(--line); }
.fill { height: 100%; }
.num { font: 400 13px 'JetBrains Mono', monospace; min-width: 36px; text-align: right; font-variant-numeric: tabular-nums; }
</style>

<script setup lang="ts">
import LhSparkline from './LhSparkline.vue'

defineProps<{ label: string; value: string; suffix?: string; sub?: string; series?: number[]; tone?: 'warn' }>()
</script>

<template>
  <div class="card">
  <div class="bar-title">{{ label }}</div>
  <div class="tile">
    <div>
      <div class="disp value" :style="tone === 'warn' ? 'color: var(--warn)' : ''">
        {{ value }}<span v-if="suffix" class="suffix">{{ suffix }}</span>
      </div>
      <div v-if="sub" class="muted" style="font-size: 12px; margin-top: 4px">{{ sub }}</div>
    </div>
    <LhSparkline v-if="series && series.length > 1" :values="series" />
  </div>
  </div>
</template>

<style scoped>
.tile { padding: 14px 16px; display: flex; justify-content: space-between; align-items: flex-end; gap: 12px; flex-wrap: wrap; overflow-wrap: anywhere; }
.value { font-size: clamp(20px, 2.2vw, 28px); }
.suffix { font-size: 18px; color: var(--muted); font-weight: 500; }
</style>

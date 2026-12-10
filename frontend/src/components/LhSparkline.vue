<script setup lang="ts">
import { computed } from 'vue'

const props = withDefaults(defineProps<{ values: number[]; width?: number; height?: number; color?: string }>(), {
  width: 120, height: 36, color: 'var(--s1)',
})

const points = computed(() => {
  const v = props.values
  if (v.length < 2) return ''
  const lo = Math.min(...v), hi = Math.max(...v), rng = hi - lo || 1
  return v.map((x, i) => `${(i * props.width / (v.length - 1)).toFixed(1)},${(props.height - 3 - (x - lo) / rng * (props.height - 6)).toFixed(1)}`).join(' ')
})
</script>

<template>
  <svg :width="width" :height="height" :viewBox="`0 0 ${width} ${height}`" aria-hidden="true">
    <polyline :points="points" fill="none" :style="{ stroke: color }" stroke-width="2" stroke-linejoin="round" stroke-linecap="round" />
  </svg>
</template>

<script setup lang="ts">
import LhIcon from '@/components/LhIcon.vue'
import { winApps } from './windows'

const props = defineProps<{ app: string; size: number }>()
const app = () => winApps.find((a) => a.key === props.app)
</script>

<template>
  <span v-if="app()?.tile" class="tile" aria-hidden="true" :style="{ width: size + 'px', height: size + 'px', background: app()!.tile![1], borderRadius: size * .22 + 'px' }"><LhIcon :name="app()!.tile![0]" :size="Math.round(size * .62)" /></span>
  <img v-else src="/icons/win/folder.svg" :width="size" :height="size" alt="" draggable="false" style="flex: none">
</template>

<style scoped>
.tile { flex: none; display: inline-flex; align-items: center; justify-content: center; color: #fff; }
</style>

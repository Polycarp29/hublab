<script setup lang="ts">
import { computed } from 'vue'
import LhIcon from './LhIcon.vue'
import type { IconName } from './icons'

export type StatusState = 'online' | 'warn' | 'offline' | 'syncing'
const props = defineProps<{ state: StatusState; label?: string }>()

const map: Record<StatusState, { icon: IconName; text: string; style: string }> = {
  online: { icon: 'check', text: 'Online', style: 'color: var(--ok); background: var(--ok-soft); border-color: transparent' },
  warn: { icon: 'alert', text: 'Warning', style: 'color: var(--warn); background: var(--warn-soft); border-color: transparent' },
  offline: { icon: 'x', text: 'Offline', style: '' },
  syncing: { icon: 'sync', text: 'Syncing', style: 'color: var(--info); background: var(--accent-soft); border-color: transparent' },
}
const s = computed(() => map[props.state])
</script>

<template>
  <span class="chip" :style="s.style"><LhIcon :name="s.icon" :size="13" />{{ label ?? s.text }}</span>
</template>

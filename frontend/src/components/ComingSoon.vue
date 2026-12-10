<script setup lang="ts">
import LhIcon from './LhIcon.vue'
import LhPrompt from './LhPrompt.vue'
import LhButton from './LhButton.vue'
import type { IconName } from './icons'

defineProps<{ title: string; phase: number; icon: IconName; text: string }>()
</script>

<template>
  <LhPrompt path="~/users">{{ title }}</LhPrompt>
  <div class="card box">
    <span class="ic"><LhIcon :name="icon" :size="22" /></span>
    <div>
      <h2 style="font-size: 18px">Coming in phase {{ phase }}</h2>
      <p class="muted" style="margin: 6px 0 0; max-width: 560px; line-height: 1.5">{{ text }}</p>
    </div>
    <LhButton to="/">Back to overview</LhButton>
  </div>
</template>

<style scoped>
.box { padding: 32px; display: flex; flex-direction: column; align-items: flex-start; gap: 16px; }
.ic { width: 48px; height: 48px; border-radius: 8px; border: 1px solid var(--line2); display: inline-flex; align-items: center; justify-content: center; }
</style>

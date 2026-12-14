<script setup lang="ts">
import { ref } from 'vue'
import type { Control } from '@/api/types'

// Why some buttons are missing, and what to do about it.
const props = defineProps<{ control: Control; server: string; windows?: boolean }>()
const open = ref(false)
const command = () => `sudo ${props.control.agent} allow-control -user ${props.control.user}`
</script>

<template>
  <div v-if="!control.all" class="card note">
    <p>On {{ server }}, labhub can only control what <b>{{ control.user }}</b> runs. <template v-if="windows">To change that, remove it from labhub and add it again with full admin.</template><button v-else type="button" class="link" :aria-expanded="open" @click="open = !open">Let it control everything</button></p>
    <template v-if="open">
      <p class="muted">Run this once on {{ server }}, with an account that can use <span class="mono">sudo</span>. Every labhub operator allowed on its terminal could then end any program there and stop or restart its services.</p>
      <pre class="mono">{{ command() }}</pre>
    </template>
  </div>
</template>

<style scoped>
.note { padding: 10px 16px; display: flex; flex-direction: column; gap: 8px; font-size: 13px; }
p { margin: 0; }
pre { margin: 0; padding: 10px 12px; border-radius: 6px; background: #000; color: #18F018; white-space: pre-wrap; overflow-wrap: anywhere; user-select: all; }
.link { padding: 0; border: 0; background: none; color: var(--accent); text-decoration: underline; cursor: pointer; }
</style>

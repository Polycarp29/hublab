<script setup lang="ts">
import { embedded } from '@/desk/embed'
import { useAuthStore } from '@/stores/auth'

// A page heading written like Parrot OS's terminal prompt.
defineProps<{ path: string }>()
const auth = useAuthStore()
</script>

<template>
  <!-- In a window, the title bar says it -->
  <h1 v-if="embedded" class="sr-only"><slot /></h1>
  <div v-else class="prompt mono">
    <div class="line" aria-hidden="true">┌──[<span class="txt">{{ auth.user?.username }}</span><b class="at">@</b><b class="host">labhub</b>]─[<span class="path">{{ path }}</span>]</div>
    <div class="cmd"><span class="line" aria-hidden="true">└──╼ <b class="at">$</b></span><h1><slot /></h1></div>
  </div>
</template>

<style scoped>
.prompt { min-width: 0; line-height: 1.5; overflow-wrap: anywhere; }
.line { font-size: 14px; color: var(--p-line); }
.cmd { display: flex; align-items: baseline; gap: 10px; }
.cmd .line { flex: none; }
.txt { color: var(--text); }
.at { color: var(--p-at); }
.host { color: var(--p-host); }
.path { color: var(--accent); }
h1 { font-size: 22px; }
</style>

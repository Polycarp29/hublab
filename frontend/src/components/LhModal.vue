<script setup lang="ts">
import { onMounted, ref } from 'vue'

// Mount with v-if to open. Uses the browser's own <dialog>, which keeps focus
// inside, blocks the page behind it and closes on Escape.
const props = defineProps<{ title: string; busy?: boolean; wide?: boolean }>()
const emit = defineEmits<{ close: [] }>()
const el = ref<HTMLDialogElement | null>(null)
onMounted(() => el.value?.showModal())

function close() {
  if (!props.busy) emit('close')
}
</script>

<template>
  <dialog ref="el" class="modal" :class="{ wide }" aria-labelledby="modal-title" @cancel.prevent="close" @mousedown.self="close">
    <div class="body">
      <h2 id="modal-title">{{ title }}</h2>
      <slot />
    </div>
  </dialog>
</template>

<style scoped>
.modal { width: min(440px, calc(100vw - 32px)); padding: 0; border: 1px solid var(--line); border-radius: 8px; background: var(--surface); color: var(--text); }
.modal.wide { width: min(560px, calc(100vw - 32px)); }
.modal::backdrop { background: rgb(0 0 0 / .5); }
.body { padding: 24px; display: flex; flex-direction: column; gap: 12px; overflow-wrap: anywhere; }
h2 { font-size: 18px; }
</style>

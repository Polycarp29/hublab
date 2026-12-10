<script setup lang="ts">
import { computed } from 'vue'
import { icons, type IconName } from './icons'

const props = withDefaults(defineProps<{ name: IconName; size?: number }>(), { size: 18 })
const body = computed(() => icons[props.name])
</script>

<template>
  <!-- eslint-disable-next-line vue/no-v-html -- constant, trusted icon markup -->
  <svg
    :width="size" :height="size" viewBox="0 0 24 24" fill="none" stroke="currentColor"
    stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"
    style="flex: none" v-html="body"
  />
</template>

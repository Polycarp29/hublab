<script setup lang="ts">
import { computed } from 'vue'
import { RouterLink } from 'vue-router'
import LhIcon from './LhIcon.vue'
import type { IconName } from './icons'

const props = withDefaults(defineProps<{
  variant?: 'primary' | 'secondary' | 'danger'
  size?: 'md' | 'sm'
  to?: string
  icon?: IconName
  type?: 'button' | 'submit'
  disabled?: boolean
}>(), { variant: 'secondary', size: 'md', type: 'button' })

const cls = computed(() => [
  'btn',
  props.variant === 'primary' && 'btn-p',
  props.variant === 'danger' && 'btn-d',
  props.size === 'sm' && 'btn-sm',
])
</script>

<template>
  <RouterLink v-if="to" :to="to" :class="cls">
    <LhIcon v-if="icon" :name="icon" :size="size === 'sm' ? 15 : 16" /><slot />
  </RouterLink>
  <button v-else :type="type" :class="cls" :disabled="disabled">
    <LhIcon v-if="icon" :name="icon" :size="size === 'sm' ? 15 : 16" /><slot />
  </button>
</template>

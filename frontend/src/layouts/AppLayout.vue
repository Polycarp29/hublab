<script setup lang="ts">
import { RouterView, useRoute } from 'vue-router'
import { embedded } from '@/desk/embed'
import AppPanel from '@/components/AppPanel.vue'
import LhWallpaper from '@/components/LhWallpaper.vue'

const route = useRoute()
</script>

<template>
  <div class="app" :class="{ fit: route.meta.fitScreen, embedded }">
    <template v-if="!embedded">
      <LhWallpaper />
      <AppPanel />
    </template>
    <main class="content">
      <RouterView />
    </main>
  </div>
</template>

<style scoped>
.app { position: relative; z-index: 0; min-height: 100vh; display: flex; flex-direction: column; }
.content { flex: 1; min-width: 0; width: 100%; max-width: 1400px; margin: 0 auto; padding: 28px 32px 48px; display: flex; flex-direction: column; gap: 20px; }
@media (max-width: 700px) { .content { padding: 20px 16px 32px; } }
/* In a window on the desktop */
.app.embedded .content { padding: 16px 18px 24px; }
.app.embedded :deep(.head p.muted) { display: none; }
/* Screens like the terminal fit the window exactly: no page scroll, children scroll inside. */
@media (min-width: 701px) {
  .app.fit { height: 100vh; }
  .app.fit .content, .app.embedded.fit .content { min-height: 0; overflow: auto; max-width: none; padding: 20px 12px 12px; }
}
</style>

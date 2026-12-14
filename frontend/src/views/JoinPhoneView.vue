<script setup lang="ts">
import { computed } from 'vue'

// Opened on an Android phone, by scanning the code on the Phones page.
const given = new URLSearchParams(location.hash.slice(1))
const link = computed(() => {
  const h = given.get('h') ?? '', c = given.get('c') ?? '', t = given.get('t') ?? ''
  if (!/^https:\/\/[\w.:[\],/-]+$/.test(h) || !/^[0-9a-f]{64}$/.test(c) || !/^pt_[0-9a-f]+$/.test(t)) return ''
  return `labhub://join?${new URLSearchParams({ h, c, t })}`
})
const android = /Android/i.test(navigator.userAgent)
</script>

<template>
  <main class="join">
    <h1>Add this phone to labhub</h1>
    <p v-if="!link" class="err">This link isn't complete. In labhub, open Phones and choose Add a phone.</p>
    <template v-else>
      <p v-if="!android" class="warn">This page is for Android phones. Scan the code with the phone instead.</p>
      <ol>
        <li><b>Install the app.</b><p class="muted">Your phone may ask whether to allow apps from this browser. Allow it, and turn it off again afterwards.</p><a class="btn" href="/api/v1/phone/labhub.apk">Download the app</a></li>
        <li><b>Come back here and connect.</b><p class="muted">The app says what it will share, and asks before it does.</p><a class="btn btn-p" :href="link">Connect this phone</a></li>
      </ol>
      <p class="muted">The connection works once, for 15 minutes.</p>
    </template>
  </main>
</template>

<style scoped>
.join { max-width: 460px; margin: 0 auto; padding: 32px 20px; font-size: 16px; }
h1 { font-size: 22px; }
ol { padding-left: 22px; display: grid; gap: 28px; }
.btn { width: 100%; min-height: 52px; font-size: 16px; }
p { margin: 8px 0 14px; }
.warn { color: var(--warn); }
</style>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import LhIcon from './LhIcon.vue'

// On an unencrypted page: the way to the encrypted one.
const url = ref('')
const how = ref(false)
onMounted(async () => {
  if (location.protocol !== 'http:' || ['localhost', '127.0.0.1'].includes(location.hostname)) return
  try {
    const h = await (await fetch('/api/v1/health')).json() as { https_port?: string }
    if (h.https_port) url.value = `https://${location.hostname}:${h.https_port}${location.pathname}`
  } catch { /* the page will complain soon enough */ }
})
</script>

<template>
  <section v-if="url" class="secure" aria-label="Encryption">
    <p><LhIcon name="alert" :size="15" /> This page isn't encrypted. <a :href="url">Use the encrypted one</a> · <button type="button" class="link" :aria-expanded="how" @click="how = !how">Why does it warn me?</button></p>
    <div v-if="how" class="how">
      <p>Labhub made its certificate itself, so your browser doesn't know it yet. To stop the warning on this device, <a href="/labhub-ca.crt" download>download labhub's certificate</a> and add it as a trusted one:</p>
      <ul>
        <li><b>Android:</b> Settings → search for “CA certificate” → install the file.</li>
        <li><b>iPhone:</b> open the file, install it in Settings → Profile Downloaded, then turn it on in Settings → General → About → Certificate Trust Settings.</li>
        <li><b>Windows:</b> open the file → Install Certificate → Trusted Root Certification Authorities.</li>
        <li><b>Chrome on Linux:</b> settings → search for “certificates” → import it as an authority.</li>
      </ul>
      <p>It can only vouch for addresses on home networks, never for other websites.</p>
    </div>
  </section>
</template>

<style scoped>
.secure { max-width: 440px; font-size: 13px; color: var(--muted); }
p { margin: 0; }
.secure > p :deep(svg) { vertical-align: -2px; color: var(--warn); }
.how { margin-top: 10px; padding: 14px 16px; border: 1px solid var(--line); border-radius: 8px; background: var(--surface); color: var(--text); display: flex; flex-direction: column; gap: 8px; }
ul { margin: 0; padding-left: 18px; display: flex; flex-direction: column; gap: 6px; }
.link { padding: 0; border: 0; background: none; color: var(--accent); font: inherit; text-decoration: underline; cursor: pointer; }
</style>

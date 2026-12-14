<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref } from 'vue'
import AlertBell from '@/components/AlertBell.vue'
import LhIcon from '@/components/LhIcon.vue'
import WinIcon from './WinIcon.vue'
import type { App } from './windows'
import { fmtUptime, problems } from '@/api/format'
import type { Server } from '@/api/types'

// The bottom of a Windows computer's screen, with its Start menu.
const props = defineProps<{ server: Server; servers: Server[]; apps: App[]; count: (a: App) => number; active: string; usable: (a: App) => boolean; now: Date; user: string; dark: boolean }>()
const emit = defineEmits<{ app: [a: App]; menu: [ev: MouseEvent, a: App]; another: [a: App]; screen: [name: string]; open: [path: string]; theme: []; pages: []; signout: [] }>()

const shown = ref<'' | 'start' | 'servers'>('')
const root = ref<HTMLElement | null>(null)
const query = ref('')
const found = computed(() => {
  const q = query.value.trim().toLowerCase()
  return props.apps.filter((a) => !q || a.label.toLowerCase().includes(q))
})
async function show(what: 'start' | 'servers') {
  shown.value = shown.value === what ? '' : what
  query.value = ''
  if (!shown.value) return
  await nextTick()
  root.value?.querySelector<HTMLElement>(what === 'start' ? '.start input' : '.pop button')?.focus()
}
function go(a: App | undefined) {
  if (!a || !props.usable(a)) return
  shown.value = ''
  emit('app', a)
}
function screen(name: string) {
  shown.value = ''
  emit('screen', name)
}
const outside = (ev: PointerEvent) => { if (shown.value && !root.value?.contains(ev.target as Node)) shown.value = '' }
const key = (ev: KeyboardEvent) => { if (ev.key === 'Escape' && shown.value) shown.value = '' }
onMounted(() => document.addEventListener('pointerdown', outside))
onBeforeUnmount(() => document.removeEventListener('pointerdown', outside))
defineExpose({ hide: () => { shown.value = '' } })
</script>

<template>
  <div ref="root" class="root" @keydown="key">
    <section v-if="shown === 'start'" class="flyout start" aria-label="Start menu">
      <label class="find"><LhIcon name="search" :size="16" /><input v-model="query" aria-label="Search apps" placeholder="Search apps" autocomplete="off" @keydown.enter="go(found.find(usable))"></label>
      <h2>Pinned</h2>
      <div class="pins">
        <button v-for="a in found" :key="a.key" type="button" :disabled="!usable(a)" @click="go(a)"><WinIcon :app="a.key" :size="34" />{{ a.label }}</button>
        <button v-if="!query" type="button" @click="screen('')"><img src="/icons/win/home.svg" width="34" height="34" alt="">Home</button>
      </div>
      <p v-if="!found.length" class="muted">No app has that name.</p>
      <h2>{{ server.name }}</h2>
      <p class="muted">{{ server.info.os }}<template v-if="server.online"> · on for {{ fmtUptime(server.info.uptime) }}</template></p>
      <p v-if="server.online" :style="{ color: problems(server).length ? 'var(--warn)' : 'var(--ok)' }">{{ problems(server).join(' · ') || 'Everything looks fine' }}</p>
      <footer>
        <span class="who"><LhIcon name="users" :size="17" />{{ user }}</span>
        <button type="button" @click="emit('theme')"><LhIcon name="sun" :size="17" />{{ dark ? 'Light' : 'Dark' }}</button>
        <button type="button" @click="emit('pages')"><LhIcon name="list" :size="17" />Plain pages</button>
        <button type="button" @click="emit('signout')"><LhIcon name="logout" :size="17" />Sign out</button>
      </footer>
    </section>
    <section v-else-if="shown === 'servers'" class="flyout pop" aria-label="Your servers">
      <button type="button" @click="screen('')"><LhIcon name="home" :size="16" />Home</button>
      <button v-for="s in servers" :key="s.name" type="button" :class="{ on: s.name === server.name }" :aria-current="s.name === server.name ? 'true' : undefined" @click="screen(s.name)"><LhIcon name="server" :size="16" /><span>{{ s.name }}</span><small class="muted">{{ s.online ? 'online' : 'offline' }}</small></button>
    </section>

    <nav class="bar" aria-label="Taskbar">
      <div class="left">
      <button type="button" class="home" title="Back to all your servers" @click="screen('')"><LhIcon name="home" :size="20" />Home</button>
      <button type="button" class="where" :aria-expanded="shown === 'servers'" title="Go to another server" @click="show('servers')"><LhIcon name="server" :size="20" /><span><b>{{ server.name }}</b><small class="muted">{{ server.online ? 'Switch server' : 'Offline' }}</small></span></button>
      </div>
      <div class="apps">
        <button type="button" class="app go" :class="{ on: shown === 'start' }" aria-label="Start" title="Start" :aria-expanded="shown === 'start'" @click="show('start')"><svg viewBox="0 0 24 24" width="24" height="24" fill="currentColor" aria-hidden="true"><rect x="3" y="3" width="8" height="8" rx="2" /><rect x="13" y="3" width="8" height="8" rx="2" /><rect x="3" y="13" width="8" height="8" rx="2" /><rect x="13" y="13" width="8" height="8" rx="2" /></svg></button>
        <button v-for="a in apps" :key="a.key" type="button" class="app" :class="{ on: active === a.key && !shown }" :disabled="!usable(a)" :aria-label="count(a) ? `${a.label}, ${count(a)} open` : a.label" :title="usable(a) ? a.label : `${server.name} is offline`"
          @click="go(a)" @auxclick.middle.prevent="a.many && usable(a) && emit('another', a)" @contextmenu.prevent="usable(a) && emit('menu', $event, a)"><WinIcon :app="a.key" :size="27" /><i v-if="count(a) && active !== a.key" /></button>
      </div>
      <div class="tray">
        <AlertBell up @open="emit('open', $event)" />
        <time :datetime="now.toISOString()">{{ now.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' }) }}<span>{{ now.toLocaleDateString() }}</span></time>
      </div>
    </nav>
  </div>
</template>

<style scoped>
.root { flex: none; position: relative; z-index: 4; color: var(--text); }
.bar { height: 50px; padding: 0 10px; display: grid; grid-template-columns: 1fr auto 1fr; align-items: center; background: var(--panel); border-top: 1px solid var(--line); }
button { border: 0; background: transparent; cursor: pointer; border-radius: 5px; font-family: inherit; }
button:hover:not(:disabled) { background: var(--hover); }
button:disabled { cursor: default; opacity: .4; }
.left { min-width: 0; display: flex; align-items: center; gap: 4px; }
.home { flex: none; height: 42px; padding: 0 12px; display: flex; align-items: center; gap: 9px; font-size: 13px; }
.where { min-width: 0; height: 42px; padding: 0 12px; display: flex; align-items: center; gap: 10px; text-align: left; color: var(--muted); }
.where span { min-width: 0; display: flex; flex-direction: column; line-height: 1.25; color: var(--text); font-size: 12px; }
.where b { font-weight: 600; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.where small { font-size: 11px; }
.apps { display: flex; gap: 4px; }
.app { position: relative; width: 44px; height: 44px; display: flex; align-items: center; justify-content: center; }
.go { color: var(--accent); }
.app.on { background: var(--accent-soft); }
.app i { position: absolute; bottom: 2px; width: 6px; height: 3px; border-radius: 2px; background: var(--muted); }
.tray { justify-self: end; display: flex; align-items: center; gap: 10px; }
time { display: flex; flex-direction: column; text-align: right; font-size: 12px; line-height: 1.3; white-space: nowrap; }
.flyout { position: absolute; bottom: 60px; background: var(--raised); border: 1px solid var(--line); border-radius: 8px; box-shadow: 0 16px 40px rgb(0 0 0 / .4); }
.start { left: 50%; width: min(620px, calc(100vw - 24px)); max-height: calc(100vh - 90px); overflow: auto; transform: translateX(-50%); padding: 26px 34px 0; }
.start h2 { margin: 20px 0 8px; font-size: 14px; }
.start p { margin: 2px 0; font-size: 13px; }
.find { height: 40px; padding: 0 14px; display: flex; align-items: center; gap: 10px; border: 1px solid var(--line2); border-radius: 20px; background: var(--surface); color: var(--muted); }
.find:focus-within { border-color: var(--accent); }
.find input { flex: 1; min-width: 0; border: 0; background: transparent; color: var(--text); outline: none; font-family: inherit; }
.pins { display: grid; grid-template-columns: repeat(auto-fill, minmax(84px, 1fr)); gap: 4px; }
.pins button { min-height: 84px; padding: 10px 2px; display: flex; flex-direction: column; align-items: center; gap: 8px; font-size: 12px; }
footer { display: flex; flex-wrap: wrap; align-items: center; gap: 4px; margin: 22px -34px 0; padding: 8px 26px; background: var(--bg); border-top: 1px solid var(--line); }
footer button, .who { min-height: 44px; padding: 0 10px; display: inline-flex; align-items: center; gap: 8px; font-size: 13px; }
.who { flex: 1; }
.pop { left: 10px; min-width: 220px; max-height: calc(100vh - 90px); overflow: auto; padding: 4px; }
.pop button { width: 100%; min-height: 40px; padding: 0 12px; display: flex; align-items: center; gap: 10px; text-align: left; font-size: 13px; }
.pop button span { flex: 1; }
.pop button.on { background: var(--accent-soft); }
</style>

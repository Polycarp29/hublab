<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import AlertBell from '@/components/AlertBell.vue'
import LhButton from '@/components/LhButton.vue'
import LhIcon from '@/components/LhIcon.vue'
import LhMeter from '@/components/LhMeter.vue'
import LhModal from '@/components/LhModal.vue'
import LhWallpaper from '@/components/LhWallpaper.vue'
import DeskWindow from '@/desk/DeskWindow.vue'
import WinIcon from '@/desk/WinIcon.vue'
import WinTaskbar from '@/desk/WinTaskbar.vue'
import WinWallpaper from '@/desk/WinWallpaper.vue'
import { isWindows, isWindowsName } from '@/desk/skin'
import { roomy, setHome, type FrameMessage } from '@/desk/embed'
import { homeApps, place, serverApps, useWindows, winApps, type App, type Snap, type Win } from '@/desk/windows'
import { fmtAgo, fmtUptime, memPct, problems } from '@/api/format'
import { useAuthStore } from '@/stores/auth'
import { useServersStore } from '@/stores/servers'
import { useThemeStore } from '@/stores/theme'
import type { Server } from '@/api/types'

const router = useRouter()
const auth = useAuthStore()
const isOwner = auth.can('owner')
const operator = auth.can('operator')
const theme = useThemeStore()
const store = useServersStore()
const desk = useWindows()
onBeforeUnmount(store.startPolling())

// ---- screens: home, and one for each server ----

const server = computed(() => store.list.find((s) => s.name === desk.space) ?? null)
watch(() => store.updatedAt, (t) => { if (t) desk.prune(store.list.map((s) => s.name)) })
// A Windows computer's screen looks like Windows.
const win = computed(() => !!server.value && isWindows(server.value))
const taskbar = ref<InstanceType<typeof WinTaskbar> | null>(null)
const dock = computed(() => desk.space
  ? (win.value ? winApps : serverApps).filter((a) => !a.cap || (operator.value && server.value?.caps.includes(a.cap)))
  : homeApps.filter((a) => (!a.owner || isOwner.value) && (!a.cap || operator.value)))
const pathOf = (a: App) => a.path.replace('{name}', encodeURIComponent(desk.space))
const usable = (a: App) => !a.path.includes('{name}') || a.key === 'server' || !!server.value?.online
const dotColor = (s: Server) => !s.online ? 'var(--muted)' : problems(s).length ? 'var(--warn)' : 'var(--ok)'
const opened = (name: string) => desk.list.filter((w) => w.space === name).length
const worstDisk = (s: Server) => s.info.detail?.disks.length ? Math.max(...s.info.detail.disks.map((k) => memPct(k.used, k.total) ?? 0)) : null

// ---- the space windows live in ----

const areaEl = ref<HTMLElement | null>(null)
const area = reactive({ w: window.innerWidth, h: window.innerHeight - 64 })
let ro: ResizeObserver | null = null
onMounted(() => {
  ro = new ResizeObserver(([e]) => { if (e) { area.w = Math.floor(e.contentRect.width); area.h = Math.floor(e.contentRect.height) } })
  ro.observe(areaEl.value!)
})
onBeforeUnmount(() => ro?.disconnect())

const moving = ref(false)
const preview = ref<Snap>('')
const full = ref(false) // too many windows
function open(path: string, another = false) {
  menu.value = null
  if (!desk.open(path, area, another)) full.value = true
}

const windowsOf = (a: App) => desk.here.filter((w) => place(w.path).app.key === a.key)
// Opens the app; if it is open, goes through its windows; if it is in front, puts it away.
function clickDock(a: App) {
  menu.value = null
  const mine = windowsOf(a)
  if (!mine.length) return open(pathOf(a))
  const at = mine.findIndex((w) => w.id === desk.top?.id)
  if (at >= 0 && mine.length === 1) mine[0]!.min = true
  else desk.focus(mine[(at + 1) % mine.length]!.id)
}

// ---- windows ----

const els = new Map<number, InstanceType<typeof DeskWindow>>()
const keep = (id: number) => (c: unknown) => { if (c) els.set(id, c as InstanceType<typeof DeskWindow>); else els.delete(id) }

const closing = ref<Win | null>(null)
function askClose(w: Win) {
  // Pages that would lose something object to being unloaded; ask them the same here.
  const ev = new Event('beforeunload', { cancelable: true })
  els.get(w.id)?.frame?.contentWindow?.dispatchEvent(ev)
  if (ev.defaultPrevented) closing.value = w
  else desk.close(w.id)
}
function reallyClose() {
  if (closing.value) desk.close(closing.value.id)
  closing.value = null
}
function onMessage(ev: MessageEvent) {
  if (ev.origin !== location.origin) return
  const from = [...els].find(([, c]) => c.frame?.contentWindow === ev.source)
  const msg = ev.data as FrameMessage | null
  if (!from || !msg || typeof msg !== 'object') return
  const w = desk.get(from[0])
  if (!w) return
  if (msg.labhub === 'title') { w.title = msg.title; w.path = msg.path }
  else if (msg.labhub === 'open' && msg.path.startsWith('/')) open(msg.path)
  else if (msg.labhub === 'focus') { menu.value = null; taskbar.value?.hide(); if (w.space === desk.space) desk.focus(w.id) }
  else if (msg.labhub === 'signedout') { auth.user = null; void router.push({ name: 'login' }) }
}
onMounted(() => window.addEventListener('message', onMessage))
onBeforeUnmount(() => window.removeEventListener('message', onMessage))

// ---- menus ----

const menu = ref<null | 'apps' | { x: number; y: number; app?: App }>(null)
const menuEl = ref<HTMLElement | null>(null)
async function showMenu(at: 'apps' | { x: number; y: number; app?: App }) {
  if (at === 'apps' && menu.value === 'apps') { menu.value = null; return }
  menu.value = at
  await nextTick()
  const el = menuEl.value
  if (!el) return
  if (at !== 'apps') menu.value = { ...at, x: Math.min(at.x, window.innerWidth - el.offsetWidth - 8), y: Math.min(at.y, window.innerHeight - el.offsetHeight - 8) }
  el.querySelector('button')?.focus()
}
function menuKey(ev: KeyboardEvent) {
  if (ev.key === 'Escape') { menu.value = null; return }
  if (ev.key !== 'ArrowDown' && ev.key !== 'ArrowUp') return
  ev.preventDefault()
  const all = [...(menuEl.value?.querySelectorAll<HTMLElement>('button') ?? [])]
  const i = all.indexOf(document.activeElement as HTMLElement)
  all[(i + (ev.key === 'ArrowDown' ? 1 : -1) + all.length) % all.length]?.focus()
}
const outside = (ev: PointerEvent) => { if (menu.value && !(ev.target as HTMLElement).closest('.menu, .start')) menu.value = null }
onMounted(() => document.addEventListener('pointerdown', outside))
onBeforeUnmount(() => document.removeEventListener('pointerdown', outside))

function minimiseAll() {
  for (const w of desk.here) w.min = true
  menu.value = null
}
function closeAll(a: App) {
  menu.value = null
  for (const w of windowsOf(a)) askClose(w)
}
function leaveDesk() {
  setHome('pages')
  void router.push('/')
}
async function signOut() {
  await auth.logout()
  await router.push({ name: 'login' })
}

// ---- clock and load ----

const now = ref(new Date())
const tick = setInterval(() => (now.value = new Date()), 5000)
onBeforeUnmount(() => clearInterval(tick))
const load = computed(() => {
  const on = store.list.filter((s) => s.online)
  if (!on.length) return null
  const sum = (f: (s: typeof on[number]) => number) => on.reduce((a, s) => a + f(s), 0)
  return { cpu: Math.round(sum((s) => s.info.cpu) / on.length), mem: Math.round(memPct(sum((s) => s.info.mem_used), sum((s) => s.info.mem_total)) ?? 0) }
})

// The browser became too small for windows (say, a tablet turned round).
const small = ref(!roomy())
const onResize = () => { small.value = !roomy() }
onMounted(() => window.addEventListener('resize', onResize))
onBeforeUnmount(() => window.removeEventListener('resize', onResize))
</script>

<template>
  <div class="desk" :class="{ win11: win }">
    <WinWallpaper v-if="win" />
    <LhWallpaper v-else />
    <h1 class="sr-only">Desktop</h1>
    <header v-if="!win" class="panel">
      <button type="button" class="start" :aria-expanded="menu === 'apps'" aria-haspopup="menu" @click="showMenu('apps')"><LhIcon name="server" :size="20" /><span>labhub</span></button>
      <nav class="tabs" aria-label="Screens">
        <button type="button" class="tab" :class="{ on: !desk.space }" :aria-current="!desk.space ? 'true' : undefined" @click="desk.space = ''"><LhIcon name="home" :size="16" />Home</button>
        <button v-for="s in store.list" :key="s.name" type="button" class="tab" :class="{ on: desk.space === s.name }" :aria-current="desk.space === s.name ? 'true' : undefined"
          :title="!s.online ? `${s.name} is offline` : problems(s).join(', ') || `${s.name} is online`" @click="desk.space = s.name">
          <i :style="{ background: dotColor(s) }" /><span>{{ s.name }}</span><small v-if="opened(s.name)" class="muted" :aria-label="`${opened(s.name)} open`">{{ opened(s.name) }}</small><span class="sr-only">{{ s.online ? 'online' : 'offline' }}</span>
        </button>
      </nav>
      <div class="tray">
        <span v-if="load" class="mono load" title="Average of the servers that are online"><span class="muted">CPU</span> {{ load.cpu }}% <span class="muted">MEM</span> {{ load.mem }}%</span>
        <AlertBell @open="open($event)" />
        <button type="button" class="ib" :aria-label="theme.theme === 'light' ? 'Dark theme' : 'Light theme'" :title="theme.theme === 'light' ? 'Dark theme' : 'Light theme'" @click="theme.toggle()"><LhIcon name="sun" :size="17" /></button>
        <time class="clock" :datetime="now.toISOString()"><b>{{ now.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' }) }}</b><span class="muted">{{ now.toLocaleDateString(undefined, { weekday: 'short', day: 'numeric', month: 'short' }) }}</span></time>
      </div>
    </header>

    <div class="rest">
      <nav v-if="!win" class="dock" :aria-label="desk.space ? `Apps on ${desk.space}` : 'Apps'">
        <button v-for="a in dock" :key="a.key" type="button" class="app" :class="{ on: desk.top && place(desk.top.path).app.key === a.key }" :disabled="!usable(a)"
          :title="usable(a) ? a.label : `${desk.space} is offline`" @click="clickDock(a)" @auxclick.middle.prevent="a.many && usable(a) && open(pathOf(a), true)"
          @contextmenu.prevent="usable(a) && showMenu({ x: $event.clientX, y: $event.clientY, app: a })">
          <img :src="`/icons/flat-remix/${a.icon}.svg`" width="36" height="36" alt="" draggable="false"><span>{{ a.label }}</span>
          <span v-if="windowsOf(a).length" class="dots"><span class="sr-only">{{ windowsOf(a).length }} open</span><i v-for="n in Math.min(windowsOf(a).length, 4)" :key="n" /></span>
        </button>
      </nav>

      <main ref="areaEl" class="area">
        <div class="back" @contextmenu.self.prevent="showMenu({ x: $event.clientX, y: $event.clientY })">
          <div v-if="win && server" class="shortcuts">
            <button type="button" title="Back to all your servers" @click="desk.space = ''"><img src="/icons/win/home.svg" width="46" height="46" alt="" draggable="false">Home</button>
            <template v-if="server.caps.includes('files') && operator">
            <button type="button" :disabled="!server.online" @click="open(`/files/${encodeURIComponent(server.name)}?path=/`)"><img src="/icons/win/pc.svg" width="46" height="46" alt="" draggable="false">This PC</button>
            <button type="button" :disabled="!server.online" @click="open(`/files/${encodeURIComponent(server.name)}`)"><img src="/icons/win/folder.svg" width="46" height="46" alt="" draggable="false">Files</button>
            </template>
          </div>
          <section v-if="desk.space && server" class="info" :aria-label="server.name">
            <h2>{{ server.name }}</h2>
            <p class="muted">{{ server.info.os || 'Unknown system' }}</p>
            <template v-if="server.online">
              <p :style="{ color: problems(server).length ? 'var(--warn)' : 'var(--ok)' }">{{ problems(server).join(' · ') || 'Everything looks fine' }}</p>
              <dl>
                <div><dt>CPU</dt><dd><LhMeter :value="server.info.cpu" label="CPU" /></dd></div>
                <div><dt>Memory</dt><dd><LhMeter :value="memPct(server.info.mem_used, server.info.mem_total)" :warn-at="95" label="Memory" /></dd></div>
                <div v-if="worstDisk(server) != null"><dt>Disk</dt><dd><LhMeter :value="worstDisk(server)" :warn-at="90" label="Fullest disk" /></dd></div>
                <div><dt>Up</dt><dd class="mono">{{ fmtUptime(server.info.uptime) }}</dd></div>
              </dl>
            </template>
            <template v-else>
              <p>Offline · last seen {{ fmtAgo(server.last_seen) }}</p>
              <LhButton v-if="operator && server.wake_macs.length" icon="power" @click="open(pathOf(serverApps[0]!))">Power on…</LhButton>
            </template>
          </section>
          <ul v-else-if="!desk.space" class="cards">
            <li v-for="s in store.list" :key="s.name">
              <button type="button" class="srv" :class="{ off: !s.online }" @click="desk.space = s.name">
                <img :src="isWindows(s) ? '/icons/win/pc.svg' : '/icons/flat-remix/network-server.svg'" width="56" height="56" alt="" draggable="false">
                <b>{{ s.name }}</b>
                <span :style="{ color: !s.online ? 'var(--muted)' : problems(s).length ? 'var(--warn)' : 'var(--ok)' }">{{ !s.online ? 'Offline' : problems(s)[0] ?? 'Online' }}</span>
                <span v-if="s.online" class="mono muted">{{ Math.round(s.info.cpu) }}% CPU · {{ Math.round(memPct(s.info.mem_used, s.info.mem_total) ?? 0) }}% memory</span>
              </button>
            </li>
          </ul>
        </div>

        <DeskWindow v-for="w in desk.list" v-show="!w.min && w.space === desk.space" :key="w.id" :ref="keep(w.id)" :win="w" :area="area" :active="desk.top?.id === w.id" :moving="moving" :windows="isWindowsName(w.space)"
          @moving="moving = $event" @preview="preview = $event" @close="askClose(w)" />
        <div v-if="preview" class="ghost" :class="preview" />
      </main>
    </div>

    <WinTaskbar v-if="win && server" ref="taskbar" :server="server" :servers="store.list" :apps="dock" :count="(a) => windowsOf(a).length" :active="desk.top ? place(desk.top.path).app.key : ''" :usable="usable" :now="now" :user="auth.user?.username ?? ''" :dark="theme.theme === 'dark'"
      @app="clickDock" @menu="(ev, a) => showMenu({ x: ev.clientX, y: ev.clientY, app: a })" @another="open(pathOf($event), true)" @screen="desk.space = $event" @open="open($event)" @theme="theme.toggle()" @pages="leaveDesk" @signout="signOut" />

    <div v-if="menu" ref="menuEl" class="menu" role="menu" :style="menu === 'apps' ? { left: '12px', top: '62px' } : { left: menu.x + 'px', top: menu.y + 'px' }" @keydown="menuKey">
      <template v-if="menu !== 'apps' && menu.app">
        <button v-for="w in windowsOf(menu.app)" :key="w.id" type="button" role="menuitem" @click="desk.focus(w.id); menu = null"><LhIcon name="windows" :size="18" />{{ w.title }}</button>
        <hr v-if="windowsOf(menu.app).length">
        <button v-if="menu.app.many || !windowsOf(menu.app).length" type="button" role="menuitem" @click="open(pathOf(menu.app), true)"><LhIcon name="plus" :size="18" />{{ windowsOf(menu.app).length ? 'New window' : 'Open' }}</button>
        <button v-if="windowsOf(menu.app).length" type="button" role="menuitem" class="danger" @click="closeAll(menu.app)"><LhIcon name="x" :size="18" />{{ windowsOf(menu.app).length > 1 ? 'Close all' : 'Close' }}</button>
      </template>
      <template v-else>
        <template v-if="menu !== 'apps'">
          <button v-for="a in dock.filter(usable)" :key="a.key" type="button" role="menuitem" @click="open(pathOf(a))"><WinIcon v-if="win" :app="a.key" :size="24" /><img v-else :src="`/icons/flat-remix/${a.icon}.svg`" width="24" height="24" alt="">{{ a.label }}</button>
          <hr>
        </template>
        <div v-else class="lbl">{{ auth.user?.username }} · {{ auth.user?.role }}</div>
        <button v-if="desk.here.length" type="button" role="menuitem" @click="minimiseAll"><LhIcon name="minus" :size="20" />Hide all windows</button>
        <button type="button" role="menuitem" @click="leaveDesk"><LhIcon name="list" :size="20" />Use plain pages instead</button>
        <button v-if="menu === 'apps'" type="button" role="menuitem" class="danger" @click="signOut"><LhIcon name="logout" :size="20" />Sign out</button>
      </template>
    </div>

    <LhModal v-if="closing" title="Close this window?" @close="closing = null">
      <p style="margin: 0"><b>{{ closing.title }}</b> has something unfinished, such as changes you haven't saved or an upload. Closing it now loses that.</p>
      <div class="acts"><LhButton autofocus @click="closing = null">Keep it open</LhButton><LhButton variant="danger" @click="reallyClose">Close anyway</LhButton></div>
    </LhModal>
    <LhModal v-if="full" title="Too many windows" @close="full = false">
      <p style="margin: 0">Close one of the open windows first.</p>
      <div class="acts"><LhButton variant="primary" autofocus @click="full = false">OK</LhButton></div>
    </LhModal>
    <LhModal v-if="small && !closing && !full" title="Not enough room" @close="small = false">
      <p style="margin: 0">This screen is too small for windows.</p>
      <div class="acts"><LhButton @click="small = false">Stay here</LhButton><LhButton variant="primary" autofocus @click="router.push('/')">Use plain pages</LhButton></div>
    </LhModal>
  </div>
</template>

<style scoped>
.desk { position: relative; z-index: 0; height: 100vh; height: 100dvh; overflow: hidden; display: flex; flex-direction: column; }
.panel { flex: none; position: relative; z-index: 4; display: flex; align-items: center; gap: 10px; height: 46px; margin: 8px 12px; padding: 0 6px; background: var(--panel); border: 1px solid var(--line); border-radius: 10px; }
.start { display: inline-flex; align-items: center; gap: 9px; height: 38px; padding: 0 12px; border: 0; border-radius: 7px; background: transparent; color: var(--accent); font-weight: 600; cursor: pointer; }
.start span { color: var(--text); }
.start:hover, .start[aria-expanded="true"] { background: var(--accent-soft); }
.tabs { flex: 1; min-width: 0; display: flex; gap: 4px; overflow-x: auto; }
.tab { flex: none; max-width: 200px; height: 38px; padding: 0 12px; display: inline-flex; align-items: center; gap: 8px; border: 0; border-radius: 6px; background: transparent; font-size: 13px; font-weight: 500; white-space: nowrap; cursor: pointer; }
.tab > span:not(.sr-only) { overflow: hidden; text-overflow: ellipsis; }
.tab i { flex: none; width: 9px; height: 9px; border-radius: 50%; }
.tab small { padding: 0 6px; border-radius: 8px; background: var(--hover); }
.tab:hover { background: var(--hover); }
.tab.on { background: var(--accent-soft); box-shadow: inset 0 -2px 0 var(--accent); }
.tab:focus-visible { outline-offset: -2px; }
.tray { flex: none; display: flex; align-items: center; gap: 8px; padding-right: 8px; }
.load { font-size: 12px; white-space: nowrap; }
.ib { width: 36px; height: 36px; display: inline-flex; align-items: center; justify-content: center; border: 0; border-radius: 6px; background: transparent; color: var(--muted); cursor: pointer; }
.ib:hover { background: var(--hover); color: var(--text); }
.clock { display: flex; flex-direction: column; align-items: flex-end; font-size: 13px; line-height: 1.2; white-space: nowrap; }
.clock span { font-size: 11px; }
.rest { flex: 1; min-height: 0; display: flex; }
.dock { flex: none; align-self: stretch; position: relative; z-index: 2; width: 80px; margin: 0 8px 12px 12px; padding: 6px; overflow-y: auto; display: flex; flex-direction: column; gap: 4px; background: var(--panel); border: 1px solid var(--line); border-radius: 10px; }
.app { position: relative; padding: 8px 2px 10px; display: flex; flex-direction: column; align-items: center; gap: 4px; border: 0; border-radius: 8px; background: transparent; font-size: 11px; cursor: pointer; }
.app:hover:not(:disabled) { background: var(--hover); }
.app.on { background: var(--accent-soft); }
.app:disabled { opacity: .4; cursor: default; }
.app:disabled img { filter: grayscale(1); }
.dots { position: absolute; bottom: 3px; display: flex; gap: 3px; }
.dots i { width: 5px; height: 5px; border-radius: 50%; background: var(--accent); }
.area { flex: 1; min-width: 0; min-height: 0; position: relative; isolation: isolate; overflow: hidden; }
.back { position: absolute; inset: 0; overflow: auto; }
.info { position: absolute; top: 24px; right: 32px; width: 270px; display: flex; flex-direction: column; gap: 8px; pointer-events: none; }
.info :deep(.btn) { pointer-events: auto; }
.info h2 { font: 700 26px 'JetBrains Mono', monospace; overflow-wrap: anywhere; }
.info p { margin: 0; font-size: 13px; }
.info dl { margin: 8px 0 0; display: flex; flex-direction: column; gap: 8px; font-size: 13px; }
.info dl > div { display: grid; grid-template-columns: 70px 1fr; align-items: center; }
.info dt { color: var(--muted); }
.info dd { margin: 0; }
.shortcuts { position: absolute; left: 14px; top: 16px; display: flex; flex-direction: column; gap: 12px; }
.shortcuts button { width: 84px; padding: 8px 2px; display: flex; flex-direction: column; align-items: center; gap: 5px; border: 0; border-radius: 4px; background: transparent; font-family: inherit; font-size: 12px; cursor: pointer; }
.shortcuts button:hover:not(:disabled) { background: color-mix(in srgb, var(--panel) 45%, transparent); }
.shortcuts button:disabled { opacity: .5; cursor: default; }
.win11 { color: var(--text); }
.win11 .info h2 { font: 600 26px var(--ui); }
.cards { margin: 0; padding: 28px; list-style: none; display: flex; flex-wrap: wrap; gap: 16px; pointer-events: none; }
.srv { pointer-events: auto; width: 210px; min-height: 160px; padding: 18px 12px; display: flex; flex-direction: column; align-items: center; gap: 5px; border: 1px solid var(--line); border-radius: 10px; background: color-mix(in srgb, var(--panel) 85%, transparent); font-size: 12px; text-align: center; overflow-wrap: anywhere; cursor: pointer; }
.srv b { font-size: 15px; }
.srv:hover { border-color: var(--accent); }
.srv.off img { filter: grayscale(1); opacity: .5; }
.ghost { position: absolute; z-index: 100000; inset: 6px; border: 2px solid var(--accent); border-radius: 10px; background: var(--accent-soft); opacity: .6; pointer-events: none; }
.ghost.left { right: 50%; }
.ghost.right { left: 50%; }
.menu { position: fixed; z-index: 3; min-width: 230px; max-height: calc(100vh - 76px); overflow: auto; padding: 6px; border: 1px solid var(--line2); border-radius: 8px; background: var(--raised); box-shadow: 0 8px 24px rgb(0 0 0 / .4); }
.menu button { width: 100%; min-height: 38px; padding: 0 10px; display: flex; align-items: center; gap: 12px; border: 0; border-radius: 5px; background: transparent; text-align: left; font-size: 14px; cursor: pointer; }
.menu button:hover, .menu button:focus-visible { background: var(--accent-soft); outline: none; }
.menu .lbl { padding: 6px 10px 2px; }
.menu .danger { color: var(--danger); }
hr { margin: 6px 4px; border: 0; border-top: 1px solid var(--line); }
.acts { display: flex; justify-content: flex-end; gap: 8px; margin-top: 8px; }
</style>

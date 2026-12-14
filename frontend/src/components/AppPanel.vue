<script setup lang="ts">
import { computed, onBeforeUnmount } from 'vue'
import { RouterLink, useRoute, useRouter } from 'vue-router'
import AlertBell from './AlertBell.vue'
import LhIcon from './LhIcon.vue'
import type { IconName } from './icons'
import { memPct } from '@/api/format'
import { roomy, setHome } from '@/desk/embed'
import { useAuthStore } from '@/stores/auth'
import { useServersStore } from '@/stores/servers'
import { useThemeStore } from '@/stores/theme'

const route = useRoute()
const router = useRouter()
const auth = useAuthStore()
const theme = useThemeStore()
const store = useServersStore()
onBeforeUnmount(store.startPolling())

const operator = auth.can('operator')
const owner = auth.can('owner')
const items = computed(() => ([

  { key: 'overview', to: '/', label: 'Overview', icon: 'grid' },
  { key: 'terminal', to: '/terminal', label: 'Terminal', icon: 'term' },
  { key: 'files', to: '/files', label: 'Files', icon: 'folder' },
  { key: 'deploy', to: '/deploy', label: 'Deploy', icon: 'upload', op: true },
  { key: 'run', to: '/run', label: 'Run', icon: 'code', op: true },
  { key: 'uptime', to: '/uptime', label: 'Uptime', icon: 'check' },
  { key: 'lab', to: '/lab', label: 'App lab', icon: 'bars', own: true },
  { key: 'phones', to: '/phones', label: 'Phones', icon: 'phone' },
  { key: 'sync', to: '/sync', label: 'Sync', icon: 'sync' },
  { key: 'desktop', to: '/desktop', label: 'Remote', icon: 'monitor' },
  { key: 'audit', to: '/audit', label: 'Audit', icon: 'list' },
  { key: 'users', to: '/users', label: 'Users', icon: 'users' },
] as { key: string; to: string; label: string; icon: IconName; op?: boolean; own?: boolean }[]).filter((i) => (!i.op || operator.value) && (!i.own || owner.value)))
const active = computed(() => route.meta.nav)
const themeLabel = computed(() => theme.theme === 'light' ? 'Dark theme' : 'Light theme')

// Averages over the servers that are online.
const load = computed(() => {
  const on = store.list.filter((s) => s.online)
  if (!on.length) return null
  const sum = (f: (s: typeof on[number]) => number) => on.reduce((a, s) => a + f(s), 0)
  return { cpu: Math.round(sum((s) => s.info.cpu) / on.length), mem: Math.round(memPct(sum((s) => s.info.mem_used), sum((s) => s.info.mem_total)) ?? 0) }
})

const canDesk = roomy()
function toDesk() {
  setHome('desk')
  void router.push('/desk')
}

async function signOut() {
  await auth.logout()
  await router.push({ name: 'login' })
}
</script>

<template>
  <header class="panel">
    <RouterLink to="/" class="brand" aria-label="labhub, overview"><LhIcon name="server" :size="22" /><span>labhub</span></RouterLink>
    <nav aria-label="Main" class="items">
      <RouterLink
        v-for="it in items" :key="it.key" :to="it.to" class="item"
        :class="{ on: active === it.key }" :aria-current="active === it.key ? 'page' : undefined"
      >
        <LhIcon :name="it.icon" :size="17" />{{ it.label }}
      </RouterLink>
    </nav>
    <div class="tray">
      <span v-if="load" class="load mono" title="Average of the servers that are online"><span class="muted">CPU</span> {{ load.cpu }}% <span class="muted">MEM</span> {{ load.mem }}%</span>
      <AlertBell @open="router.push($event)" />
      <button v-if="canDesk" type="button" class="icon-btn" aria-label="Desktop with windows" title="Desktop with windows" @click="toDesk"><LhIcon name="windows" /></button>
      <button type="button" class="icon-btn" :aria-label="themeLabel" :title="themeLabel" @click="theme.toggle()"><LhIcon name="sun" /></button>
      <span class="who mono" :title="`${auth.user?.role} · 2FA ${auth.user?.totp_enabled ? 'on' : 'off'}`">{{ auth.user?.username }}</span>
      <button type="button" class="icon-btn" aria-label="Sign out" title="Sign out" @click="signOut"><LhIcon name="logout" /></button>
    </div>
  </header>
</template>

<style scoped>
.panel { position: relative; z-index: 4; flex: none; display: flex; align-items: center; justify-content: space-between; gap: 4px 12px; margin: 10px 12px 0; padding: 3px 8px 3px 14px; background: var(--panel); border: 1px solid var(--line); border-radius: 10px; }
.brand { display: inline-flex; align-items: center; gap: 10px; min-height: 44px; font-size: 16px; font-weight: 600; color: var(--accent); text-decoration: none; }
.brand span { color: var(--text); }
.items { display: flex; gap: 2px; min-width: 0; overflow-x: auto; }
.item { display: inline-flex; align-items: center; gap: 8px; min-height: 44px; padding: 0 12px; border-radius: 6px; color: var(--text); text-decoration: none; font-weight: 500; white-space: nowrap; }
.item:hover { background: var(--hover); }
.item.on { background: var(--accent-soft); color: var(--accent); }
.item:focus-visible { outline-offset: -2px; }
.tray { display: flex; align-items: center; gap: 4px; }
.load { font-size: 12px; white-space: nowrap; margin-right: 6px; }
.who { max-width: 140px; overflow: hidden; text-overflow: ellipsis; font-size: 13px; }
.icon-btn { display: inline-flex; width: 44px; height: 44px; align-items: center; justify-content: center; color: var(--muted); background: transparent; border: 0; border-radius: 6px; cursor: pointer; }
.icon-btn:hover { background: var(--hover); color: var(--text); }
@media (max-width: 1560px) { .load { display: none; } }
@media (max-width: 1400px) {
  .panel { flex-wrap: wrap; }
  .items { order: 3; width: 100%; }
}
</style>

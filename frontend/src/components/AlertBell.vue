<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import LhIcon from './LhIcon.vue'
import { fmtAgo } from '@/api/format'
import { useAuthStore } from '@/stores/auth'
import type { Alert } from '@/api/types'
import { useAlertsStore } from '@/stores/alerts'

defineProps<{ up?: boolean }>()
const emit = defineEmits<{ open: [path: string] }>()
const operator = useAuthStore().can('operator')
const alerts = useAlertsStore()
onBeforeUnmount(alerts.start())

const open = ref(false)
const root = ref<HTMLElement | null>(null)
function toggle() {
  open.value = !open.value
  if (!open.value) alerts.markSeen()
}
function shut() {
  if (open.value) toggle()
}
// What to do about it.
const fix = (a: Alert) => !operator.value || a.ended_at || !a.kind.startsWith('disk') ? '' : `/servers/${encodeURIComponent(a.server)}/storage`
function go(a: Alert) {
  shut()
  alerts.dismiss(a.id)
  emit('open', fix(a))
}

const outside = (ev: Event) => { if (!root.value?.contains(ev.target as Node)) shut() }
const blur = () => { if (document.activeElement?.tagName === 'IFRAME') shut() } // a window on the desktop
onMounted(() => { document.addEventListener('pointerdown', outside); window.addEventListener('blur', blur) })
onBeforeUnmount(() => { document.removeEventListener('pointerdown', outside); window.removeEventListener('blur', blur) })
</script>

<template>
  <div ref="root" class="bell" @keydown.escape="shut">
    <button type="button" class="ib" :aria-expanded="open" :aria-label="alerts.unread ? `Alerts, ${alerts.unread} new` : 'Alerts'" title="Alerts" @click="toggle">
      <LhIcon name="bell" :size="17" /><span v-if="alerts.unread" class="n" aria-hidden="true">{{ alerts.unread > 9 ? '9+' : alerts.unread }}</span>
    </button>
    <section v-if="open" class="pop" :class="{ up }" aria-label="Alerts">
      <h2>Alerts</h2>
      <button v-if="alerts.canPop" type="button" class="btn btn-sm" @click="alerts.allowPop()">Also show them on this computer</button>
      <p v-if="!alerts.list.length" class="muted">Nothing has needed your attention.</p>
      <ul v-else>
        <li v-for="a in alerts.list" :key="a.id" :class="{ over: a.ended_at, new: a.id > alerts.seen }">
          <LhIcon :name="a.ended_at ? 'check' : 'alert'" :size="16" />
          <div><div>{{ a.text }}</div><div class="muted small">{{ a.ended_at ? `Over · ${fmtAgo(a.ended_at)}` : `Since ${fmtAgo(a.started_at)}` }}</div><button v-if="fix(a)" type="button" class="btn btn-sm" style="margin-top: 6px" @click="go(a)">Free up space</button></div>
        </li>
      </ul>
    </section>
    <div class="toasts" role="status">
      <div v-for="a in alerts.fresh" :key="a.id" class="toast"><LhIcon name="alert" :size="17" /><span>{{ a.text }}<button v-if="fix(a)" type="button" class="go" @click="go(a)">Free up space</button></span><button type="button" aria-label="Dismiss" @click="alerts.dismiss(a.id)"><LhIcon name="x" :size="14" /></button></div>
    </div>
  </div>
</template>

<style scoped>
.bell { position: relative; }
.ib { position: relative; width: 40px; height: 40px; display: inline-flex; align-items: center; justify-content: center; border: 0; border-radius: 6px; background: transparent; color: var(--muted); cursor: pointer; }
.ib:hover { background: var(--hover); color: var(--text); }
.n { position: absolute; top: 3px; right: 2px; min-width: 16px; padding: 0 4px; border-radius: 8px; background: var(--warn); color: #1A1A1A; font: 700 10px/16px Inter, sans-serif; text-align: center; }
.pop { position: absolute; z-index: 30; top: calc(100% + 8px); right: -60px; width: min(360px, calc(100vw - 24px)); max-height: 70vh; overflow: auto; padding: 14px; border: 1px solid var(--line2); border-radius: 8px; background: var(--raised); box-shadow: 0 8px 24px rgb(0 0 0 / .4); display: flex; flex-direction: column; gap: 10px; }
.pop.up { top: auto; bottom: calc(100% + 12px); }
h2 { font-size: 15px; }
p { margin: 0; font-size: 13px; }
ul { margin: 0; padding: 0; list-style: none; }
li { display: flex; gap: 10px; padding: 9px 0; border-top: 1px solid var(--line); font-size: 13px; color: var(--text); overflow-wrap: anywhere; }
li > svg { flex: none; margin-top: 2px; color: var(--warn); }
li.over > svg { color: var(--ok); }
li.over { opacity: .75; }
li.new { font-weight: 600; }
.small { font-size: 12px; font-weight: 400; }
.toasts { position: fixed; z-index: 40; right: 16px; bottom: 16px; width: min(340px, calc(100vw - 32px)); display: flex; flex-direction: column; gap: 8px; }
.toast { display: flex; align-items: flex-start; gap: 10px; padding: 12px; border: 1px solid var(--warn); border-radius: 8px; background: var(--raised); box-shadow: 0 8px 24px rgb(0 0 0 / .4); font-size: 13px; }
.toast svg { flex: none; color: var(--warn); }
.toast span { flex: 1; overflow-wrap: anywhere; }
.toast .go { display: block; margin-top: 4px; padding: 0; color: var(--accent); text-decoration: underline; }
.toast button { padding: 2px; border: 0; background: none; cursor: pointer; }
</style>

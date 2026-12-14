<script setup lang="ts">
import { computed } from 'vue'
import LhIcon from '@/components/LhIcon.vue'
import type { IconName } from '@/components/icons'
import { fmtAgo, fmtBytes } from '@/api/format'
import type { Phone } from '@/api/types'
import type { Tab } from './kinds'

// The phone, drawn as one: what it holds is opened from here.
const props = defineProps<{ phone: Phone; tab: Tab; counts: Partial<Record<Tab, number>>; owner: boolean }>()
const emit = defineEmits<{ tab: [t: Tab] }>()

const bad = computed(() => props.phone.findings.filter((f) => f.level === 'bad').length)
const warn = computed(() => props.phone.findings.filter((f) => f.level === 'warn').length)
const word = computed(() => !props.phone.last_at ? 'Waiting for it' : bad.value ? `${bad.value} ${bad.value === 1 ? 'danger' : 'dangers'}` : warn.value ? `${warn.value} to look at` : 'Looks safe')
const apps = computed(() => ([
  { key: 'safety', label: 'Safety', icon: 'shield', bg: bad.value ? '#C0392B' : warn.value ? '#B9770E' : '#1E8449', n: bad.value + warn.value },
  { key: 'image', label: 'Photos', icon: 'image', bg: '#1577B8', own: true },
  { key: 'video', label: 'Videos', icon: 'film', bg: '#7A4CC2', own: true },
  { key: 'audio', label: 'Music', icon: 'music', bg: '#C4501B', own: true },
  { key: 'files', label: 'Files', icon: 'folder', bg: '#B7860B', own: true },
  { key: 'about', label: 'About', icon: 'phone', bg: '#5F7386' },
] as { key: Tab; label: string; icon: IconName; bg: string; own?: boolean; n?: number }[]).filter((a) => !a.own || props.owner))
const used = computed(() => props.phone.report.storage_total ? Math.round((1 - props.phone.report.storage_free / props.phone.report.storage_total) * 100) : 0)
</script>

<template>
  <div class="dev">
    <div class="glass">
      <div class="status"><span>{{ phone.last_at ? fmtAgo(phone.last_at) : '—' }}</span><i aria-hidden="true" /><span :title="phone.report.charging ? 'Charging' : 'Battery'">{{ phone.report.battery == null ? '' : `${phone.report.battery}%` }}<template v-if="phone.report.charging"> charging</template></span></div>
      <div class="hello"><h2>{{ phone.name }}</h2><span>{{ phone.report.model || 'Android phone' }}</span><span class="pill" :class="{ bad, warn: !bad && warn, off: !phone.last_at }">{{ word }}</span></div>
      <nav class="apps" :aria-label="`On ${phone.name}`">
        <button v-for="a in apps" :key="a.key" type="button" :class="{ on: tab === a.key }" :aria-current="tab === a.key ? 'true' : undefined" @click="emit('tab', a.key)"><span class="ic" :style="{ background: a.bg }"><LhIcon :name="a.icon" :size="24" /><em v-if="a.n">{{ a.n }}</em></span>{{ a.label }}<small v-if="counts[a.key] != null">{{ counts[a.key]!.toLocaleString() }}</small></button>
      </nav>
      <div v-if="phone.report.storage_total" class="store"><div><span>Storage</span><span>{{ fmtBytes(phone.report.storage_free) }} free</span></div><div class="meter"><span :style="{ width: used + '%', background: used >= 95 ? '#FF8F2B' : '#2ECC71' }" /></div></div>
    </div>
  </div>
</template>

<style scoped>
.dev { width: 100%; max-width: 290px; padding: 9px; border-radius: 38px; background: #0A0B0C; box-shadow: 0 0 0 1px var(--line2), 0 12px 34px rgb(0 0 0 / .28); }
.glass { min-height: 530px; padding: 14px 16px 22px; display: flex; flex-direction: column; border-radius: 30px; color: #fff; background: #123A2A; background-image: radial-gradient(120% 60% at 90% 0%, #1F6B47 0%, transparent 70%), radial-gradient(120% 70% at 0% 100%, #0B2A3D 0%, transparent 75%); }
.status { display: grid; grid-template-columns: 1fr auto 1fr; align-items: center; font-size: 12px; } .status > span:last-child { text-align: right; } .status i { width: 12px; height: 12px; border-radius: 50%; background: #000; }
.hello { margin: 34px 0 auto; display: flex; flex-direction: column; align-items: flex-start; gap: 3px; overflow-wrap: anywhere; } h2 { font: 700 22px 'JetBrains Mono', monospace; } .hello span { font-size: 13px; color: #D5E5DC; }
.pill { margin-top: 8px; padding: 4px 12px; border-radius: 14px; background: rgb(8 23 14 / .65); font-weight: 600; } .hello .pill { color: #7DF0AC; } .hello .pill.warn { color: #FFC078; } .hello .pill.bad { color: #FFB0B8; } .hello .pill.off { color: #D5E5DC; }
.apps { margin: 26px 0 20px; display: grid; grid-template-columns: repeat(3, 1fr); gap: 12px 4px; }
.apps button { padding: 8px 2px; display: flex; flex-direction: column; align-items: center; gap: 5px; border: 0; border-radius: 16px; background: transparent; color: #fff; font-size: 12px; cursor: pointer; } .apps button:hover { background: rgb(255 255 255 / .1); } .apps button.on { background: rgb(255 255 255 / .2); } .apps button:focus-visible { outline-color: #fff; }
.ic { position: relative; width: 52px; height: 52px; display: flex; align-items: center; justify-content: center; border-radius: 15px; } em { position: absolute; top: -5px; right: -5px; min-width: 20px; padding: 0 5px; border-radius: 10px; background: #fff; color: #1A1A1A; font: 700 11px/20px Inter, sans-serif; text-align: center; }
.apps small { margin-top: -3px; font-size: 11px; color: #C4D8CD; }
.store { font-size: 12px; } .store > div:first-child { display: flex; justify-content: space-between; } .meter { height: 6px; margin-top: 6px; border-radius: 3px; background: rgb(255 255 255 / .2); overflow: hidden; } .meter span { display: block; height: 100%; }
@media (max-width: 899px) { .dev { max-width: none; border-radius: 26px; padding: 6px; } .glass { min-height: 0; border-radius: 21px; } .hello { margin-top: 16px; } .apps { grid-template-columns: repeat(auto-fit, minmax(84px, 1fr)); margin: 16px 0; } }
</style>

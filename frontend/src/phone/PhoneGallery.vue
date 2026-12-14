<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, ref, watch } from 'vue'
import PhoneViewer from './PhoneViewer.vue'
import { fmtSecs, type Item } from './kinds'
import LhIcon from '@/components/LhIcon.vue'
import { labThumbUrl } from '@/api/client'
import { fmtSize } from '@/api/format'
import type { LabMedia } from '@/api/types'

// The phone's photos, videos or music, as its own gallery would show them.
const props = defineProps<{ device: string; kind: 'image' | 'video' | 'audio'; media: LabMedia[] }>()
const emit = defineEmits<{ deleted: [path: string] }>()

const album = ref('')
const query = ref('')
const mine = computed(() => props.media.filter((m) => m.kind === props.kind))
const albums = computed(() => {
  const n = new Map<string, number>()
  for (const m of mine.value) if (m.album) n.set(m.album, (n.get(m.album) ?? 0) + 1)
  return [...n].sort((a, b) => b[1] - a[1]).slice(0, 10)
})
const chosen = computed(() => {
  const q = query.value.trim().toLowerCase()
  return mine.value.filter((m) => (!album.value || m.album === album.value) && (!q || m.path.toLowerCase().includes(q) || m.title?.toLowerCase().includes(q) || m.artist?.toLowerCase().includes(q)))
    .sort((a, b) => b.mtime - a.mtime)
})
watch(() => props.kind, () => { album.value = query.value = ''; most.value = 90 })
watch([album, query], () => { most.value = 90 })

// A screenful or two at a time: each picture comes from the phone.
const most = ref(90)
const end = ref<HTMLElement | null>(null)
let io: IntersectionObserver | null = null
watch(end, (e) => {
  io?.disconnect()
  if (!e) return
  io = new IntersectionObserver(([x]) => { if (x?.isIntersecting && most.value < chosen.value.length) most.value += 60 }, { rootMargin: '400px' })
  io.observe(e)
})
onBeforeUnmount(() => io?.disconnect())

const month = (t: number) => new Date(t * 1000).toLocaleDateString(undefined, { month: 'long', year: 'numeric' })
const groups = computed(() => {
  const out: { name: string; list: { m: LabMedia; i: number }[] }[] = []
  chosen.value.slice(0, most.value).forEach((m, i) => {
    const name = month(m.mtime)
    if (out.at(-1)?.name !== name) out.push({ name, list: [] })
    out.at(-1)!.list.push({ m, i })
  })
  return out
})
const nameOf = (m: LabMedia) => m.path.split('/').pop()!
const items = computed<Item[]>(() => chosen.value.map((m) => ({ path: m.path, name: nameOf(m), kind: m.kind, size: m.size, mtime: m.mtime, title: m.title })))
const viewing = ref(-1)
const words = { image: ['photo', 'photos'], video: ['video', 'videos'], audio: ['song', 'songs'] } as const
const count = computed(() => `${chosen.value.length} ${words[props.kind][chosen.value.length === 1 ? 0 : 1]}`)
const root = ref<HTMLElement | null>(null)
async function closed() {
  const i = viewing.value
  viewing.value = -1
  await nextTick()
  root.value?.querySelector<HTMLElement>(`[data-i="${i}"]`)?.focus()
}
const broken = (ev: Event) => { (ev.target as HTMLElement).classList.add('none') }
</script>

<template>
  <div ref="root" class="gal">
    <div class="bar">
      <div class="albums" role="group" aria-label="Albums"><button type="button" :class="{ on: !album }" :aria-pressed="!album" @click="album = ''">All</button><button v-for="[a, n] in albums" :key="a" type="button" :class="{ on: album === a }" :aria-pressed="album === a" @click="album = a">{{ a }} <span>{{ n }}</span></button></div>
      <label class="find"><LhIcon name="search" :size="15" /><input v-model="query" placeholder="Search" aria-label="Search by name"></label>
    </div>
    <p v-if="!chosen.length" class="empty muted">{{ mine.length ? 'Nothing matches.' : `There are no ${words[kind][1]} on this phone.` }}</p>

    <template v-else-if="kind === 'audio'">
      <ul class="songs"><li v-for="(m, i) in chosen.slice(0, most)" :key="m.path"><button type="button" :data-i="i" @click="viewing = i"><span class="cover"><LhIcon name="music" :size="20" /><img :src="labThumbUrl(device, m.path, 128, m.mtime)" alt="" loading="lazy" @error="broken"></span><span class="ttl"><b>{{ m.title || nameOf(m) }}</b><small class="muted">{{ m.artist && m.artist !== '<unknown>' ? m.artist : m.album }}</small></span><small class="muted">{{ m.secs ? fmtSecs(m.secs) : fmtSize(m.size) }}</small></button></li></ul>
    </template>
    <template v-else>
      <section v-for="g in groups" :key="g.name" :aria-label="g.name">
        <h3>{{ g.name }}</h3>
        <div class="grid" :class="kind"><button v-for="{ m, i } in g.list" :key="m.path" type="button" :data-i="i" :title="nameOf(m)" :aria-label="`Open ${nameOf(m)}`" @click="viewing = i">
          <LhIcon :name="kind === 'video' ? 'film' : 'image'" :size="26" /><img :src="labThumbUrl(device, m.path, 320, m.mtime)" alt="" loading="lazy" decoding="async" @error="broken">
          <span v-if="kind === 'video'" class="dur"><LhIcon name="play" :size="11" />{{ fmtSecs(m.secs ?? 0) }}</span>
        </button></div>
      </section>
    </template>
    <div ref="end" class="end muted">{{ most < chosen.length ? 'Loading more…' : chosen.length ? count : '' }}</div>
    <PhoneViewer v-if="viewing >= 0 && items.length" :device="device" :items="items" :start="viewing" @close="closed" @deleted="emit('deleted', $event)" />
  </div>
</template>

<style scoped>
.gal { padding: 12px 16px 16px; }
.bar { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 10px; }
.albums { flex: 1 1 260px; min-width: 0; display: flex; gap: 6px; overflow-x: auto; scrollbar-width: none; }
.albums button { flex: none; min-height: 36px; padding: 0 14px; border: 0; border-radius: 18px; background: var(--hover); font-size: 13px; cursor: pointer; } .albums span { color: var(--muted); font-size: 12px; }
.albums button.on { background: var(--primary); color: var(--on-primary); } .albums button.on span { color: inherit; }
.find { display: flex; align-items: center; gap: 8px; min-height: 36px; padding: 0 12px; border-radius: 18px; background: var(--hover); color: var(--muted); } .find input { width: 130px; border: 0; outline: none; background: transparent; color: var(--text); font-size: 13px; } .find:focus-within { outline: 2px solid var(--accent); }
h3 { margin: 18px 0 8px; font-size: 14px; }
.grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(112px, 1fr)); gap: 4px; } .grid.video { grid-template-columns: repeat(auto-fill, minmax(170px, 1fr)); gap: 8px; }
.grid button { position: relative; aspect-ratio: 1; padding: 0; display: flex; align-items: center; justify-content: center; border: 0; border-radius: 6px; overflow: hidden; background: var(--hover); color: var(--line2); cursor: pointer; } .grid.video button { aspect-ratio: 16 / 10; border-radius: 10px; }
.grid img { position: absolute; inset: 0; width: 100%; height: 100%; object-fit: cover; transition: transform .2s; } .grid button:hover img { transform: scale(1.04); } img.none { display: none; }
.dur { position: absolute; right: 6px; bottom: 6px; display: inline-flex; align-items: center; gap: 4px; padding: 2px 7px; border-radius: 10px; background: rgb(0 0 0 / .72); color: #fff; font-size: 12px; }
.songs { margin: 12px 0 0; padding: 0; list-style: none; } .songs button { width: 100%; min-height: 56px; padding: 6px 8px; display: flex; align-items: center; gap: 14px; border: 0; border-radius: 8px; background: transparent; text-align: left; cursor: pointer; } .songs button:hover { background: var(--hover); }
.cover { position: relative; flex: none; width: 44px; height: 44px; display: flex; align-items: center; justify-content: center; border-radius: 8px; overflow: hidden; background: var(--hover); color: var(--muted); } .cover img { position: absolute; inset: 0; width: 100%; height: 100%; object-fit: cover; }
.ttl { flex: 1; min-width: 0; display: flex; flex-direction: column; } .ttl > * { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; } small { font-size: 12px; }
.empty { padding: 40px 0; text-align: center; } .end { padding: 18px 0 4px; text-align: center; font-size: 12px; }
@media (max-width: 600px) { .grid { grid-template-columns: repeat(auto-fill, minmax(84px, 1fr)); } .find { flex: 1; } .find input { width: 100%; } }
@media (prefers-reduced-motion: reduce) { .grid img { transition: none; } }
</style>

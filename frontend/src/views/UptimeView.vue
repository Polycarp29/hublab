<script setup lang="ts">
import { onBeforeUnmount, reactive, ref } from 'vue'
import LhButton from '@/components/LhButton.vue'
import LhModal from '@/components/LhModal.vue'
import LhPrompt from '@/components/LhPrompt.vue'
import LhStatus from '@/components/LhStatus.vue'
import { api } from '@/api/client'
import { fmtAgo } from '@/api/format'
import { useAuthStore } from '@/stores/auth'
import type { Check } from '@/api/types'

const operator = useAuthStore().can('operator')
const list = ref<Check[] | null>(null)
const error = ref('')
const msg = (e: unknown, other: string) => e instanceof Error ? e.message : other
async function load() {
  try { list.value = await api.checks(); error.value = '' } catch (e) { error.value = msg(e, 'Could not load the checks') }
}
void load()
const timer = setInterval(load, 5000)
onBeforeUnmount(() => clearInterval(timer))

const chip = (c: Check) => c.paused ? { state: 'offline' as const, label: 'Paused' } : c.state === 'up' ? { state: 'online' as const, label: 'Up' }
  : c.state === 'down' ? { state: 'warn' as const, label: 'Down' } : c.state === 'unsure' ? { state: 'warn' as const, label: 'Checking' } : { state: 'syncing' as const, label: 'Not checked yet' }
const pct = (n: number) => n < 0 ? '—' : `${n === 100 ? 100 : Math.min(99.99, n).toFixed(2)}%`
const barColor = (up: number) => up < 0 ? 'var(--line)' : up >= 99.9 ? 'var(--ok)' : up >= 50 ? 'var(--warn)' : 'var(--danger)'
const barTitle = (b: Check['bars'][number]) => `${new Date(b.t * 1000).toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' })}: ${b.up < 0 ? 'not known' : `${pct(b.up)} up${b.ms ? `, ${b.ms} ms` : ''}`}`
const certDays = (c: Check) => Math.floor((Date.parse(c.cert_ends) - Date.now()) / 86400000)

const blank = { name: '', target: '', keyword: '', insecure: false, every: 60, paused: false }
const form = reactive({ ...blank })
const editing = ref<null | 'new' | Check>(null)
const saving = ref(false)
const formError = ref('')
function edit(c: 'new' | Check) {
  Object.assign(form, blank, c === 'new' ? {} : { name: c.name, target: c.target, keyword: c.keyword, insecure: c.insecure, every: c.every, paused: c.paused })
  formError.value = ''
  editing.value = c
}
async function save() {
  saving.value = true
  formError.value = ''
  try {
    await api.saveCheck({ ...form, name: form.name.trim() || form.target.replace(/^https?:\/\//, '').slice(0, 80) }, editing.value === 'new' || !editing.value ? undefined : editing.value.id)
    editing.value = null
    await load()
  } catch (e) { formError.value = msg(e, 'Could not save it') } finally { saving.value = false }
}
const deleting = ref<Check | null>(null)
async function remove() {
  const c = deleting.value
  deleting.value = null
  if (!c) return
  try { await api.deleteCheck(c.id); await load() } catch (e) { error.value = msg(e, 'Could not remove it') }
}
</script>

<template>
  <header class="head">
    <div><LhPrompt path="~/uptime">Uptime</LhPrompt><p class="muted" style="margin: 4px 0 0">Websites and services, checked from this hub. You get an alert when one stops answering.</p></div>
    <LhButton v-if="operator && !editing" variant="primary" icon="plus" @click="edit('new')">Add check</LhButton>
  </header>
  <p v-if="error" class="err" role="alert" style="margin: 0">{{ error }}</p>

  <form v-if="editing" class="card form" @submit.prevent="save">
    <h2>{{ editing === 'new' ? 'Add a check' : `Change ${editing.name}` }}</h2>
    <label>Address<input v-model="form.target" class="field mono" required placeholder="https://example.com   or   192.168.1.5:22" autocomplete="off" spellcheck="false"><small class="muted">A website, or a computer and port.</small></label>
    <div class="two">
      <label>Name<input v-model="form.name" class="field" maxlength="80" placeholder="My website" autocomplete="off"></label>
      <label>Check<select v-model="form.every" class="field"><option :value="30">Every 30 seconds</option><option :value="60">Every minute</option><option :value="300">Every 5 minutes</option><option :value="900">Every 15 minutes</option></select></label>
    </div>
    <template v-if="form.target.trim().startsWith('http')">
      <label>The page must say<input v-model="form.keyword" class="field" maxlength="200" placeholder="Optional" autocomplete="off"></label>
      <label v-if="form.target.trim().startsWith('https')" class="chk"><input v-model="form.insecure" type="checkbox">Its certificate doesn't have to be trusted</label>
    </template>
    <label v-if="editing !== 'new'" class="chk"><input v-model="form.paused" type="checkbox">Paused</label>
    <p v-if="formError" class="err" role="alert" style="margin: 0">{{ formError }}</p>
    <div class="btns"><LhButton @click="editing = null">Cancel</LhButton><LhButton type="submit" variant="primary" :disabled="saving">{{ saving ? 'Saving…' : 'Save' }}</LhButton></div>
  </form>

  <p v-if="!list && !error" class="muted">Loading…</p>
  <div v-else-if="list && !list.length && !editing" class="card form"><h2>Nothing is checked yet</h2><p class="muted" style="margin: 0">Add your websites and services to see when they go down.</p></div>

  <section v-for="c in list ?? []" :key="c.id" class="card check" :aria-label="c.name">
    <div class="top">
      <div class="who"><LhStatus v-bind="chip(c)" /><div style="min-width: 0"><h2>{{ c.name }}</h2><div class="mono muted where">{{ c.target }}</div></div></div>
      <div class="nums"><div><b class="mono">{{ pct(c.day) }}</b><span class="muted">24 hours</span></div><div><b class="mono">{{ pct(c.month) }}</b><span class="muted">30 days</span></div><div><b class="mono">{{ c.state === 'up' ? `${c.ms} ms` : '—' }}</b><span class="muted">answer</span></div></div>
    </div>
    <div class="bars" role="img" :aria-label="`Last 24 hours: ${pct(c.day)} up`"><span v-for="b in c.bars" :key="b.t" :title="barTitle(b)" :style="{ background: barColor(b.up) }" /></div>
    <div class="foot">
      <span v-if="c.paused" class="muted">Not being checked</span>
      <span v-else-if="c.msg" :style="{ color: c.state === 'down' ? 'var(--danger)' : 'var(--warn)' }">{{ c.msg }} · since {{ fmtAgo(c.since) }}</span>
      <span v-else-if="c.at" class="muted">Up since {{ fmtAgo(c.since) }}</span>
      <span v-if="c.cert_ends" :style="{ color: certDays(c) < 14 ? 'var(--warn)' : 'var(--muted)' }">Certificate: {{ certDays(c) }} days left</span>
      <span v-if="operator" class="btns"><LhButton size="sm" @click="edit(c)">Change</LhButton><LhButton size="sm" variant="danger" @click="deleting = c">Remove</LhButton></span>
    </div>
  </section>

  <LhModal v-if="deleting" :title="`Stop checking ${deleting.name}?`" @close="deleting = null">
    <p style="margin: 0">Its history is deleted too.</p>
    <div class="btns"><LhButton autofocus @click="deleting = null">Cancel</LhButton><LhButton variant="danger" @click="remove">Remove</LhButton></div>
  </LhModal>
</template>

<style scoped>
.head, .top { display: flex; flex-wrap: wrap; align-items: flex-end; justify-content: space-between; gap: 12px; }
.top { align-items: flex-start; }
h2 { font-size: 16px; }
.form, .check { padding: 18px 20px; display: flex; flex-direction: column; gap: 14px; }
.form label { display: flex; flex-direction: column; gap: 6px; font-size: 13px; font-weight: 500; } .form small { font-weight: 400; }
.form .chk { flex-direction: row; align-items: center; gap: 9px; } .chk input { width: 17px; height: 17px; }
.two { display: grid; grid-template-columns: repeat(auto-fit, minmax(200px, 1fr)); gap: 14px; }
.btns { display: flex; flex-wrap: wrap; justify-content: flex-end; gap: 8px; }
.who { display: flex; align-items: flex-start; gap: 12px; min-width: 0; }
.where { margin-top: 3px; font-size: 12px; overflow-wrap: anywhere; }
.nums { display: flex; gap: 22px; } .nums div { display: flex; flex-direction: column; align-items: flex-end; } .nums span { font-size: 11px; }
.bars { display: flex; gap: 2px; height: 28px; } .bars span { flex: 1; min-width: 2px; border-radius: 2px; }
.foot { display: flex; flex-wrap: wrap; align-items: center; gap: 6px 18px; font-size: 13px; overflow-wrap: anywhere; } .foot .btns { margin-left: auto; }
</style>

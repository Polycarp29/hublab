import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import { api } from '@/api/client'
import type { Alert } from '@/api/types'

const SEEN = 'labhub.alerts.seen'

export const useAlertsStore = defineStore('alerts', () => {
  const list = ref<Alert[]>([])
  const seen = ref(0) // the newest one this person has looked at
  try { seen.value = Number(localStorage.getItem(SEEN)) || 0 } catch { /* storage unavailable */ }
  const fresh = ref<Alert[]>([]) // just arrived: to pop up
  const unread = computed(() => list.value.filter((a) => a.id > seen.value).length)
  const active = computed(() => list.value.filter((a) => !a.ended_at))

  let known: number | null = null
  async function refresh() {
    try {
      const l = await api.alerts()
      const newest = l[0]?.id ?? 0
      if (known !== null) {
        const add = l.filter((a) => a.id > known! && !a.ended_at)
        fresh.value = [...fresh.value, ...add].slice(-3)
        for (const a of add) popUp(a)
      }
      known = newest
      list.value = l
    } catch { /* the next try may work */ }
  }
  function markSeen() {
    seen.value = Math.max(seen.value, list.value[0]?.id ?? 0)
    try { localStorage.setItem(SEEN, String(seen.value)) } catch { /* ignore */ }
  }
  const dismiss = (id: number) => { fresh.value = fresh.value.filter((a) => a.id !== id) }

  // The computer's own notifications, for when labhub isn't in front.
  // Browsers only offer them over HTTPS (or on this very computer).
  const canPop = ref(typeof Notification !== 'undefined' && window.isSecureContext && Notification.permission === 'default')
  async function allowPop() {
    await Notification.requestPermission()
    canPop.value = false
  }
  function popUp(a: Alert) {
    if (typeof Notification === 'undefined' || Notification.permission !== 'granted' || document.visibilityState === 'visible') return
    try { new Notification('labhub', { body: a.text, tag: `labhub-${a.id}` }) } catch { /* not on this kind of device */ }
  }

  let timer: ReturnType<typeof setInterval> | null = null
  let users = 0
  function start(): () => void {
    users++
    if (!timer) {
      void refresh()
      timer = setInterval(refresh, 15000)
    }
    return () => {
      if (--users <= 0 && timer) { clearInterval(timer); timer = null; users = 0; known = null }
    }
  }
  return { list, seen, unread, active, fresh, canPop, start, markSeen, dismiss, allowPop }
})

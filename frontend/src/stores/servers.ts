import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import { api } from '@/api/client'
import { noteWindows } from '@/desk/skin'
import type { Metrics, Server } from '@/api/types'

const POLL_MS = 5000

export const useServersStore = defineStore('servers', () => {
  const list = ref<Server[]>([])
  const loading = ref(false)
  const error = ref<string | null>(null)
  const updatedAt = ref<number | null>(null)
  // Short client-side history of average CPU / memory for the overview sparklines.
  const cpuHistory = ref<number[]>([])
  const memHistory = ref<number[]>([])

  let timer: ReturnType<typeof setInterval> | null = null
  let subscribers = 0

  async function refresh() {
    loading.value = true
    try {
      list.value = await api.servers()
      noteWindows(list.value)
      error.value = null
      updatedAt.value = Date.now()
      const on = list.value.filter((s) => s.online)
      if (on.length) {
        const avg = (f: (s: Server) => number) => on.reduce((a, s) => a + f(s), 0) / on.length
        cpuHistory.value = [...cpuHistory.value, avg((s) => s.info.cpu)].slice(-30)
        const used = on.reduce((a, s) => a + s.info.mem_used, 0)
        const total = on.reduce((a, s) => a + s.info.mem_total, 0)
        memHistory.value = [...memHistory.value, total ? (used / total) * 100 : 0].slice(-30)
      }
    } catch (e) {
      error.value = e instanceof Error ? e.message : 'Could not load servers'
    } finally {
      loading.value = false
    }
  }

  /** Start polling; call the returned function to stop (ref-counted). */
  function startPolling(): () => void {
    subscribers++
    if (!timer) {
      void refresh()
      timer = setInterval(refresh, POLL_MS)
    }
    return () => {
      subscribers--
      if (subscribers <= 0 && timer) {
        clearInterval(timer)
        timer = null
        subscribers = 0
      }
    }
  }

  const byName = (name: string) => computed(() => list.value.find((s) => s.name === name) ?? null)
  const get = (name: string) => api.server(name)
  const metrics = (name: string): Promise<Metrics> => api.metrics(name)

  return { list, loading, error, updatedAt, cpuHistory, memHistory, refresh, startPolling, byName, get, metrics }
})

import { ref } from 'vue'
import type { Server } from '@/api/types'
import { embedded } from './embed'

// Windows computers get screens that look like Windows. Which ones they are is
// kept, so that a window looks right from the start.
const KEY = 'labhub.windows'

export const isWindows = (s: Server) => s.info.platform === 'windows' || /^Windows\b/.test(s.info.os)

function known(): string[] {
  try {
    const l: unknown = JSON.parse(localStorage.getItem(KEY) ?? '[]')
    return Array.isArray(l) ? l.filter((x) => typeof x === 'string') : []
  } catch { return [] }
}
const names = ref(known())

export function noteWindows(list: Server[]) {
  const now = list.filter(isWindows).map((s) => s.name)
  if (now.join() === names.value.join()) return
  names.value = now
  try { localStorage.setItem(KEY, JSON.stringify(now)) } catch { /* storage unavailable */ }
  apply()
}

export const isWindowsName = (name: string) => names.value.includes(name)

/** This page is in a window on a Windows computer's screen. */
export const winSkin = ref(false)
let about = ''
function apply() {
  winSkin.value = embedded && isWindowsName(about)
  document.documentElement.classList.toggle('win11', winSkin.value)
}
export function setSkin(name: string) {
  about = name
  apply()
}

/** A path as Windows writes it. */
export function windowsPath(p: string): string {
  return p === '/' ? 'This PC' : p.replace(/^\//, '').replace(/^([A-Za-z]:)$/, '$1/').replaceAll('/', '\\')
}

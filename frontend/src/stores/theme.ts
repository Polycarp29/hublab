import { defineStore } from 'pinia'
import { ref, watch } from 'vue'

export type Theme = 'light' | 'dark'
const KEY = 'labhub.theme.parrot' // a new key, so everyone starts with Parrot's own dark look

function initial(): Theme {
  try {
    const t = localStorage.getItem(KEY)
    if (t === 'light' || t === 'dark') return t
  } catch { /* storage unavailable */ }
  return 'dark'
}

export const useThemeStore = defineStore('theme', () => {
  const theme = ref<Theme>(initial())
  const apply = (t: Theme) => { const c = document.documentElement.classList; c.remove('th-dark', 'th-light'); c.add(`th-${t}`) }
  apply(theme.value)
  watch(theme, (t) => {
    apply(t)
    try { localStorage.setItem(KEY, t) } catch { /* ignore */ }
  })
  // Changed in another tab, or on the desktop around this window.
  window.addEventListener('storage', (e) => {
    if (e.key === KEY && (e.newValue === 'light' || e.newValue === 'dark')) theme.value = e.newValue
  })
  function toggle() { theme.value = theme.value === 'light' ? 'dark' : 'light' }
  return { theme, toggle }
})

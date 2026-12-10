// On the desktop (views/DeskView.vue) every window is a frame holding this
// same app. This is how the app inside a window talks to the desktop.

export const embedded = window.parent !== window

export type FrameMessage =
  | { labhub: 'title'; title: string; path: string }
  | { labhub: 'open'; path: string } // another app: wants a window of its own
  | { labhub: 'focus' }
  | { labhub: 'signedout' }

export function tell(msg: FrameMessage) {
  if (embedded) window.parent.postMessage(msg, location.origin)
}

// ---- desktop or plain pages ----

const KEY = 'labhub.home'

/** Room and a pointer for windows; phones get plain pages. */
export const roomy = () => window.matchMedia('(min-width: 1000px) and (min-height: 560px)').matches

export function wantsDesk(): boolean {
  if (embedded || !roomy()) return false
  try { return localStorage.getItem(KEY) !== 'pages' } catch { return true }
}

export function setHome(home: 'desk' | 'pages') {
  try { localStorage.setItem(KEY, home) } catch { /* storage unavailable */ }
}

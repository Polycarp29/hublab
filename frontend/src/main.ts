import { createApp } from 'vue'
import { createPinia } from 'pinia'

import '@fontsource/inter/400.css'
import '@fontsource/inter/500.css'
import '@fontsource/inter/600.css'
import '@fontsource/jetbrains-mono/400.css'
import '@fontsource/jetbrains-mono/500.css'
import '@fontsource/jetbrains-mono/700.css'
import '@xterm/xterm/css/xterm.css'
import './styles/tokens.css'
import './styles/base.css'
import './styles/win11.css'

import App from './App.vue'
import { embedded, tell } from './desk/embed'
import router from './router'
import { useThemeStore } from './stores/theme'

const app = createApp(App)
app.use(createPinia())
useThemeStore() // applies the saved theme class to <html>
app.use(router)
if (embedded) {
  // Clicks in here don't reach the desktop around us.
  document.addEventListener('pointerdown', () => tell({ labhub: 'focus' }), true)
}
app.mount('#app')

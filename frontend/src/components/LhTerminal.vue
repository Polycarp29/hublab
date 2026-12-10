<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { Terminal } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import { shellUrl } from '@/api/client'

const props = defineProps<{ server: string; active?: boolean }>()
const emit = defineEmits<{ status: [state: 'connecting' | 'open' | 'closed'] }>()

const el = ref<HTMLDivElement | null>(null)
let term: Terminal | null = null
let fit: FitAddon | null = null
let ws: WebSocket | null = null
let ro: ResizeObserver | null = null

function send(msg: object) {
  if (ws && ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify(msg))
}

function connect() {
  if (!term) return
  emit('status', 'connecting')
  ws = new WebSocket(shellUrl(props.server, term.cols, term.rows))
  ws.binaryType = 'arraybuffer'
  ws.onopen = () => emit('status', 'open')
  ws.onmessage = (e) => {
    if (e.data instanceof ArrayBuffer) term?.write(new Uint8Array(e.data))
    else term?.write(String(e.data))
  }
  ws.onclose = () => {
    emit('status', 'closed')
    term?.write('\r\n\x1b[90m[session closed]\x1b[0m\r\n')
  }
}

function refit() {
  if (!fit || !el.value || el.value.offsetParent === null) return
  try { fit.fit() } catch { /* not visible yet */ }
}

onMounted(() => {
  term = new Terminal({
    cursorBlink: true,
    fontFamily: "'JetBrains Mono', ui-monospace, monospace",
    fontSize: 14,
    scrollback: 5000,
    // Parrot OS's GreenOnBlack, with blue lightened: its own is unreadable on black.
    theme: {
      background: '#000000', foreground: '#18F018', cursor: '#FF0000', cursorAccent: '#FFFFFF', selectionBackground: '#1C5636',
      scrollbarSliderBackground: '#2ECC718C', scrollbarSliderHoverBackground: '#2ECC71', scrollbarSliderActiveBackground: '#2ECC71',
      black: '#000000', red: '#FA4B4B', green: '#18B218', yellow: '#B26818', blue: '#5C8DFF', magenta: '#E11EE1', cyan: '#18B2B2', white: '#B2B2B2',
      brightBlack: '#686868', brightRed: '#FF5454', brightGreen: '#54FF54', brightYellow: '#FFFF54', brightBlue: '#8CB0FF', brightMagenta: '#FF54FF', brightCyan: '#54FFFF', brightWhite: '#FFFFFF',
    },
  })
  fit = new FitAddon()
  term.loadAddon(fit)
  term.open(el.value!)
  refit()
  term.onData((d) => send({ t: 'data', d }))
  term.onResize(({ cols, rows }) => send({ t: 'resize', c: cols, r: rows }))
  ro = new ResizeObserver(() => refit())
  ro.observe(el.value!)
  connect()
  if (props.active !== false) term.focus()
})

watch(() => props.active, (a) => {
  if (a) requestAnimationFrame(() => { refit(); term?.focus() })
})

onBeforeUnmount(() => {
  ro?.disconnect()
  ws?.close()
  term?.dispose()
})

defineExpose({ reconnect: () => { ws?.close(); connect() } })
</script>

<template>
  <div ref="el" class="lh-term" role="application" :aria-label="`Terminal on ${server}`" />
</template>

<style scoped>
/* Fills its parent exactly; xterm scrolls its own output (scrollback below). */
.lh-term { width: 100%; height: 100%; min-height: 0; overflow: hidden; padding: 12px 14px; background: #000000; box-sizing: border-box; }
</style>

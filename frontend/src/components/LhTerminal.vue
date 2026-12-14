<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { Terminal } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'
import { winSkin } from '@/desk/skin'
import { shellUrl } from '@/api/client'

// With term, the terminal keeps running on the server when this goes away, and
// is picked up again after a lost connection.
const props = defineProps<{ server: string; active?: boolean; term?: string }>()
const emit = defineEmits<{ status: [state: 'connecting' | 'open' | 'closed'] }>()

const el = ref<HTMLDivElement | null>(null)
const lost = ref(false)
let term: Terminal | null = null
let fit: FitAddon | null = null
let ws: WebSocket | null = null
let ro: ResizeObserver | null = null
let again: ReturnType<typeof setTimeout> | null = null
let tries = 0
let gone = false

function send(msg: object) {
  if (ws && ws.readyState === WebSocket.OPEN) ws.send(JSON.stringify(msg))
}

const ENDED = 1000, TAKEN = 4002

function connect() {
  if (!term || gone) return
  emit('status', 'connecting')
  const mine = new WebSocket(shellUrl(props.server, term.cols, term.rows, props.term ?? ''))
  ws = mine
  let opened = false
  mine.binaryType = 'arraybuffer'
  mine.onopen = () => {
    opened = true
    emit('status', 'open')
    if (lost.value || tries) term?.reset() // the server shows everything again
    lost.value = false
    tries = 0
  }
  mine.onmessage = (e) => {
    if (e.data instanceof ArrayBuffer) term?.write(new Uint8Array(e.data))
    else term?.write(String(e.data))
  }
  mine.onclose = (e) => {
    if (gone || ws !== mine) return
    if (props.term && e.code !== ENDED && e.code !== TAKEN && (opened || lost.value || tries > 0)) {
      lost.value = true
      emit('status', 'connecting')
      again = setTimeout(connect, Math.min(10000, 1000 * 2 ** tries++))
      return
    }
    emit('status', 'closed')
    term?.write(`\r\n\x1b[90m[${e.code === TAKEN ? 'this terminal was opened somewhere else' : 'session closed'}]\x1b[0m\r\n`)
  }
}

/** Ends what is running, rather than leaving it. */
function kill() { send({ t: 'kill' }) }

function refit() {
  if (!fit || !el.value || el.value.offsetParent === null) return
  try { fit.fit() } catch { /* not visible yet */ }
}

onMounted(() => {
  term = new Terminal({
    cursorBlink: true,
    fontFamily: (winSkin.value ? "'Cascadia Mono', Consolas, " : '') + "'JetBrains Mono', ui-monospace, monospace",
    fontSize: 14,
    scrollback: 5000,
    // Parrot OS's GreenOnBlack, with blue lightened: its own is unreadable on black.
    theme: winSkin.value ? {
      background: '#0C0C0C', foreground: '#CCCCCC', cursor: '#FFFFFF', selectionBackground: '#264F78', scrollbarSliderBackground: '#66666699', scrollbarSliderHoverBackground: '#888888', scrollbarSliderActiveBackground: '#888888',
      black: '#0C0C0C', red: '#E74856', green: '#13A10E', yellow: '#C19C00', blue: '#3B78FF', magenta: '#B4009E', cyan: '#3A96DD', white: '#CCCCCC',
      brightBlack: '#767676', brightRed: '#E74856', brightGreen: '#16C60C', brightYellow: '#F9F1A5', brightBlue: '#3B78FF', brightMagenta: '#B4009E', brightCyan: '#61D6D6', brightWhite: '#F2F2F2',
    } : {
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
  gone = true
  if (again) clearTimeout(again)
  ro?.disconnect()
  ws?.close()
  term?.dispose()
})

defineExpose({ kill })
</script>

<template>
  <div class="wrap">
  <p v-if="lost" class="lost" role="status">The connection was lost. Your terminal is still running if the server is on; reconnecting…</p>
  <div ref="el" class="lh-term" role="application" :aria-label="`Terminal on ${server}`" />
  </div>
</template>

<style scoped>
.wrap { position: relative; width: 100%; height: 100%; min-height: 0; }
.lost { position: absolute; z-index: 1; top: 8px; left: 12px; right: 12px; margin: 0; padding: 8px 12px; border-radius: 6px; background: #FF8F2B; color: #1A1A1A; font-size: 13px; }
/* Fills its parent exactly; xterm scrolls its own output (scrollback below). */
.lh-term { width: 100%; height: 100%; min-height: 0; overflow: hidden; padding: 12px 14px; background: #000000; box-sizing: border-box; }
</style>

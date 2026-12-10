import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'
import { fileURLToPath, URL } from 'node:url'

export default defineConfig({
  plugins: [vue()],
  resolve: {
    alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) },
  },
  server: {
    port: 5173,
    proxy: {
      // REST and the terminal WebSocket both live under /api
      '/api': { target: process.env.LABHUB_API ?? 'http://127.0.0.1:8080', changeOrigin: false, ws: true },
      // agents enrolled through the dev URL connect here
      '/agent': { target: process.env.LABHUB_API ?? 'http://127.0.0.1:8080', changeOrigin: false, ws: true },
    },
  },
  build: {
    outDir: '../backend/internal/web/dist',
    emptyOutDir: true,
    assetsInlineLimit: 0, // the security policy blocks fonts inlined as data: URLs
  },
})

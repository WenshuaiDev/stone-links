import { fileURLToPath, URL } from 'node:url'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'
import { defineConfig } from 'vite'

export default defineConfig({
  resolve: { alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) } },
  plugins: [react(), tailwindcss()],
  build: {
    rollupOptions: {
      output: {
        manualChunks(id) {
          if (id.includes('/node_modules/@bufbuild/')) return 'protobuf'
          if (id.includes('/node_modules/@tanstack/')) return 'tanstack'
          if (/\/node_modules\/(react|react-dom|scheduler)\//.test(id)) return 'react'
        },
      },
    },
  },
  server: {
    host: '0.0.0.0',
    port: 5173,
    strictPort: true,
    proxy: {
      // Forward the original ProtoJSON byte stream, including the five
      // 256 KiB acquisition previews. The server enforces per-method limits.
      '/api': { target: 'http://server:8080', changeOrigin: false },
      '/readyz': 'http://server:8080',
      '/healthz': 'http://server:8080',
    },
  },
})

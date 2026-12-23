import { fileURLToPath, URL } from 'node:url'
import react from '@vitejs/plugin-react'
import tailwindcss from '@tailwindcss/vite'
import { defineConfig } from 'vite'

const entry = process.env.STONE_ENTRY || 'main'
if (!/^[a-z][a-z0-9_]*$/.test(entry)) throw new Error('入口名称无效')

export default defineConfig({
  resolve: { alias: { '@': fileURLToPath(new URL('./src', import.meta.url)) } },
  plugins: [react(), tailwindcss(), {
    name: 'assembly-entry',
    transformIndexHtml: {
      order: 'pre',
      handler: html => html.replace('/src/main.tsx', '/src/' + entry + '.tsx'),
    },
  }],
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
      '/api': 'http://server:8080',
      '/readyz': 'http://server:8080',
      '/healthz': 'http://server:8080',
    },
  },
})

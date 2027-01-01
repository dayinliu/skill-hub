import { fileURLToPath, URL } from 'node:url'
import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

// https://vite.dev/config/
export default defineConfig({
  plugins: [vue()],
  resolve: {
    alias: {
      '@': fileURLToPath(new URL('./src', import.meta.url))
    }
  },
  server: {
    port: 5173,
    proxy: {
      // e2e 用 SKILLHUB_API 注入专用后端端口，避免与本机 8080 常驻服务冲突
      '/api': { target: process.env.SKILLHUB_API ?? 'http://localhost:8080', changeOrigin: true },
      '/git': { target: process.env.SKILLHUB_API ?? 'http://localhost:8080', changeOrigin: true }
    }
  }
})

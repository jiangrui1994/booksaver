import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'

// 开发时把 API 代理到 Go 服务；构建产物直接写进 internal/web/dist，由 go:embed 打包。
export default defineConfig({
  plugins: [vue()],
  server: {
    port: 5173,
    proxy: {
      '/api': 'http://127.0.0.1:8080',
      '/healthz': 'http://127.0.0.1:8080'
    }
  },
  build: {
    outDir: '../internal/web/dist',
    emptyOutDir: true
  }
})

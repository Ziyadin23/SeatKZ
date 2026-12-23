import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'
import { msw } from 'msw/vite'
import { defineConfig } from 'vitest/config'
import { mockTelegramLogin } from './mock-telegram-login.ts'

export default defineConfig(({ mode }) => ({
  plugins: [
    react(),
    tailwindcss(),
    // Only the mock mode serves the service worker, so none of it reaches dist/.
    mode === 'mock' && [msw({ mode: 'worker-only' }), mockTelegramLogin()],
  ],
  server: {
    port: 5173,
    strictPort: true,
    // The Host header stays as the browser sent it, so the API's cross-origin
    // check sees one origin.
    proxy: { '/api': 'http://127.0.0.1:8090' },
  },
  test: {
    environment: 'jsdom',
    setupFiles: './src/test/setup.ts',
    // Deliberately not the product's zone: times must not depend on the machine's.
    env: { TZ: 'America/St_Johns' },
  },
}))

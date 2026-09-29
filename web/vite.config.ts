import { fileURLToPath, URL } from 'node:url'
import type { Plugin } from 'vite'
import type { ServerResponse } from 'node:http'

import { defineConfig } from 'vite'
import vue from '@vitejs/plugin-vue'
import vueDevTools from 'vite-plugin-vue-devtools'
import tailwindcss from '@tailwindcss/vite'

/**
 * e2eSSEServer backs /api/v1/ws with a real, long-lived SSE connection so
 * Playwright E2E tests can exercise the streaming UI (agent.thinking →
 * stream.delta → stream.end → room.message) over genuine HTTP streaming
 * instead of a mocked EventSource. Only active when CORPIT_E2E=1 (set by
 * playwright.config.ts's webServer); normal `vite dev` is untouched.
 *
 * Control plane (also gated behind CORPIT_E2E):
 *   POST /api/v1/__e2e/sse          body = SSEEvent[] → broadcast to clients
 *   GET  /api/v1/__e2e/sse/clients  → {count} of open SSE connections
 */
function e2eSSEServer(): Plugin {
  const clients = new Set<ServerResponse>()
  return {
    name: 'corpit-e2e-sse',
    apply: 'serve',
    configureServer(server) {
      server.middlewares.use((req, res, next) => {
        const path = (req.url ?? '').split('?')[0]
        if (path === '/api/v1/ws') {
          res.writeHead(200, {
            'Content-Type': 'text/event-stream',
            'Cache-Control': 'no-cache',
            Connection: 'keep-alive',
          })
          res.write('retry: 1000\n\n')
          clients.add(res)
          req.on('close', () => clients.delete(res))
          return
        }
        if (path === '/api/v1/__e2e/sse/clients' && req.method === 'GET') {
          res.writeHead(200, { 'Content-Type': 'application/json' })
          res.end(JSON.stringify({ count: clients.size }))
          return
        }
        if (path === '/api/v1/__e2e/sse') {
          let body = ''
          req.on('data', (chunk: Buffer) => (body += chunk))
          req.on('end', () => {
            const events: unknown[] = body ? JSON.parse(body) : []
            for (const evt of events) {
              const frame = `data: ${JSON.stringify(evt)}\n\n`
              for (const client of clients) client.write(frame)
            }
            res.writeHead(204)
            res.end()
          })
          return
        }
        next()
      })
    },
  }
}

// https://vite.dev/config/
export default defineConfig({
  plugins: [
    tailwindcss(),
    vue(),
    vueDevTools(),
    ...(process.env.CORPIT_E2E ? [e2eSSEServer()] : []),
  ],
  resolve: {
    alias: {
      '@': fileURLToPath(new URL('./src', import.meta.url))
    },
  },
})

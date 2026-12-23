import type { Plugin } from 'vite'

/**
 * The Telegram login link is a full page load, which the mock's service worker
 * does not see. The dev server answers it and sends the browser back.
 */
export function mockTelegramLogin(): Plugin {
  return {
    name: 'seatkz-mock-telegram-login',
    configureServer(server) {
      server.middlewares.use('/api/v1/auth/telegram/login', (request, response) => {
        const returnTo = new URL(request.url ?? '', 'http://mock').searchParams.get('returnTo')
        const back = new URL(returnTo?.startsWith('/') ? returnTo : '/', 'http://mock')
        back.searchParams.set('mock-login', 'telegram')
        response.writeHead(302, { Location: back.pathname + back.search + back.hash })
        response.end()
      })
    },
  }
}

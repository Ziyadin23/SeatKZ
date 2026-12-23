/* `npm run dev:mock`: the whole site with the API played by the page itself. */
import { setupWorker } from 'msw/browser'
import { MockBackend, type MockState } from './backend'
import { createHandlers } from './handlers'
import { ids, seed } from './seed'

// Kept for the tab, so that a reload doesn't lose what you did. Close it to start over.
const STORE = 'seatkz-mock-1'
/** Set this key in sessionStorage to stop the made-up crowd, e.g. for screenshots. */
const STILL = 'seatkz-mock-still'

function load(): MockState {
  const stored = sessionStorage.getItem(STORE)
  return stored ? (JSON.parse(stored) as MockState) : seed()
}

export async function startMockApi() {
  const backend = new MockBackend(load())
  const save = () => sessionStorage.setItem(STORE, JSON.stringify(backend.state))

  // Where the dev server sends the "Log in with Telegram" link back to.
  const url = new URL(window.location.href)
  if (url.searchParams.get('mock-login') === 'telegram') {
    backend.state.sessionUserId = ids.user(1)
    url.searchParams.delete('mock-login')
    history.replaceState(null, '', url)
    save()
  }

  const worker = setupWorker(...createHandlers(() => backend, { latency: 150, changed: save }))
  await worker.start({ onUnhandledFrame: 'bypass', quiet: true })

  if (!sessionStorage.getItem(STILL)) {
    setInterval(() => {
      if (document.hidden) return
      backend.simulate()
      save()
    }, 4000)
  }

  console.info('Mock API. Log in by the name "Aidana Serik" to see the organizer pages.')
}

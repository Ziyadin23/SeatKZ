import '@testing-library/jest-dom/vitest'
import { cleanup, configure } from '@testing-library/react'
import { setupServer } from 'msw/node'
import { afterAll, afterEach, beforeAll, vi } from 'vitest'

export const server = setupServer()

// The first page of a file can take more than the usual second on a busy computer. A wait ends as
// soon as there is something to see, so only a failing test gets slower.
configure({ asyncUtilTimeout: 4000 })

// jsdom has no layout, so it lacks these.
window.scrollTo = () => {}
Element.prototype.scrollIntoView ??= () => {}
HTMLDialogElement.prototype.showModal ??= function (this: HTMLDialogElement) {
  this.setAttribute('open', '')
}
HTMLDialogElement.prototype.close ??= function (this: HTMLDialogElement) {
  this.removeAttribute('open')
}

beforeAll(() => server.listen({ onUnhandledFrame: 'error' }))
afterEach(async () => {
  cleanup()
  // A visit by an organizer fetches pages ahead. Nothing may still be on its way after a test,
  // and requests that are answered meanwhile still need this test's server.
  await vi.dynamicImportSettled()
  server.resetHandlers()
  localStorage.clear()
  sessionStorage.clear()
  vi.useRealTimers()
  vi.restoreAllMocks()
})
afterAll(() => server.close())

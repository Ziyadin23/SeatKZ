import { QueryClientProvider } from '@tanstack/react-query'
import { act, render } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createMemoryRouter, RouterProvider } from 'react-router'
import { createQueryClient } from '../api/queries'
import { createRoutes } from '../app/routes'
import { MockBackend } from '../mocks/backend'
import { createHandlers } from '../mocks/handlers'
import { seed } from '../mocks/seed'
import { CameraError, ScannerContext, type CameraProblem, type Scanner } from '../pages/scan/camera'
import { server } from './setup'

/** Stands in for the camera: the test decides what it "sees". */
export function fakeScanner() {
  let report: ((code: string) => void) | undefined
  const camera = { running: false, problem: null as CameraProblem | null }
  const scanner: Scanner = {
    look: async (_video, onCode, signal) => {
      if (camera.problem) throw new CameraError(camera.problem)
      report = onCode
      camera.running = true
      signal.addEventListener('abort', () => (camera.running = false))
    },
    // Nothing to fetch: the camera is made up.
    prepare: () => {},
  }
  return {
    scanner,
    camera,
    show: (code: string) => act(async () => report!(code)),
  }
}

type Options = {
  /** Log in by name first; "Aidana Serik" organizes clubs. */
  as?: string
  prepare?: (backend: MockBackend) => void
  scanner?: ReturnType<typeof fakeScanner>
}

/** The whole site at `path`, against the in-memory API. */
export function openApp(path: string, { as, prepare, scanner = fakeScanner() }: Options = {}) {
  const backend = new MockBackend(seed())
  if (as) backend.devLogin(as)
  prepare?.(backend)
  server.use(...createHandlers(() => backend))
  const client = createQueryClient()
  const router = createMemoryRouter(createRoutes(client), { initialEntries: [path] })
  const user = userEvent.setup()
  render(
    <QueryClientProvider client={client}>
      <ScannerContext value={scanner.scanner}>
        <RouterProvider router={router} />
      </ScannerContext>
    </QueryClientProvider>,
  )
  return { backend, router, user, scanner }
}

/** Holds a fake server's answer until the test lets it go. */
export function gate() {
  let open!: () => void
  const opened = new Promise<void>((resolve) => (open = resolve))
  return { opened, open }
}

/** The requests made from now on, as "POST /events/…/check-ins". */
export function recordRequests() {
  const seen: { line: string; body: Promise<string> }[] = []
  server.events.on('request:start', ({ request }) => {
    const path = new URL(request.url).pathname.replace('/api/v1', '')
    seen.push({ line: `${request.method} ${path}`, body: request.clone().text() })
  })
  return seen
}

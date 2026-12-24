import { act, screen, waitFor, within } from '@testing-library/react'
import { http, HttpResponse } from 'msw'
import { afterEach, beforeEach, describe, expect, it, onTestFinished, vi } from 'vitest'
import type { MockBackend } from '../../mocks/backend'
import { DEMO_TICKET, ids } from '../../mocks/seed'
import { fakeScanner, gate, openApp, recordRequests } from '../../test/app'
import { server } from '../../test/setup'
import { cameraScanner } from './camera'

// The reader for a browser without one of its own, made up: the real one is half a megabyte.
const reader = vi.hoisted(() => ({ prepare: vi.fn(async () => {}), purge: vi.fn() }))
vi.mock('barcode-detector/ponyfill', () => ({
  prepareZXingModule: reader.prepare,
  purgeZXingModule: reader.purge,
  BarcodeDetector: class {
    detect = async () => []
  },
}))

const songs = ids.event(3) // 88 seated, none checked in
const moot = ids.event(9) // 22 seated, 14 in, 2 waiting
const checkInUrl = '*/api/v1/events/:eventId/check-ins'

const ticket = (backend: MockBackend, eventId: string, status: string, checkedIn = false) =>
  backend.state.registrations.find(
    (r) => r.eventId === eventId && r.status === status && Boolean(r.checkedInAt) === checkedIn,
  )!.ticketCode

async function openDoor(eventId = songs, prepare?: (backend: MockBackend) => void) {
  const vibrate = vi.fn()
  Object.defineProperty(navigator, 'vibrate', { value: vibrate, configurable: true })
  const app = openApp(`/organize/events/${eventId}/scan`, { as: 'Aidana Serik', prepare })
  await waitFor(() => expect(app.scanner.camera.running).toBe(true))
  await screen.findByText(/came$/)
  return { ...app, vibrate }
}

const answer = () => document.querySelector<HTMLElement>('[data-verdict]')
async function shows(kind: string, ...texts: (string | RegExp)[]) {
  await waitFor(() => expect(answer()).toHaveAttribute('data-verdict', kind))
  for (const text of texts) expect(answer()).toHaveTextContent(text)
}

/** A camera and a barcode reader that are made up, for the real scanner. */
function fakeCamera(getUserMedia: () => Promise<unknown>, codes: string[] = []) {
  Object.defineProperty(window, 'isSecureContext', { value: true, configurable: true })
  Object.defineProperty(navigator, 'mediaDevices', { value: { getUserMedia }, configurable: true })
  vi.stubGlobal(
    'BarcodeDetector',
    class {
      static getSupportedFormats = async () => ['qr_code']
      detect = async () => codes.map((rawValue) => ({ rawValue }))
    },
  )
}

async function startCamera(codes?: string[], { ownReader = true } = {}) {
  const track = Object.assign(new EventTarget(), { readyState: 'live', stop: vi.fn() })
  const stream = { getTracks: () => [track], getVideoTracks: () => [track] }
  fakeCamera(async () => stream, codes)
  if (!ownReader) vi.stubGlobal('BarcodeDetector', undefined)
  const video = document.createElement('video')
  video.play = async () => {}
  Object.defineProperty(video, 'readyState', { value: HTMLMediaElement.HAVE_ENOUGH_DATA })
  const onCodes = vi.fn()
  const onStopped = vi.fn()
  const leaving = new AbortController()
  // Otherwise it goes on looking after the test, and even after the page is gone.
  onTestFinished(() => leaving.abort())
  const started = cameraScanner.look(video, onCodes, leaving.signal, onStopped)
  return { started, video, track, onCodes, onStopped }
}

const YES = 80
const NO = [200, 100, 200]

describe('what the door says', () => {
  it('seat confirmed, with the name, the count and a yes buzz', async () => {
    const { scanner, vibrate } = await openDoor()
    expect(screen.getByText('0 of 88 came')).toBeInTheDocument()

    await scanner.show(DEMO_TICKET)
    await shows('in', 'Aidana Serik', 'Seat confirmed. Let them in.')
    expect(answer()).toHaveClass('bg-go')
    expect(vibrate).toHaveBeenLastCalledWith(YES)
    expect(screen.getByText('1 of 88 came')).toBeInTheDocument()
    // Announced for a screen reader.
    expect(document.querySelector('[aria-live="assertive"]')).toHaveTextContent(
      'Aidana Serik. Seat confirmed. Let them in.',
    )
  })

  it('already checked in, with the time', async () => {
    const { scanner, vibrate } = await openDoor(songs, (backend) => {
      backend.state.registrations.find((r) => r.ticketCode === DEMO_TICKET)!.checkedInAt =
        '2026-12-24T13:04:00Z'
    })
    await scanner.show(DEMO_TICKET)
    await shows('already', 'Aidana Serik', 'Already checked in at 18:04.')
    expect(answer()).toHaveClass('bg-already')
    expect(vibrate).toHaveBeenLastCalledWith(NO)
  })

  it('on the waitlist', async () => {
    const { scanner, backend, vibrate } = await openDoor(moot)
    await scanner.show(ticket(backend, moot, 'waitlisted'))
    await shows('waitlist', 'On the waitlist', 'Ask them to wait.')
    expect(answer()).toHaveClass('bg-stop')
    expect(vibrate).toHaveBeenLastCalledWith(NO)
  })

  it('seat was given up', async () => {
    const { scanner, backend } = await openDoor()
    backend.state.registrations.find((r) => r.ticketCode === DEMO_TICKET)!.status = 'cancelled'
    await scanner.show(DEMO_TICKET)
    await shows('gave_up', 'Seat was given up')
  })

  it('ticket for another event', async () => {
    const { scanner, backend } = await openDoor()
    await scanner.show(ticket(backend, moot, 'confirmed'))
    await shows('other_event', 'Another event')
  })

  it('not a SeatKZ ticket', async () => {
    const { scanner } = await openDoor()
    const requests = recordRequests()
    await scanner.show('WIFI:S:campus;P:secret;;')
    await shows('unknown', 'Not a SeatKZ ticket')
    expect(requests.filter((r) => r.line.startsWith('POST'))).toHaveLength(0)

    await act(async () => within(answer()!).getByRole('button', { name: 'Scan next' }).click())
    await scanner.show('00000000-0000-4000-8000-000000000000')
    await shows('unknown', 'Not a SeatKZ ticket')
  })

  it('event called off', async () => {
    const { scanner, backend } = await openDoor()
    backend.state.events.find((e) => e.id === songs)!.cancelled = true
    await scanner.show(DEMO_TICKET)
    await shows('called_off', 'Nobody can be checked in.')
  })

  it('no connection, then the answer once it is back', async () => {
    const { scanner, user, vibrate } = await openDoor()
    server.use(http.post(checkInUrl, () => HttpResponse.error(), { once: true }))
    await scanner.show(DEMO_TICKET)
    // Only the answer may be missing, so no claim either way.
    await shows('offline', 'No connection', 'We don’t know if the check-in got through.')
    expect(vibrate).toHaveBeenLastCalledWith(NO)

    await user.click(screen.getByRole('button', { name: 'Try again' }))
    await shows('in', 'Aidana Serik')
  })
})

it('asks once for a code held in front of the camera', async () => {
  const { scanner } = await openDoor()
  const requests = recordRequests()
  for (let i = 0; i < 8; i++) await scanner.show(DEMO_TICKET)
  await shows('in')
  for (let i = 0; i < 8; i++) await scanner.show(DEMO_TICKET)
  expect(requests.filter((r) => r.line.startsWith('POST'))).toHaveLength(1)
})

it('puts the controls under an answer out of reach', async () => {
  const { user, scanner } = await openDoor()
  const find = screen.getByRole('button', { name: 'Find by name' })
  expect(find.closest('[inert]')).toBeNull()

  await scanner.show(DEMO_TICKET)
  await shows('in')
  expect(find.closest('[inert]')).not.toBeNull()
  expect(screen.getByRole('link', { name: 'Close' }).closest('[inert]')).not.toBeNull()
  expect(screen.getByRole('button', { name: 'Scan next' }).closest('[inert]')).toBeNull()

  await user.click(screen.getByRole('button', { name: 'Scan next' }))
  expect(find.closest('[inert]')).toBeNull()
})

it('finds a person by name when their phone is dead', async () => {
  const { user, scanner } = await openDoor()
  await user.click(screen.getByRole('button', { name: 'Find by name' }))
  const list = screen.getByRole('dialog', { name: 'Find by name' })

  // The camera is still on, but what it reads must not interrupt.
  await scanner.show(DEMO_TICKET)
  expect(answer()).toBeNull()

  await user.type(within(list).getByRole('searchbox'), 'aidana')
  await user.click(within(list).getByRole('button', { name: 'Check in Aidana Serik' }))
  await shows('in', 'Aidana Serik')
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
})

it('does not open the list while a ticket is being checked', async () => {
  const { user, scanner } = await openDoor()
  const slow = gate()
  // Holds the request back, and then lets the made-up server answer it.
  server.use(http.post(checkInUrl, () => slow.opened.then(() => undefined), { once: true }))
  await scanner.show(DEMO_TICKET)
  const find = screen.getByRole('button', { name: 'Find by name' })

  // The answer would arrive behind the list, and a pick from it would be thrown away.
  await user.click(find)
  expect(find).toHaveAttribute('aria-disabled', 'true')
  expect(screen.queryByRole('dialog')).not.toBeInTheDocument()

  slow.open()
  await shows('in', 'Aidana Serik')
  await user.click(screen.getByRole('button', { name: 'Scan next' }))
  await user.click(find)
  expect(screen.getByRole('dialog', { name: 'Find by name' })).toBeInTheDocument()
})

it('selects the name typed before, so that the next one replaces it', async () => {
  const { user } = await openDoor()
  await user.click(screen.getByRole('button', { name: 'Find by name' }))
  const field = screen.getByRole<HTMLInputElement>('searchbox')
  await user.type(field, 'aidana')
  act(() => field.blur())
  act(() => field.focus())

  expect([field.selectionStart, field.selectionEnd]).toEqual([0, 'aidana'.length])
})

it('says what to try when nobody by that name is in the list', async () => {
  const { user } = await openDoor()
  await user.click(screen.getByRole('button', { name: 'Find by name' }))
  await user.type(screen.getByRole('searchbox'), 'no such person')
  expect(screen.getByRole('dialog')).toHaveTextContent(
    'Nobody with that name. Check the spelling, or type only part of the name.',
  )
})

describe('the camera', () => {
  afterEach(() => void vi.unstubAllGlobals())

  it('is switched off when the page is left', async () => {
    const { user, scanner, router } = await openDoor()
    await user.click(screen.getByRole('link', { name: 'Close' }))
    await waitFor(() => expect(scanner.camera.running).toBe(false))
    expect(router.state.location.pathname).toBe(`/organize/events/${songs}`)
  })

  it.each([
    ['insecure', 'The camera needs a secure address'],
    ['denied', 'Camera access is blocked'],
    ['missing', 'No camera found'],
    ['failed', 'The camera didn’t start'],
    ['decoder', 'The scanner didn’t load'],
  ] as const)('explains the problem: %s', async (problem, title) => {
    const scanner = fakeScanner()
    scanner.camera.problem = problem
    openApp(`/organize/events/${songs}/scan`, { as: 'Aidana Serik', scanner })
    expect(await screen.findByRole('alert')).toHaveTextContent(title)
    expect(screen.getByRole('button', { name: 'Find by name' })).toBeInTheDocument()
  })

  it('starts after "Try again"', async () => {
    const scanner = fakeScanner()
    scanner.camera.problem = 'denied'
    const { user } = openApp(`/organize/events/${songs}/scan`, { as: 'Aidana Serik', scanner })
    await screen.findByRole('alert')
    scanner.camera.problem = null
    await user.click(screen.getByRole('button', { name: 'Try again' }))
    await waitFor(() => expect(scanner.camera.running).toBe(true))
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })

  it('stops a stream that arrives after the page was left', async () => {
    const stop = vi.fn()
    const permission = gate()
    fakeCamera(() => permission.opened.then(() => ({ getTracks: () => [{ stop }] })))
    const leaving = new AbortController()
    const started = cameraScanner.look(
      document.createElement('video'),
      vi.fn(),
      leaving.signal,
      vi.fn(),
    )
    leaving.abort()
    permission.open()
    await started
    expect(stop).toHaveBeenCalled()
  })

  it.each([
    ['NotAllowedError', 'denied'],
    ['NotFoundError', 'missing'],
    ['NotReadableError', 'failed'],
  ])('names a %s', async (name, problem) => {
    fakeCamera(() => Promise.reject(Object.assign(new Error(), { name })))
    const started = cameraScanner.look(
      document.createElement('video'),
      vi.fn(),
      new AbortController().signal,
      vi.fn(),
    )
    await expect(started).rejects.toMatchObject({ problem })
  })

  it('hands over all the codes of one picture together', async () => {
    const { started, onCodes } = await startCamera(['one', 'two'])
    await started
    await waitFor(() => expect(onCodes).toHaveBeenCalledWith('one', 'two'))
  })

  it('says so when something else takes it', async () => {
    const { started, video, track, onStopped } = await startCamera()
    await started
    track.readyState = 'ended'
    track.dispatchEvent(new Event('ended'))
    expect(onStopped).toHaveBeenCalledOnce()
    expect(video.srcObject).toBeNull()
  })

  it('says so when it is gone before it started looking', async () => {
    const { started, video, track } = await startCamera()
    video.play = async () => void (track.readyState = 'ended')
    await expect(started).rejects.toMatchObject({ problem: 'stopped' })
  })

  it('offers to start again after it was lost in the middle of a shift', async () => {
    const scanner = fakeScanner()
    const { look } = scanner.scanner
    let lose!: () => void
    scanner.scanner.look = (video, onCodes, signal, onStopped) => {
      lose = onStopped
      return look(video, onCodes, signal, onStopped)
    }
    const { user } = openApp(`/organize/events/${songs}/scan`, { as: 'Aidana Serik', scanner })
    await waitFor(() => expect(scanner.camera.running).toBe(true))

    await act(async () => lose())
    expect(screen.getByRole('alert')).toHaveTextContent('The camera stopped')
    await user.click(screen.getByRole('button', { name: 'Try again' }))
    await waitFor(() => expect(scanner.camera.running).toBe(true))
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })

  it('needs a secure page', async () => {
    Object.defineProperty(window, 'isSecureContext', { value: false, configurable: true })
    const started = cameraScanner.look(
      document.createElement('video'),
      vi.fn(),
      new AbortController().signal,
      vi.fn(),
    )
    await expect(started).rejects.toMatchObject({ problem: 'insecure' })
  })
})

/** jsdom can't keep a screen on. */
function fakeWakeLock(granted: Promise<unknown> = Promise.resolve()) {
  const release = vi.fn(async () => {})
  const request = vi.fn(() => granted.then(() => ({ release })))
  Object.defineProperty(navigator, 'wakeLock', { value: { request }, configurable: true })
  onTestFinished(() => {
    delete (navigator as { wakeLock?: unknown }).wakeLock
  })
  return { request, release }
}

function hideTab(hidden: boolean) {
  Object.defineProperty(document, 'hidden', { value: hidden, configurable: true })
  onTestFinished(() => {
    delete (document as { hidden?: boolean }).hidden
  })
  document.dispatchEvent(new Event('visibilitychange'))
}

const close = () => screen.getByRole('link', { name: 'Close' })

describe('the screen', () => {
  it('is kept on while the door is open, and let go on leaving', async () => {
    const { request, release } = fakeWakeLock()
    const { user } = await openDoor()
    expect(request).toHaveBeenCalledExactlyOnceWith('screen')
    expect(release).not.toHaveBeenCalled()

    await user.click(close())
    await waitFor(() => expect(release).toHaveBeenCalledOnce())
  })

  it('is asked for again on coming back to the tab', async () => {
    const { request } = fakeWakeLock()
    await openDoor()
    hideTab(true)
    expect(request).toHaveBeenCalledTimes(1)
    hideTab(false)
    expect(request).toHaveBeenCalledTimes(2)
  })

  it('is let go when the browser grants it only after the door was left', async () => {
    const browser = gate()
    const { release } = fakeWakeLock(browser.opened)
    const { user, scanner } = await openDoor()
    await user.click(close())
    // The camera stops in the same sweep that leaves the screen alone.
    await waitFor(() => expect(scanner.camera.running).toBe(false))
    expect(release).not.toHaveBeenCalled()

    browser.open()
    await waitFor(() => expect(release).toHaveBeenCalledOnce())
  })

  it('leaves the door working when the browser refuses', async () => {
    const refusal = Promise.reject(new DOMException('Low battery', 'NotAllowedError'))
    refusal.catch(() => {})
    const { request } = fakeWakeLock(refusal)
    const { scanner } = await openDoor()
    expect(request).toHaveBeenCalled()
    await scanner.show(DEMO_TICKET)
    await shows('in', 'Aidana Serik')
  })
})

/** The made-up scanner, noting when it is asked to get ready. */
function watchedScanner() {
  const scanner = fakeScanner()
  const prepare = vi.fn()
  scanner.scanner.prepare = prepare
  return { scanner, prepare }
}

/** A browser with a barcode reader of its own. Returns the question it is asked. */
function builtInReader() {
  const formats = vi.fn(async () => ['qr_code'])
  vi.stubGlobal(
    'BarcodeDetector',
    Object.assign(function () {}, { getSupportedFormats: formats }),
  )
  return formats
}

describe('getting the door ready', () => {
  beforeEach(() => void reader.prepare.mockClear())
  afterEach(() => void vi.unstubAllGlobals())

  it.each([
    ['the clubs page', '/organize'],
    ['the attendance page', `/organize/events/${songs}`],
    ['an event’s page', `/events/${songs}`],
  ])('starts as soon as %s shows the way there', async (_, path) => {
    const { scanner, prepare } = watchedScanner()
    openApp(path, { as: 'Aidana Serik', scanner })
    await screen.findAllByRole('link', { name: 'Scan at the door' })
    await waitFor(() => expect(prepare).toHaveBeenCalled())
    expect(scanner.camera.running).toBe(false)
  })

  it('shows a student no door, and gets none ready, while the people are loading', async () => {
    const people = gate()
    const { scanner, prepare } = watchedScanner()
    openApp(`/organize/events/${songs}`, { as: 'Some Student', scanner })
    server.use(
      http.get('*/api/v1/events/:eventId/attendees', async () => void (await people.opened)),
    )
    // The event is public and arrives first: the tab is already named after it.
    await waitFor(() => expect(document.title).toContain('Attendance, '))
    expect(screen.getByText('Loading attendance')).toBeInTheDocument()
    expect(screen.queryByRole('heading', { level: 1 })).not.toBeInTheDocument()
    expect(screen.queryByRole('link', { name: 'Scan at the door' })).not.toBeInTheDocument()
    expect(prepare).not.toHaveBeenCalled()
    people.open()
    await screen.findByRole('heading', { name: 'Only this club’s organizers can see this' })
  })

  it('fetches the reader once, and again after a try that failed', async () => {
    // The first try is the one ahead of time, on a bad network.
    reader.prepare.mockRejectedValueOnce(new Error('offline'))
    cameraScanner.prepare()
    await waitFor(() => expect(reader.purge).toHaveBeenCalled())

    for (const opening of [1, 2]) {
      const { started } = await startCamera([], { ownReader: false })
      await started
      expect(reader.prepare, `opening ${opening}`).toHaveBeenCalledTimes(2)
    }
    await vi.dynamicImportSettled()
  })

  it('fetches no reader where the browser has its own', async () => {
    builtInReader()
    cameraScanner.prepare()
    await vi.dynamicImportSettled()
    expect(reader.prepare).not.toHaveBeenCalled()
  })

  it('asks once, however many links ask together', async () => {
    const asked = builtInReader()
    cameraScanner.prepare()
    cameraScanner.prepare()
    await vi.dynamicImportSettled()
    expect(asked).toHaveBeenCalledOnce()
  })
})

it('keeps people out who do not organize the club', async () => {
  const scanner = fakeScanner()
  openApp(`/organize/events/${songs}/scan`, { as: 'Some Student', scanner })
  expect(
    await screen.findByRole('heading', { name: 'Only this club’s organizers can check people in' }),
  ).toBeInTheDocument()
  expect(scanner.camera.running).toBe(false)
})

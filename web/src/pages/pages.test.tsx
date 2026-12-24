import { focusManager } from '@tanstack/react-query'
import { act, screen, waitFor, within } from '@testing-library/react'
import { http } from 'msw'
import { matchRoutes } from 'react-router'
import { describe, expect, it, onTestFinished, vi } from 'vitest'
import { createQueryClient } from '../api/queries'
import { createRoutes } from '../app/routes'
import { errorResponse } from '../mocks/handlers'
import { ids } from '../mocks/seed'
import { gate, openApp, recordRequests } from '../test/app'
import { server } from '../test/setup'

it('tells a first-time visitor what this is, and nobody else', async () => {
  openApp('/')
  expect(await screen.findByText(/University clubs publish their events here/)).toBeInTheDocument()
})

it('draws the list once it knows who is looking, so that nothing pushes it down', async () => {
  const listAnswered = new Promise<void>((resolve) =>
    server.events.on('response:mocked', ({ request }) => {
      if (request.url.endsWith('/events')) resolve()
    }),
  )
  openApp('/')
  const answer = gate()
  server.use(http.get('*/api/v1/me', async () => void (await answer.opened)))
  await listAnswered
  // Time for the page to draw it, if it were going to.
  await act(() => new Promise((resolve) => setTimeout(resolve, 50)))
  expect(screen.queryByRole('link', { name: /seats? taken/ })).not.toBeInTheDocument()

  answer.open()
  expect(await screen.findAllByRole('link', { name: /seats? taken/ })).toHaveLength(7)
  expect(screen.getByText(/University clubs publish their events here/)).toBeInTheDocument()
})

it('shows the list even when it can’t learn who is looking', async () => {
  openApp('/')
  server.use(http.get('*/api/v1/me', () => errorResponse(400, 'broken')))
  expect(await screen.findAllByRole('link', { name: /seats? taken/ })).toHaveLength(7)
})

it('says what the site is before saying there is nothing on it', async () => {
  openApp('/', { prepare: (backend) => void (backend.state.events = []) })
  const nothing = await screen.findByText('No events are coming up')
  const introduction = await screen.findByText(/University clubs publish their events here/)
  expect(introduction.compareDocumentPosition(nothing)).toBe(Node.DOCUMENT_POSITION_FOLLOWING)
})

it('leaves the introduction out once logged in', async () => {
  openApp('/', { as: 'Aidana Serik' })
  await screen.findByRole('link', { name: 'My tickets' })
  await screen.findAllByRole('link', { name: /seats? taken/ })
  expect(screen.queryByText(/University clubs publish/)).not.toBeInTheDocument()
})

it('lists upcoming events by day, without started or called off ones', async () => {
  openApp('/')
  const links = await screen.findAllByRole('link', { name: /seats? taken/ })
  expect(links).toHaveLength(7)
  expect(screen.queryByText('Moot court rehearsal')).not.toBeInTheDocument()
  expect(screen.queryByText('Reading in the park')).not.toBeInTheDocument()
  expect(screen.getAllByRole('heading', { level: 2 }).length).toBeGreaterThan(2)
  expect(links[1]).toHaveAccessibleName(/30 of 30 seats taken, none left, 7 in line/)
  expect(document.title).toBe('Upcoming events | SeatKZ')
})

it('calls a day "Today" once midnight has passed in an open tab', async () => {
  // 23:59 in Almaty.
  vi.useFakeTimers({ shouldAdvanceTime: true, now: new Date('2031-03-14T18:59:00Z') })
  openApp('/', {
    prepare: (backend) =>
      void (backend.state.events = [
        { ...backend.state.events[0]!, startsAt: '2031-03-15T13:00:00Z' },
      ]),
  })
  const day = await screen.findByRole('heading', { level: 2 })
  expect(day).toHaveTextContent('Tomorrow')

  await act(() => vi.advanceTimersByTimeAsync(2 * 60_000))

  await waitFor(() => expect(day).toHaveTextContent('Today'))
})

it('says so when later events don’t arrive', async () => {
  const { user, backend } = openApp('/')
  server.use(
    http.get('*/api/v1/events', ({ request }) =>
      new URL(request.url).searchParams.has('cursor')
        ? errorResponse(500, 'internal', 'Something broke on our side.')
        : Response.json({ items: backend.listEvents(null).items, nextCursor: '50' }),
    ),
  )
  await user.click(await screen.findByRole('button', { name: 'Show later events' }))

  expect(await screen.findByRole('alert', {}, { timeout: 3000 })).toHaveTextContent(
    'Something broke on our side.',
  )
})

/** Holds back every page after the first, four events to a page, until the test says. */
function inPagesOfFour(backend: ReturnType<typeof openApp>['backend']) {
  const later = gate()
  server.use(
    http.get('*/api/v1/events', async ({ request }) => {
      const cursor = new URL(request.url).searchParams.get('cursor')
      if (cursor) await later.opened
      return Response.json(backend.listEvents(cursor, 4))
    }),
  )
  return later
}

const laterButton = () => screen.findByRole('button', { name: 'Show later events' })
const listed = () => screen.getAllByRole('link', { name: /seats? taken/ })

it('keeps the words on the button while later events come, and says so aloud', async () => {
  const { user, backend } = openApp('/')
  const later = inPagesOfFour(backend)
  const more = await laterButton()
  const requests = recordRequests()
  await user.click(more)
  await user.click(more)

  expect(more).toHaveTextContent('Show later events')
  expect(more).toHaveAttribute('aria-disabled', 'true')
  expect(screen.getByText('Loading later events')).toHaveRole('status')
  later.open()
  await waitFor(() => expect(listed()).toHaveLength(7))
  expect(screen.queryByText('Loading later events')).not.toBeInTheDocument()
  expect(requests.filter((r) => r.line === 'GET /events')).toHaveLength(1)
})

it('gives the focus to the first event that came when the button goes', async () => {
  const { user, backend } = openApp('/')
  inPagesOfFour(backend).open()
  const more = await laterButton()
  act(() => more.focus())
  await user.keyboard('{Enter}')

  await waitFor(() => expect(more).not.toBeInTheDocument())
  await waitFor(() => expect(listed()[4]).toHaveFocus())
})

it('leaves the focus alone when it has moved on from the button', async () => {
  const { user, backend } = openApp('/')
  const later = inPagesOfFour(backend)
  const more = await laterButton()
  await user.click(more)
  const first = listed()[0]!
  act(() => first.focus())
  later.open()

  await waitFor(() => expect(more).not.toBeInTheDocument())
  expect(first).toHaveFocus()
})

it('says on the list where one stands in line', async () => {
  openApp('/', { as: 'Aidana Serik' })
  expect(await screen.findByRole('link', { name: /You’re 3rd in line\.$/ })).toBeInTheDocument()
})

it('shows a QR code for a seat and the place in line for a wait, past events below', async () => {
  openApp('/tickets', { as: 'Aidana Serik' })
  expect(await screen.findByRole('img', { name: /^QR code for Қысқы/ })).toBeInTheDocument()
  expect(screen.getByText('You’re 3rd in line')).toBeInTheDocument()
  expect(screen.getAllByRole('img', { name: /QR code/ })).toHaveLength(1)
  const past = screen.getByRole('heading', { name: 'Past events' }).closest('section')!
  expect(within(past).getByText('You came')).toBeInTheDocument()
  expect(within(past).getByText('You weren’t checked in')).toBeInTheDocument()
})

it('opens the ticket of the event it was asked from, not the one on top', async () => {
  const scrolled = vi.spyOn(Element.prototype, 'scrollIntoView')
  const { user, router } = openApp(`/events/${ids.event(3)}`, {
    as: 'Aidana Serik',
    // Starts earlier the same day, so its ticket comes first.
    prepare: (backend) => void backend.register(ids.event(1)),
  })
  await user.click(await screen.findByRole('link', { name: 'Show my QR code' }))

  const code = await screen.findByRole('img', { name: /^QR code for Қысқы/ })
  const ticket = code.closest('li')!
  expect(screen.getAllByRole('img', { name: /QR code/ })[0]).not.toBe(code)
  await waitFor(() => expect(ticket).toHaveFocus())
  expect(scrolled.mock.contexts).toContain(ticket)
  expect(router.state.location.hash).toBe(`#${ticket.id}`)
})

/** Resolves once the server has answered a request for the tickets. */
function ticketsAnswered() {
  return new Promise<void>((resolve) => {
    server.events.on('response:mocked', ({ request }) => {
      if (request.url.endsWith('/me/registrations')) resolve()
    })
  })
}

const noSignal = () =>
  server.use(
    http.get('*/api/v1/me/registrations', () => errorResponse(400, 'unknown', 'No signal.')),
  )

it('has the ticket ready before it is asked for', async () => {
  const answered = ticketsAnswered()
  const { user } = openApp(`/events/${ids.event(3)}`, { as: 'Aidana Serik' })
  await answered
  noSignal()
  await user.click(await screen.findByRole('link', { name: 'Show my QR code' }))

  expect(await screen.findByRole('img', { name: /^QR code for Қысқы/ })).toBeInTheDocument()
})

it('adds a seat just taken to the tickets it already had', async () => {
  const { user, router } = openApp('/tickets', { as: 'Aidana Serik' })
  await screen.findByRole('img', { name: /^QR code for Қысқы/ })
  await act(() => router.navigate(`/events/${ids.event(1)}`))
  const answered = ticketsAnswered()
  await user.click(await screen.findByRole('button', { name: 'Register' }))
  await answered
  noSignal()
  await user.click(screen.getByRole('link', { name: 'Show my QR code' }))

  expect(await screen.findByRole('img', { name: /^QR code for Debate/ })).toBeInTheDocument()
})

it('drops the fetched ticket when the seat is given up, even with no signal after', async () => {
  const answered = ticketsAnswered()
  const { user, router } = openApp(`/events/${ids.event(3)}`, { as: 'Aidana Serik' })
  await answered
  noSignal()
  await user.click(await screen.findByRole('button', { name: 'Give up my seat' }))
  await user.click(
    within(screen.getByRole('dialog')).getByRole('button', { name: 'Give up my seat' }),
  )
  await screen.findByText('You’re not registered any more.')
  await act(() => router.navigate('/tickets'))

  expect(await screen.findByText('You’re 3rd in line')).toBeInTheDocument()
  expect(screen.queryByRole('img', { name: /QR code/ })).not.toBeInTheDocument()
})

it('keeps the ticket up after the start, while people are still arriving', async () => {
  openApp('/tickets', {
    as: 'Aidana Serik',
    prepare: (backend) => {
      backend.register(ids.event(1))
      backend.state.events.find((e) => e.id === ids.event(3))!.startsAt = new Date(
        Date.now() - 20 * 60_000,
      ).toISOString()
    },
  })
  const codes = await screen.findAllByRole('img', { name: /^QR code for/ })
  // The one being let in now is on top, ahead of tomorrow's.
  expect(codes[0]).toHaveAccessibleName(/Қысқы/)
})

it('changes the name organizers see', async () => {
  const { user } = openApp('/tickets', { as: 'Aidana Serik' })
  await user.click(await screen.findByRole('button', { name: 'Change name' }))
  const input = screen.getByLabelText('Name organizers see')
  await user.clear(input)
  await user.type(input, 'Айдана Серік')
  await user.click(screen.getByRole('button', { name: 'Save name' }))
  await waitFor(() =>
    expect(screen.getByText(/Organizers see you as/)).toHaveTextContent('Айдана Серік'),
  )
  // The form is gone; a keyboard user must not be dropped at the top of the page.
  expect(screen.getByRole('button', { name: 'Change name' })).toHaveFocus()
})

it.each([
  [
    'the tickets page',
    '/tickets',
    'Aidana Serik',
    'Change name',
    'Name organizers see',
    'Save name',
  ],
  ['the login', '/login', undefined, undefined, 'Name', 'Log in by name'],
])('keeps all of a pasted name on %s, and says when it is too long', async (...args) => {
  const [, path, as, open, label, submit] = args
  const { user } = openApp(path, { as })
  if (open) await user.click(await screen.findByRole('button', { name: open }))
  const name = await screen.findByLabelText(label!)
  await user.clear(name)
  await user.paste('a'.repeat(101))
  await user.click(screen.getByRole('button', { name: submit }))

  await waitFor(() => expect(name).toHaveAttribute('aria-invalid', 'true'))
  expect(name).toHaveValue('a'.repeat(101))
  expect(name).toHaveAccessibleDescription(/Use between 1 and 100 characters\./)
})

it('asks to log in again when the session ends with the page open', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true })
  const { backend } = openApp('/tickets', { as: 'Aidana Serik' })
  await screen.findAllByRole('img', { name: /QR code/ })
  backend.logout()
  await act(() => vi.advanceTimersByTimeAsync(16_000))

  expect(
    await screen.findByRole('heading', { name: 'Log in to see your tickets' }),
  ).toBeInTheDocument()
})

// A page that is downloaded later can't be opened without a connection, only reloaded, and
// then the whole site is gone.
it.each(['/', '/events/x', '/tickets', '/login'])(
  'has what a student opens at %s in the first download',
  (path) => {
    const routes = createRoutes(createQueryClient())
    expect(matchRoutes(routes, path)!.at(-1)!.route.lazy).toBeUndefined()
  },
)

const copy = () => screen.findByRole('button', { name: 'Copy the link' })

describe('passing an event on', () => {
  const id = ids.event(1)
  const address = `${window.location.origin}/events/${id}`

  it('copies its address alone, and says so until the focus moves on', async () => {
    const { user } = openApp(`/events/${id}?from=chat#seats`)
    await user.click(await copy())

    expect(await navigator.clipboard.readText()).toBe(address)
    const button = await screen.findByRole('button', { name: 'Link copied' })
    // Said to a screen reader as well: a button's new label alone may go unheard.
    expect(screen.getByText('Link copied', { selector: '[role="status"]' })).toBeInTheDocument()
    await user.tab()
    expect(button).toHaveTextContent('Copy the link')
  })

  it('goes back to its label on the next press', async () => {
    const { user } = openApp(`/events/${id}`)
    const button = await copy()
    await user.click(button)
    expect(button).toHaveTextContent('Link copied')
    await user.click(button)
    expect(button).toHaveTextContent('Copy the link')
  })

  it('shows the address to select when the browser refuses to copy', async () => {
    const { user } = openApp(`/events/${id}`)
    const button = await copy()
    vi.spyOn(navigator.clipboard, 'writeText').mockRejectedValue(new DOMException('no'))
    await user.click(button)

    expect(await screen.findByText(/didn’t let us copy it/)).toHaveTextContent(address)
    expect(screen.getByText(address)).toHaveClass('select-all')
    // Still there while they go and select it.
    await user.tab()
    expect(screen.getByText(address)).toBeInTheDocument()
  })

  it('opens the phone’s own share sheet, and takes no for an answer', async () => {
    const share = vi.fn().mockRejectedValue(new DOMException('closed', 'AbortError'))
    vi.stubGlobal('matchMedia', (query: string) => ({ matches: query === '(pointer: coarse)' }))
    Object.defineProperty(navigator, 'share', { value: share, configurable: true })
    onTestFinished(() => {
      vi.unstubAllGlobals()
      delete (navigator as { share?: unknown }).share
    })
    const { user, backend } = openApp(`/events/${id}`)
    const button = await screen.findByRole('button', { name: 'Share this event' })
    await user.click(button)

    expect(share).toHaveBeenCalledWith({ title: backend.getEvent(id).title, url: address })
    expect(button).toHaveTextContent('Share this event')
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    expect(screen.queryByText(/copied|didn’t let us/i)).not.toBeInTheDocument()
  })

  it('is offered right after publishing', async () => {
    const { router } = openApp('/', { as: 'Aidana Serik' })
    await act(() => router.navigate(`/events/${id}`, { state: { published: true } }))

    const notice = (await screen.findByText('Published. Now send it to your members.'))
      .parentElement!
    expect(within(notice).getByRole('button', { name: 'Copy the link' })).toBeInTheDocument()
  })

  it('isn’t offered for an event that was called off', async () => {
    openApp(`/events/${id}`, {
      prepare: (backend) => void (backend.state.events.find((e) => e.id === id)!.cancelled = true),
    })
    await screen.findByText('This event was called off.')
    expect(screen.queryByRole('button', { name: /Copy|Share/ })).not.toBeInTheDocument()
  })
})

const loginToEdit = () => screen.findByRole('heading', { name: 'Log in to edit this event' })

async function openEditForm() {
  const app = openApp(`/organize/events/${ids.event(1)}/edit`, { as: 'Aidana Serik' })
  await screen.findByRole('button', { name: 'Save changes' })
  return app
}

describe('a session that ended elsewhere, for example by logging out in another tab', () => {
  it('is noticed on coming back to the tab', async () => {
    const { backend } = await openEditForm()
    backend.logout()
    await act(async () => {
      focusManager.setFocused(false)
      focusManager.setFocused(true)
    })
    focusManager.setFocused(undefined)

    expect(await loginToEdit()).toBeInTheDocument()
  })

  it('is noticed within a minute on a page that stays open', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const { backend } = await openEditForm()
    backend.logout()
    await act(() => vi.advanceTimersByTimeAsync(61_000))

    expect(await loginToEdit()).toBeInTheDocument()
    expect(screen.queryByRole('link', { name: 'My tickets' })).not.toBeInTheDocument()
  })
})

const debate = ids.event(1)

it.each([
  ['the list', '/', ['/events']],
  ['an event', `/events/${debate}`, [`/events/${debate}`]],
  ['my tickets', '/tickets', ['/me/registrations']],
  ['attendance', `/organize/events/${debate}`, [`/events/${debate}/attendees`]],
  ['the door', `/organize/events/${debate}/scan`, [`/events/${debate}/attendees`]],
])('asks for what %s needs without waiting for the config', async (_, path, its) => {
  const requests = recordRequests()
  openApp(path, { as: 'Aidana Serik' })
  const answer = gate()
  server.use(http.get('*/api/v1/config', async () => void (await answer.opened)))
  const lines = ['/config', '/me', ...its].map((part) => `GET ${part}`)

  await waitFor(() => expect(requests.map((r) => r.line)).toEqual(expect.arrayContaining(lines)))
  answer.open()
  expect((await screen.findAllByText(/Debate night|My tickets/))[0]).toBeInTheDocument()
})

// Holds back the answer about one event, so that only what was known before it can show.
function holdTheEvent() {
  const answer = gate()
  server.use(http.get('*/api/v1/events/:eventId', async () => void (await answer.opened)))
  return answer
}

it('shows an event opened from the list at once, while it asks for it again', async () => {
  const { user, backend } = openApp('/')
  const row = await screen.findByRole('link', { name: /Debate night/ })
  const answer = holdTheEvent()
  // A seat taken since the list was fetched.
  backend.devLogin('New Student')
  backend.register(ids.event(1))
  backend.logout()
  await user.click(row)

  expect(
    await screen.findByRole('heading', { level: 1, name: /^Debate night/ }),
  ).toBeInTheDocument()
  expect(screen.getByText('31 of 40 seats taken, 9 left')).toBeInTheDocument()
  answer.open()
  expect(await screen.findByText('32 of 40 seats taken, 8 left')).toBeInTheDocument()
})

it('shows an event opened from a club’s list at once too', async () => {
  const { user, backend } = openApp('/organize', { as: 'Aidana Serik' })
  const link = await screen.findByRole('link', { name: 'Moot court rehearsal' })
  const answer = holdTheEvent()
  backend.state.events.find((e) => e.title === 'Moot court rehearsal')!.title = 'Moot court final'
  await user.click(link)

  expect(
    await screen.findByRole('heading', { level: 1, name: 'Moot court rehearsal' }),
  ).toBeInTheDocument()
  answer.open()
  expect(await screen.findByRole('heading', { name: 'Moot court final' })).toBeInTheDocument()
})

it('puts a keyboard user at the start of the page they went to', async () => {
  const { user } = openApp('/')
  await user.click((await screen.findAllByRole('link', { name: /seats? taken/ }))[0]!)
  await waitFor(() => expect(screen.getByRole('main')).toHaveFocus())
})

it('logs out and forgets the tickets', async () => {
  const { user, router } = openApp('/tickets', { as: 'Aidana Serik' })
  await user.click(await screen.findByRole('button', { name: 'Log out' }))
  await waitFor(() => expect(router.state.location.pathname).toBe('/'))
  expect(await screen.findByRole('link', { name: 'Log in' })).toBeInTheDocument()
})

it.each(['/nowhere', '/events/e0e0e0e0-0000-4000-8000-ffffffffffff'])(
  'says there is nothing at %s',
  async (path) => {
    openApp(path)
    expect(await screen.findByRole('link', { name: 'See upcoming events' })).toBeInTheDocument()
  },
)

it('fades in a page that is gone to, and not again for a link to the page itself', async () => {
  const { router, user } = openApp('/')
  await screen.findByRole('link', { name: /Debate night/ })
  await user.click(screen.getByRole('link', { name: 'SeatKZ' }))
  await waitFor(() => expect(router.state.historyAction).toBe('REPLACE'))
  expect(document.querySelector('.page-in')).not.toBeInTheDocument()

  await user.click(screen.getByRole('link', { name: /Debate night/ }))
  await screen.findByRole('heading', { level: 1, name: /Debate night/ })
  expect(document.querySelector('.page-in')).toBeInTheDocument()
})

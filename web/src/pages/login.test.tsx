import { cleanup, configure, screen, waitFor, within } from '@testing-library/react'
import { http } from 'msw'
import { describe, expect, it, onTestFinished, vi } from 'vitest'
import type { MockBackend } from '../mocks/backend'
import { ids } from '../mocks/seed'
import { gate, openApp, recordRequests } from '../test/app'
import { server } from '../test/setup'

const debate = ids.event(1)
const back = encodeURIComponent(`/events/${debate}`)

const marked = `/events/${debate}?register`

const panel = () => screen.getByRole('region', { name: 'Your seat' })
const posts = (requests: ReturnType<typeof recordRequests>) =>
  requests.filter((r) => r.line === `POST /events/${debate}/registration`)

/** Presses "Register" while logged out, then loads the site anew at `path`, as the way back
 * from Telegram does. */
async function pressAndComeBack(path: string, options?: Parameters<typeof openApp>[1]) {
  const { user } = openApp(`/events/${debate}`)
  await user.click(await screen.findByRole('link', { name: 'Register' }))
  cleanup()
  return openApp(path, options)
}

async function logInByName(user: ReturnType<typeof openApp>['user']) {
  await user.type(await screen.findByRole('textbox', { name: 'Name' }), 'New Student')
  await user.click(screen.getByRole('button', { name: 'Log in by name' }))
}

describe('pressing "Register" before logging in', () => {
  it('registers on coming back, so that once is enough', async () => {
    const answer = gate()
    const { user, router } = openApp(`/events/${debate}`)
    server.use(
      http.post('*/api/v1/events/:eventId/registration', () => answer.opened.then(() => undefined)),
    )
    const requests = recordRequests()
    expect(await screen.findByText('First you log in, then we register you.')).toBeInTheDocument()
    await user.click(screen.getByRole('link', { name: 'Register' }))

    expect(router.state.location.pathname).toBe('/login')
    expect(await screen.findByRole('link', { name: 'Log in with Telegram' })).toHaveAttribute(
      'href',
      `/api/v1/auth/telegram/login?returnTo=${encodeURIComponent(marked)}`,
    )
    await logInByName(user)

    expect(await screen.findByRole('button', { name: 'Registering' })).toBeInTheDocument()
    expect(router.state.location.pathname).toBe(`/events/${debate}`)
    // Gone, and by replacing: Back doesn't find it either.
    expect(router.state.location.search).toBe('')
    expect(router.state.historyAction).toBe('REPLACE')
    answer.open()
    await waitFor(() => expect(panel()).toHaveTextContent('You have a seat'))
    expect(document.querySelector('[data-mark="you"]')).toHaveClass('seat-arrive')
    expect(posts(requests)).toHaveLength(1)
  })

  it('does the same after the Telegram login, which loads the site anew', async () => {
    const requests = recordRequests()
    await pressAndComeBack(marked, { as: 'New Student' })
    await waitFor(() => expect(panel()).toHaveTextContent('You have a seat'))
    expect(posts(requests)).toHaveLength(1)
    // Taking the mark out of the address doesn't make the page that is there fade in again.
    expect(document.querySelector('.page-in')).not.toBeInTheDocument()
  })

  it('sends it once in React’s strict mode too', async () => {
    configure({ reactStrictMode: true })
    onTestFinished(() => void configure({ reactStrictMode: false }))
    const requests = recordRequests()
    await pressAndComeBack(marked, { as: 'New Student' })
    await waitFor(() => expect(panel()).toHaveTextContent('You have a seat'))
    expect(posts(requests)).toHaveLength(1)
  })

  it('never registers because of the address alone, which anybody can send', async () => {
    const requests = recordRequests()
    const { router } = openApp(marked, { as: 'New Student' })
    await waitFor(() => expect(router.state.location.search).toBe(''))
    expect(screen.getByRole('button', { name: 'Register' })).toBeInTheDocument()
    expect(posts(requests)).toHaveLength(0)
  })

  it('forgets the press at the first look, also when nothing could be sent', async () => {
    const requests = recordRequests()
    // Came back without being logged in.
    await pressAndComeBack(marked)
    await screen.findByRole('link', { name: 'Register' })
    cleanup()
    // Logged in later, and sent the same address.
    openApp(marked, { as: 'New Student' })
    await screen.findByRole('button', { name: 'Register' })
    expect(posts(requests)).toHaveLength(0)
  })

  it('doesn’t register someone who changed their mind and logged in later', async () => {
    const requests = recordRequests()
    const { user } = openApp(`/events/${debate}`)
    await user.click(await screen.findByRole('link', { name: 'Register' }))
    await user.click(screen.getByRole('link', { name: 'SeatKZ' }))
    await user.click(await screen.findByRole('link', { name: 'Log in' }))
    await logInByName(user)
    await user.click(await screen.findByRole('link', { name: /Debate night/ }))

    expect(await screen.findByRole('button', { name: 'Register' })).toBeInTheDocument()
    expect(posts(requests)).toHaveLength(0)
  })

  it.each([
    ['has a seat already', 'You have a seat', (backend: MockBackend) => backend.register(debate)],
    [
      'finds the event started',
      'Registration closed when the event started.',
      (backend: MockBackend) => {
        backend.state.events.find((e) => e.id === debate)!.startsAt = '2020-01-01T12:00:00Z'
      },
    ],
    [
      'finds the event called off',
      'This event was called off.',
      (backend: MockBackend) => {
        backend.state.events.find((e) => e.id === debate)!.cancelled = true
      },
    ],
  ])('sends nothing when the person %s', async (_, shown, prepare) => {
    const requests = recordRequests()
    await pressAndComeBack(marked, { as: 'New Student', prepare: (b) => void prepare(b) })
    await waitFor(() => expect(panel()).toHaveTextContent(shown))
    expect(posts(requests)).toHaveLength(0)
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })

  it('leaves it to the person where the browser refuses storage', async () => {
    for (const method of ['getItem', 'setItem', 'removeItem'] as const) {
      vi.spyOn(Storage.prototype, method).mockImplementation(() => {
        throw new DOMException('no', 'SecurityError')
      })
    }
    const requests = recordRequests()
    const { user } = openApp(`/events/${debate}`)
    await user.click(await screen.findByRole('link', { name: 'Register' }))
    await logInByName(user)

    expect(await screen.findByRole('button', { name: 'Register' })).toBeInTheDocument()
    expect(posts(requests)).toHaveLength(0)
  })
})

it('ignores a return address that leaves the website', async () => {
  openApp('/login?returnTo=https://evil.example/')
  expect(await screen.findByRole('link', { name: 'Log in with Telegram' })).toHaveAttribute(
    'href',
    '/api/v1/auth/telegram/login?returnTo=%2F',
  )
})

it.each([
  ['denied', 'You didn’t allow the login'],
  ['expired', 'took too long'],
  ['failed', 'didn’t confirm'],
  ['unavailable', 'isn’t available'],
])('explains ?error=%s', async (error, text) => {
  openApp(`/login?error=${error}`)
  expect(await screen.findByRole('alert')).toHaveTextContent(text)
})

it('still ends at the event on a second try after a failed Telegram login', async () => {
  const { user, router } = openApp(`/login?error=denied&returnTo=${back}`)
  expect(await screen.findByRole('alert')).toHaveTextContent('didn’t allow')
  expect(screen.getByRole('link', { name: 'Log in with Telegram' })).toHaveAttribute(
    'href',
    `/api/v1/auth/telegram/login?returnTo=${back}`,
  )
  await user.type(screen.getByRole('textbox', { name: 'Name' }), 'New Student')
  await user.click(screen.getByRole('button', { name: 'Log in by name' }))
  await waitFor(() => expect(router.state.location.pathname).toBe(`/events/${debate}`))
})

it('asks for a login before showing tickets, and keeps the way back', async () => {
  const { user, router } = openApp('/tickets')
  await screen.findByRole('heading', { name: 'Log in to see your tickets' })
  await user.click(within(screen.getByRole('main')).getByRole('link', { name: 'Log in' }))
  expect(router.state.location.search).toBe('?returnTo=%2Ftickets')
})

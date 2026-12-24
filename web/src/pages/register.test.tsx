import { act, fireEvent, screen, waitFor, within } from '@testing-library/react'
import { http, HttpResponse } from 'msw'
import { describe, expect, it, onTestFinished, vi } from 'vitest'
import { errorResponse } from '../mocks/handlers'
import { DEMO_TICKET, ids } from '../mocks/seed'
import { gate, openApp, recordRequests } from '../test/app'
import { server } from '../test/setup'

const debate = ids.event(1) // 31 of 40 taken
const full = ids.event(2) // 30 of 30, 7 waiting; Aidana is 3rd
const songs = ids.event(3) // 88 of 100; Aidana has a seat

const panel = () => screen.getByRole('region', { name: 'Your seat' })
const situation = () => within(panel()).getAllByRole('status')[0]!
const registerButton = () => screen.findByRole('button', { name: 'Register' })
const registrationUrl = '*/api/v1/events/:eventId/registration'
const busy = () => errorResponse(503, 'busy', 'busy', undefined, { 'Retry-After': '0' })

/** jsdom has no animations. This stands in for one, on a dialog that is in the given state. */
function animateDialogs(when: 'coming up' | 'closing') {
  const animation = gate()
  Object.defineProperty(HTMLDialogElement.prototype, 'getAnimations', {
    configurable: true,
    value(this: HTMLDialogElement) {
      return this.open === (when === 'coming up') ? [{ finished: animation.opened }] : []
    },
  })
  onTestFinished(() => {
    delete (HTMLDialogElement.prototype as Partial<HTMLDialogElement>).getAnimations
  })
  return animation
}

describe('registering', () => {
  it('gives a seat and shows it in the room', async () => {
    const { user, backend } = openApp(`/events/${debate}`, { as: 'New Student' })
    await user.click(await registerButton())

    await waitFor(() => expect(situation()).toHaveTextContent('You have a seat'))
    expect(screen.getByText('32 of 40 seats taken, 8 left')).toBeInTheDocument()
    expect(document.querySelectorAll('[data-mark="you"]')).toHaveLength(1)
    expect(document.querySelector('[data-mark="you"]')).toHaveClass('seat-arrive')
    expect(screen.queryByRole('button', { name: 'Register' })).not.toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Show my QR code' })).toHaveAttribute(
      'href',
      `/tickets#${backend.state.registrations.at(-1)!.id}`,
    )
  })

  it('gives a place in line when the event is full, never a seat', async () => {
    const { user } = openApp(`/events/${full}`, { as: 'New Student' })
    expect(await screen.findByText(/All seats are taken/)).toBeInTheDocument()
    await user.click(await registerButton())

    await waitFor(() => expect(situation()).toHaveTextContent('You’re 8th in line'))
    expect(situation()).toHaveTextContent('If a seat frees up for you, the bot tells you.')
    expect(screen.queryByText('You have a seat')).not.toBeInTheDocument()
    expect(screen.getByText('30 of 30 seats taken, none left, 8 in line')).toBeInTheDocument()
    expect(document.querySelector('[data-mark="you-waiting"]')).toHaveClass('line-join')
  })

  it('shows nothing about a seat until the server has answered', async () => {
    const answer = gate()
    const { user } = openApp(`/events/${debate}`, { as: 'New Student' })
    const button = await registerButton()
    server.use(http.post(registrationUrl, async () => void (await answer.opened)))
    const requests = recordRequests()

    await user.click(button)
    expect(button).toHaveTextContent('Registering')
    await user.click(button)
    expect(screen.queryByText(/You have a seat|in line/)).not.toBeInTheDocument()
    expect(requests.filter((r) => r.line.startsWith('POST'))).toHaveLength(1)

    answer.open()
    await waitFor(() => expect(situation()).toHaveTextContent('You have a seat'))
  })

  it('shows the registration a person already had, without fuss', async () => {
    const { user, backend } = openApp(`/events/${debate}`, { as: 'New Student' })
    const button = await registerButton()
    // Registered in the bot since this page was loaded.
    backend.register(debate)
    await user.click(button)

    await waitFor(() => expect(situation()).toHaveTextContent('You have a seat'))
    expect(document.querySelector('[data-mark="you"]')).not.toHaveClass('seat-arrive')
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })

  it('keeps trying while the server is busy, and says so', async () => {
    vi.spyOn(Math, 'random').mockReturnValue(0)
    const slow = gate()
    let attempts = 0
    const { user } = openApp(`/events/${debate}`, { as: 'New Student' })
    const button = await registerButton()
    server.use(
      http.post(registrationUrl, async () => {
        if (++attempts === 1) return busy()
        // The second try reaches the server, but slowly.
        await slow.opened
        return undefined
      }),
    )

    await user.click(button)
    await waitFor(() => expect(button).toHaveTextContent('Still trying'))
    expect(situation()).toHaveTextContent('Still trying')
    slow.open()
    await waitFor(() => expect(situation()).toHaveTextContent('You have a seat'))
    expect(attempts).toBe(2)
  })

  it('offers to try again when the server stays busy', async () => {
    vi.spyOn(Math, 'random').mockReturnValue(0)
    let attempts = 0
    const { user } = openApp(`/events/${debate}`, { as: 'New Student' })
    const button = await registerButton()
    server.use(
      http.post(registrationUrl, () => {
        attempts++
        return busy()
      }),
    )

    await user.click(button)
    expect(await screen.findByRole('alert')).toHaveTextContent('nothing changed')
    expect(attempts).toBe(5)
    expect(button).toHaveTextContent('Try again')
  })

  it('says registration closed when the event started meanwhile', async () => {
    const { user, backend } = openApp(`/events/${debate}`, { as: 'New Student' })
    const button = await registerButton()
    backend.state.events.find((e) => e.id === debate)!.startsAt = new Date(
      Date.now() - 1000,
    ).toISOString()
    await user.click(button)

    await waitFor(() =>
      expect(situation()).toHaveTextContent('Registration closed when the event started.'),
    )
    expect(screen.queryByRole('button', { name: 'Register' })).not.toBeInTheDocument()
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })

  it('does not claim to know the outcome when the connection drops', async () => {
    const { user } = openApp(`/events/${debate}`, { as: 'New Student' })
    const button = await registerButton()
    server.use(http.post(registrationUrl, () => HttpResponse.error()))
    await user.click(button)

    expect(await screen.findByRole('alert')).toHaveTextContent('we don’t know if you got in')
    expect(button).toHaveTextContent('Try again')
  })

  it('drops that doubt once the event shows the seat', async () => {
    const { user, backend } = openApp(`/events/${debate}`, { as: 'New Student' })
    const button = await registerButton()
    // The server gives the seat, and only its answer is lost.
    server.use(
      http.post(registrationUrl, () => {
        backend.register(debate)
        return HttpResponse.error()
      }),
    )
    await user.click(button)

    await waitFor(() => expect(situation()).toHaveTextContent('You have a seat'))
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })

  it('doesn’t bring the doubt back when the seat it saw is given up elsewhere', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const { user, backend } = openApp(`/events/${debate}`, { as: 'New Student' })
    const button = await registerButton()
    server.use(http.post(registrationUrl, () => HttpResponse.error()))
    await user.click(button)
    expect(await screen.findByRole('alert')).toHaveTextContent('we don’t know if you got in')

    // It got through after all, and the page sees that at its next refresh.
    backend.register(debate)
    await act(() => vi.advanceTimersByTimeAsync(5100))
    expect(situation()).toHaveTextContent('You have a seat')
    // Given up in the bot.
    backend.cancelRegistration(debate)
    await act(() => vi.advanceTimersByTimeAsync(5100))

    expect(await registerButton()).toBeInTheDocument()
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })

  it('stops waiting for an answer that never comes', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    openApp(`/events/${debate}`, { as: 'New Student' })
    const button = await registerButton()
    server.use(http.post(registrationUrl, () => new Promise<never>(() => {})))

    act(() => button.click())
    await act(() => vi.advanceTimersByTimeAsync(21_000))

    expect(await screen.findByRole('alert')).toHaveTextContent('we don’t know if you got in')
  })

  it('still works when asking who is logged in failed', async () => {
    const { user } = openApp(`/events/${debate}`, { as: 'New Student' })
    server.use(http.get('*/api/v1/me', () => HttpResponse.error()))
    await user.click(await registerButton())

    await waitFor(() => expect(situation()).toHaveTextContent('You have a seat'))
  })
})

async function askToGiveUp() {
  const app = openApp(`/events/${songs}`, { as: 'Aidana Serik' })
  await app.user.click(await screen.findByRole('button', { name: 'Give up my seat' }))
  const dialog = screen.getByRole('dialog')
  return { ...app, dialog, inDialog: within(dialog) }
}

describe('giving up', () => {
  it('asks first, then frees the seat', async () => {
    const { user, backend } = openApp(`/events/${songs}`, { as: 'Aidana Serik' })
    await user.click(await screen.findByRole('button', { name: 'Give up my seat' }))

    const dialog = screen.getByRole('dialog', { name: 'Give up your seat?' })
    expect(dialog).toHaveTextContent('The seat goes to the next person who registers.')
    await user.click(within(dialog).getByRole('button', { name: 'Keep my seat' }))
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(situation()).toHaveTextContent('You have a seat')

    await user.click(screen.getByRole('button', { name: 'Give up my seat' }))
    await user.click(
      within(screen.getByRole('dialog')).getByRole('button', { name: 'Give up my seat' }),
    )

    await waitFor(() => expect(situation()).toHaveTextContent('You’re not registered any more.'))
    expect(screen.getByRole('button', { name: 'Register' })).toBeInTheDocument()
    expect(screen.getByText('87 of 100 seats taken, 13 left')).toBeInTheDocument()
    expect(backend.getEvent(songs).myRegistration).toBeNull()
  })

  it('says so when the event was called off meanwhile', async () => {
    const { user, backend } = openApp(`/events/${songs}`, { as: 'Aidana Serik' })
    await user.click(await screen.findByRole('button', { name: 'Give up my seat' }))
    backend.state.events.find((e) => e.id === songs)!.cancelled = true
    await user.click(
      within(screen.getByRole('dialog')).getByRole('button', { name: 'Give up my seat' }),
    )

    await waitFor(() => expect(situation()).toHaveTextContent('This event was called off.'))
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Give up my seat' })).not.toBeInTheDocument()
  })

  it('sends someone whose login ran out to log in, not back to a Register button', async () => {
    const { user, backend, router } = openApp(`/events/${songs}`, { as: 'Aidana Serik' })
    await user.click(await screen.findByRole('button', { name: 'Give up my seat' }))
    backend.logout()
    await user.click(
      within(screen.getByRole('dialog')).getByRole('button', { name: 'Give up my seat' }),
    )

    await waitFor(() => expect(router.state.location.pathname).toBe('/login'))
  })

  it('forgets the question when the seat is given up elsewhere', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const { user, backend } = openApp(`/events/${songs}`, { as: 'Aidana Serik' })
    await user.click(await screen.findByRole('button', { name: 'Give up my seat' }))
    // In the bot, or in another tab.
    backend.cancelRegistration(songs)
    await act(() => vi.advanceTimersByTimeAsync(5100))
    await user.click(await registerButton())

    await waitFor(() => expect(situation()).toHaveTextContent('You have a seat'))
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  it('takes the given-up seat off My tickets too, not only off this page', async () => {
    const { user, router } = openApp('/tickets', { as: 'Aidana Serik' })
    await screen.findByRole('img', { name: /^QR code for Қысқы/ })
    await act(() => router.navigate(`/events/${songs}`))
    await user.click(await screen.findByRole('button', { name: 'Give up my seat' }))
    await user.click(
      within(screen.getByRole('dialog')).getByRole('button', { name: 'Give up my seat' }),
    )
    await waitFor(() => expect(situation()).toHaveTextContent('You’re not registered any more.'))

    await act(() => router.navigate('/tickets'))
    await waitFor(() => expect(screen.queryByRole('img', { name: /QR code/ })).toBeNull())
  })

  it('doesn’t bring back a lost answer once the seat was seen to be gone', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const { user, backend } = openApp(`/events/${songs}`, { as: 'Aidana Serik' })
    await user.click(await screen.findByRole('button', { name: 'Give up my seat' }))
    server.use(http.delete(registrationUrl, () => HttpResponse.error()))
    await user.click(
      within(screen.getByRole('dialog')).getByRole('button', { name: 'Give up my seat' }),
    )
    expect(await screen.findByRole('alert')).toHaveTextContent('we don’t know if that worked')

    // It had worked. Then they register again in the bot.
    backend.cancelRegistration(songs)
    await act(() => vi.advanceTimersByTimeAsync(5100))
    expect(await registerButton()).toBeInTheDocument()
    backend.register(songs)
    await act(() => vi.advanceTimersByTimeAsync(5100))

    expect(situation()).toHaveTextContent('You have a seat')
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })

  it('says why a seat stays when the person was let in meanwhile', async () => {
    const { user, backend } = openApp(`/events/${songs}`, { as: 'Aidana Serik' })
    await user.click(await screen.findByRole('button', { name: 'Give up my seat' }))
    backend.state.registrations.find((r) => r.ticketCode === DEMO_TICKET)!.checkedInAt =
      new Date().toISOString()
    await user.click(
      within(screen.getByRole('dialog')).getByRole('button', { name: 'Give up my seat' }),
    )

    expect(await screen.findByRole('alert')).toHaveTextContent('the seat stays yours')
  })

  it('takes the question away only once it has finished closing', async () => {
    const closing = animateDialogs('closing')
    const { user, dialog, inDialog } = await askToGiveUp()
    await user.click(inDialog.getByRole('button', { name: 'Keep my seat' }))
    expect(dialog).not.toHaveAttribute('open')
    expect(dialog).toBeInTheDocument()

    closing.open()
    await waitFor(() => expect(dialog).not.toBeInTheDocument())
  })

  it('gives the seat up once, however often it is tapped while the question closes', async () => {
    const closing = animateDialogs('closing')
    const { user, inDialog } = await askToGiveUp()
    const confirm = inDialog.getByRole('button', { name: 'Give up my seat' })
    // The answer is held back, so that the question is still there for the second tap.
    const answer = gate()
    server.use(http.delete(registrationUrl, () => answer.opened.then(() => undefined)))
    const requests = recordRequests()
    await user.click(confirm)
    await user.click(confirm)

    answer.open()
    await waitFor(() => expect(situation()).toHaveTextContent('You’re not registered any more.'))
    expect(requests.filter((r) => r.line.startsWith('DELETE'))).toHaveLength(1)
    closing.open()
  })

  it('doesn’t count a button while the question is still coming up', async () => {
    animateDialogs('coming up')
    const { user, dialog, inDialog } = await askToGiveUp()
    const requests = recordRequests()
    await user.click(inDialog.getByRole('button', { name: 'Give up my seat' }))
    await user.click(inDialog.getByRole('button', { name: 'Keep my seat' }))

    expect(dialog).toHaveAttribute('open')
    expect(requests.filter((r) => r.line.startsWith('DELETE'))).toHaveLength(0)
  })

  it('keeps the seat on Escape or the phone’s Back gesture', async () => {
    const { dialog } = await askToGiveUp()
    const requests = recordRequests()
    // What a browser sends for both.
    fireEvent(dialog, new Event('cancel', { cancelable: true }))

    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(situation()).toHaveTextContent('You have a seat')
    expect(requests).toHaveLength(0)
  })

  it('leaves the line', async () => {
    const { user } = openApp(`/events/${full}`, { as: 'Aidana Serik' })
    await user.click(await screen.findByRole('button', { name: 'Leave the line' }))
    await user.click(
      within(screen.getByRole('dialog')).getByRole('button', { name: 'Leave the line' }),
    )

    await waitFor(() =>
      expect(screen.getByText('30 of 30 seats taken, none left, 6 in line')).toBeInTheDocument(),
    )
    expect(screen.getByRole('button', { name: 'Register' })).toBeInTheDocument()
  })
})

const row = (title: RegExp) => screen.findByRole('link', { name: title })

/** From the list to an event's page, after which the list can't be asked again. */
async function openFromList(title: RegExp, as: string) {
  const app = openApp('/', { as })
  await app.user.click(await row(title))
  server.use(http.get('*/api/v1/events', () => errorResponse(400, 'unknown', 'No.')))
  return app
}

describe('going back to the list', () => {
  const back = 'All upcoming events'

  it('shows the seat just taken', async () => {
    const { user } = await openFromList(/Debate night/, 'New Student')
    await user.click(await registerButton())
    await waitFor(() => expect(situation()).toHaveTextContent('You have a seat'))
    await user.click(screen.getByRole('link', { name: back }))

    expect(await row(/Debate night/)).toHaveAccessibleName(
      /32 of 40 seats taken, 8 left\. You have a seat/,
    )
  })

  it('shows that the seat was given up', async () => {
    const { user } = await openFromList(/Қысқы/, 'Aidana Serik')
    await user.click(await screen.findByRole('button', { name: 'Give up my seat' }))
    await user.click(
      within(screen.getByRole('dialog')).getByRole('button', { name: 'Give up my seat' }),
    )
    await waitFor(() => expect(situation()).toHaveTextContent('You’re not registered any more.'))
    await user.click(screen.getByRole('link', { name: back }))

    expect(await row(/Қысқы/)).toHaveAccessibleName(/87 of 100 seats taken, 13 left\.$/)
  })
})

it('keeps the seat count current while the page is open', async () => {
  vi.useFakeTimers({ shouldAdvanceTime: true })
  const { backend } = openApp(`/events/${debate}`)
  expect(await screen.findByText('31 of 40 seats taken, 9 left')).toBeInTheDocument()

  backend.devLogin('Someone Else')
  backend.register(debate)
  backend.logout()
  await act(() => vi.advanceTimersByTimeAsync(5100))

  expect(await screen.findByText('32 of 40 seats taken, 8 left')).toBeInTheDocument()
})

it('links to the event in the bot', async () => {
  openApp(`/events/${debate}`)
  expect(await screen.findByRole('link', { name: 'Open in the Telegram bot' })).toHaveAttribute(
    'href',
    `https://t.me/seatkz_demo_bot?start=e_${debate.replaceAll('-', '')}`,
  )
})

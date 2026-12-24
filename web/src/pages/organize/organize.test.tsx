import { focusManager } from '@tanstack/react-query'
import { act, cleanup, screen, waitFor, within } from '@testing-library/react'
import { http, HttpResponse } from 'msw'
import { describe, expect, it, vi } from 'vitest'
import { errorResponse } from '../../mocks/handlers'
import { DEMO_TICKET, ids } from '../../mocks/seed'
import { gate, openApp, recordRequests } from '../../test/app'
import { server } from '../../test/setup'

const debate = ids.event(1) // 31 of 40
const songs = ids.event(3)
const moot = ids.event(9) // started
const debateClub = ids.club(1)
const as = 'Aidana Serik'

const field = (name: string) => screen.getByLabelText(name)

describe('the event form', () => {
  it("shows the server's complaint under each field", async () => {
    const { user } = openApp(`/organize/clubs/${debateClub}/new-event`, { as })
    await user.type(await screen.findByLabelText('Title'), 'ab')
    await user.type(field('Date and time'), '2020-01-15T18:00')
    await user.type(field('Place'), 'x')
    await user.type(field('Seats'), '20000')
    await user.click(screen.getByRole('button', { name: 'Publish event' }))

    await waitFor(() => expect(field('Title')).toHaveAttribute('aria-invalid', 'true'))
    expect(field('Title')).toHaveAccessibleDescription('Use between 3 and 120 characters.')
    expect(field('Title')).toHaveFocus()
    expect(field('Date and time')).toHaveAccessibleDescription(/Choose a time in the future/)
    expect(field('Place')).toHaveAccessibleDescription('Use between 2 and 200 characters.')
    expect(field('Seats')).toHaveAccessibleDescription(/Between 1 and 10,000 seats/)
  })

  it('names everything that is missing at once, before sending anything', async () => {
    const { user } = openApp(`/organize/clubs/${debateClub}/new-event`, { as })
    await user.click(await screen.findByRole('button', { name: 'Publish event' }))

    expect(field('Title')).toHaveAccessibleDescription('Enter a title.')
    expect(field('Place')).toHaveAccessibleDescription('Enter the place.')
    expect(field('Date and time')).toHaveAccessibleDescription(/Choose the date and time/)
    expect(field('Seats')).toHaveAccessibleDescription(/whole number/)
  })

  it('keeps all of a pasted text, and says when it is too long', async () => {
    const { user } = openApp(`/organize/clubs/${debateClub}/new-event`, { as })
    const paste = async (label: string, text: string) => {
      await user.click(await screen.findByLabelText(label))
      await user.paste(text)
    }
    await paste('Title', 'a'.repeat(121))
    await paste('Place', 'b'.repeat(201))
    await paste('Description', `${'c'.repeat(4000)} BRING YOUR ID`)
    await user.type(field('Date and time'), '2031-03-15T18:00')
    await user.type(field('Seats'), '40')
    await user.click(screen.getByRole('button', { name: 'Publish event' }))

    await waitFor(() => expect(field('Title')).toHaveAttribute('aria-invalid', 'true'))
    expect(field('Title')).toHaveValue('a'.repeat(121))
    expect(field('Place')).toHaveValue('b'.repeat(201))
    expect(field('Description')).toHaveValue(`${'c'.repeat(4000)} BRING YOUR ID`)
    expect(field('Title')).toHaveAccessibleDescription('Use between 3 and 120 characters.')
    expect(field('Place')).toHaveAccessibleDescription('Use between 2 and 200 characters.')
    expect(field('Description')).toHaveAccessibleDescription(/Use at most 4000 characters\./)
  })

  it('takes the time as Almaty time, and says so once', async () => {
    const { user, router, backend } = openApp(`/organize/clubs/${debateClub}/new-event`, { as })
    await user.type(await screen.findByLabelText('Title'), 'Spring debate')
    expect(screen.getAllByText(/Almaty time \(GMT\+5\)/)).toHaveLength(1)
    await user.type(field('Date and time'), '2031-03-15T18:00')
    await user.type(field('Place'), 'Room 305')
    await user.type(field('Seats'), '40')
    await user.click(screen.getByRole('button', { name: 'Publish event' }))

    expect(await screen.findByText(/Published\./)).toBeInTheDocument()
    expect(router.state.location.pathname).toMatch(/^\/events\//)
    expect(backend.state.events.at(-1)!.startsAt).toBe('2031-03-15T13:00:00.000Z')
    expect(screen.getByText('Saturday 15 March 2031 at 18:00')).toBeInTheDocument()
  })

  it('sends only what was changed', async () => {
    const { user } = openApp(`/organize/events/${debate}/edit`, { as })
    const title = await screen.findByLabelText('Title')
    expect((field('Date and time') as HTMLInputElement).value).toMatch(/T(19:00|17:00)$/)
    const requests = recordRequests()
    await user.clear(title)
    await user.type(title, 'A better title')
    await user.click(screen.getByRole('button', { name: 'Save changes' }))

    expect(await screen.findByText('Saved.')).toBeInTheDocument()
    const patch = requests.find((r) => r.line === `PATCH /events/${debate}`)!
    expect(JSON.parse(await patch.body)).toEqual({ title: 'A better title' })
  })

  it('explains why the limit can’t go below the seats given', async () => {
    const { user } = openApp(`/organize/events/${debate}/edit`, { as })
    const seats = await screen.findByLabelText('Seats')
    await user.clear(seats)
    await user.type(seats, '5')
    await user.click(screen.getByRole('button', { name: 'Save changes' }))

    await waitFor(() => expect(seats).toHaveAttribute('aria-invalid', 'true'))
    expect(seats).toHaveAccessibleDescription(/31 seats are already given\. The limit can’t be/)
  })

  it('warns against publishing twice when the answer is lost', async () => {
    const { user } = openApp(`/organize/clubs/${debateClub}/new-event`, { as })
    server.use(http.post('*/api/v1/clubs/:clubId/events', () => HttpResponse.error()))
    await user.type(await screen.findByLabelText('Title'), 'Spring debate')
    await user.type(field('Date and time'), '2031-03-15T18:00')
    await user.type(field('Place'), 'Room 305')
    await user.type(field('Seats'), '40')
    await user.click(screen.getByRole('button', { name: 'Publish event' }))

    expect(await screen.findByRole('alert')).toHaveTextContent('we don’t know if it was published')
  })

  it('asks before calling an event off', async () => {
    const { user, backend } = openApp(`/organize/events/${debate}/edit`, { as })
    await user.click(await screen.findByRole('button', { name: 'Call off this event' }))
    const dialog = screen.getByRole('dialog', { name: 'Call off this event?' })
    await user.click(within(dialog).getByRole('button', { name: 'Call it off' }))

    expect(await screen.findByText(/Everyone registered is being told/)).toBeInTheDocument()
    expect(backend.getEvent(debate).status).toBe('cancelled')
  })

  it('shows a called-off event as such in the list that was already loaded', async () => {
    const { user, router } = openApp('/organize', { as })
    const debateLinks = `a[href="/events/${debate}"]`
    await waitFor(() => expect(document.querySelector(debateLinks)).not.toBeNull())
    await act(() => router.navigate(`/organize/events/${debate}/edit`))
    await user.click(await screen.findByRole('button', { name: 'Call off this event' }))
    await user.click(screen.getByRole('button', { name: 'Call it off' }))
    await screen.findByText(/Everyone registered is being told/)

    await act(() => router.navigate('/organize'))
    await waitFor(() =>
      expect(document.querySelector(debateLinks)!.closest('li')).toHaveTextContent('Called off.'),
    )
  })
})

describe('the edit form', () => {
  it('starts from what the server has now, not from what an earlier page fetched', async () => {
    const { user, backend } = openApp(`/events/${debate}`, { as })
    const edit = await screen.findByRole('link', { name: 'Edit event' })
    // A co-organizer raises the limit, moments before this one opens the form.
    backend.updateEvent(debate, { capacity: 100 })
    await user.click(edit)

    expect(await screen.findByLabelText('Seats')).toHaveValue(100)
  })

  it('stays, with what was typed, while the event changes elsewhere', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const { user, backend } = openApp(`/organize/events/${debate}/edit`, { as })
    const place = await screen.findByLabelText('Place')
    await user.clear(place)
    await user.type(place, 'Room 101')
    const requests = recordRequests()
    backend.cancelEvent(debate)
    await act(() => vi.advanceTimersByTimeAsync(8000))
    await act(async () => {
      focusManager.setFocused(false)
      focusManager.setFocused(true)
    })
    focusManager.setFocused(undefined)

    expect(field('Place')).toHaveValue('Room 101')
    expect(requests.filter((r) => r.line === `GET /events/${debate}`)).toHaveLength(0)
  })

  it.each([
    ['there is no connection', () => HttpResponse.error(), /No connection/],
    ['the server stays busy', () => busy(), /nothing changed/],
    [
      'those seats are already given',
      () => errorResponse(409, 'capacity_below_confirmed'),
      /already given/,
    ],
  ])('keeps what was typed when %s, and counts the seats anew', async (_, answer, says) => {
    vi.spyOn(Math, 'random').mockReturnValue(0)
    const { user, backend } = openApp(`/organize/events/${debate}/edit`, { as })
    const place = await screen.findByLabelText('Place')
    await user.clear(place)
    await user.type(place, 'Room 101')
    server.use(http.patch(`*/api/v1/events/${debate}`, answer))
    // Somebody takes a seat while the organizer is typing.
    backend.devLogin('New Student')
    backend.register(debate)
    backend.devLogin(as)
    await user.click(screen.getByRole('button', { name: 'Save changes' }))

    expect(await screen.findByText(says)).toBeInTheDocument()
    expect(await screen.findByText(/^32 seats are given\./)).toBeInTheDocument()
    expect(field('Place')).toHaveValue('Room 101')
  })
})

const newEvent = `/organize/clubs/${debateClub}/new-event`

async function typeNewEvent(user: ReturnType<typeof openApp>['user']) {
  await user.type(await screen.findByLabelText('Title'), 'Spring debate')
  await user.type(field('Date and time'), '2031-03-15T18:00')
  await user.type(field('Place'), 'Room 305')
  await user.type(field('Seats'), '40')
  await user.type(field('Description'), 'Bring a clock.')
}

const publish = () => screen.getByRole('button', { name: 'Publish event' })

async function expectTyped() {
  expect(await screen.findByLabelText('Title')).toHaveValue('Spring debate')
  expect(field('Date and time')).toHaveValue('2031-03-15T18:00')
  expect(field('Place')).toHaveValue('Room 305')
  expect(field('Seats')).toHaveValue(40)
  expect(field('Description')).toHaveValue('Bring a clock.')
}

describe('a new event that is being typed', () => {
  it('is there again after logging in, when publishing found the session over', async () => {
    const { user, backend } = openApp(newEvent, { as })
    await typeNewEvent(user)
    backend.logout()
    await user.click(publish())
    await screen.findByRole('heading', { name: 'Log in to publish an event' })
    await user.click(within(screen.getByRole('main')).getByRole('link', { name: 'Log in' }))
    await user.type(await screen.findByLabelText('Name'), as)
    await user.click(screen.getByRole('button', { name: 'Log in by name' }))

    await expectTyped()
  })

  it('is there again after a reload, for its own club only', async () => {
    const { user } = openApp(newEvent, { as })
    await typeNewEvent(user)
    cleanup()
    openApp(newEvent, { as })
    await expectTyped()
    cleanup()
    openApp(`/organize/clubs/${ids.club(2)}/new-event`, { as })
    expect(await screen.findByLabelText('Title')).toHaveValue('')
  })

  it('is forgotten once published', async () => {
    const { user, router } = openApp(newEvent, { as })
    await typeNewEvent(user)
    await user.click(publish())
    await screen.findByText(/Published\./)
    await act(() => router.navigate(newEvent))

    expect(await screen.findByLabelText('Title')).toHaveValue('')
  })

  it('is forgotten when somebody logs out on purpose', async () => {
    const { user, router, backend } = openApp(newEvent, { as })
    await typeNewEvent(user)
    await act(() => router.navigate('/tickets'))
    await user.click(await screen.findByRole('button', { name: 'Log out' }))
    await screen.findByRole('link', { name: 'Log in' })
    backend.devLogin(as)
    cleanup()
    openApp(newEvent, { as })

    expect(await screen.findByLabelText('Title')).toHaveValue('')
  })

  it('can still be typed and published where the browser refuses storage', async () => {
    for (const method of ['getItem', 'setItem', 'removeItem'] as const) {
      vi.spyOn(Storage.prototype, method).mockImplementation(() => {
        throw new DOMException('Refused', 'SecurityError')
      })
    }
    const { user } = openApp(newEvent, { as })
    await typeNewEvent(user)
    await user.click(publish())

    expect(await screen.findByText(/Published\./)).toBeInTheDocument()
  })

  it('is not kept for an edit, which could undo what somebody else changed', async () => {
    const { user } = openApp(`/organize/events/${debate}/edit`, { as })
    const place = await screen.findByLabelText<HTMLInputElement>('Place')
    const stored = place.value
    await user.type(place, ' and a half')
    cleanup()
    openApp(`/organize/events/${debate}/edit`, { as })

    expect(await screen.findByLabelText('Place')).toHaveValue(stored)
  })
})

describe('a complaint under a field', () => {
  it('goes away when that field is changed, and the others stay', async () => {
    const { user } = openApp(newEvent, { as })
    await user.click(await screen.findByRole('button', { name: 'Publish event' }))
    expect(field('Title')).toHaveFocus()

    await user.type(field('Place'), 'Room 305')
    // The typing is not interrupted by the focus going off to the next thing that is wrong.
    expect(field('Place')).toHaveValue('Room 305')
    expect(field('Place')).toHaveFocus()
    expect(field('Place')).not.toHaveAttribute('aria-invalid')
    expect(screen.queryByText('Enter the place.')).not.toBeInTheDocument()
    expect(field('Title')).toHaveAccessibleDescription('Enter a title.')
    expect(field('Seats')).toHaveAccessibleDescription(/whole number/)

    await user.clear(field('Place'))
    await user.click(publish())
    expect(field('Place')).toHaveAccessibleDescription('Enter the place.')
  })

  it('goes away also when the server made it, until the server makes it again', async () => {
    const { user } = openApp(newEvent, { as })
    await user.type(await screen.findByLabelText('Title'), 'ab')
    await user.type(field('Date and time'), '2031-03-15T18:00')
    await user.type(field('Place'), 'x')
    await user.type(field('Seats'), '20000')
    await user.click(publish())
    await waitFor(() => expect(field('Title')).toHaveAttribute('aria-invalid', 'true'))

    await user.type(field('Title'), 'c')
    await user.clear(field('Title'))
    await user.type(field('Title'), 'ab')
    expect(field('Title')).not.toHaveAttribute('aria-invalid')
    expect(field('Title')).toHaveFocus()
    expect(field('Place')).toHaveAttribute('aria-invalid', 'true')

    await user.click(publish())
    await waitFor(() => expect(field('Title')).toHaveAttribute('aria-invalid', 'true'))
  })

  it('stays away when the next press is stopped by another field', async () => {
    const { user } = openApp(`/organize/events/${debate}/edit`, { as })
    const seats = await screen.findByLabelText('Seats')
    await user.clear(seats)
    await user.type(seats, '5')
    await user.click(screen.getByRole('button', { name: 'Save changes' }))
    await waitFor(() => expect(seats).toHaveAccessibleDescription(/already given/))

    await user.clear(seats)
    await user.click(screen.getByRole('button', { name: 'Save changes' }))
    // Now it is something else that is wrong with the seats.
    expect(seats).toHaveAccessibleDescription(/whole number/)
    expect(seats).not.toHaveAccessibleDescription(/already given\. The limit/)

    await user.type(seats, '50')
    await user.clear(field('Date and time'))
    await user.click(screen.getByRole('button', { name: 'Save changes' }))
    expect(seats).not.toHaveAttribute('aria-invalid')
    expect(field('Date and time')).toHaveAttribute('aria-invalid', 'true')
  })

  it('does not come back as a message about the whole form', async () => {
    const { user } = openApp(`/organize/events/${debate}/edit`, { as })
    const seats = await screen.findByLabelText('Seats')
    await user.clear(seats)
    await user.type(seats, '5')
    await user.click(screen.getByRole('button', { name: 'Save changes' }))
    await waitFor(() => expect(seats).toHaveAttribute('aria-invalid', 'true'))

    await user.type(seats, '0')
    expect(seats).not.toHaveAttribute('aria-invalid')
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })

  it('is not what the server says about the whole form, which stays until the next press', async () => {
    const { user } = openApp(`/organize/events/${debate}/edit`, { as })
    const place = await screen.findByLabelText('Place')
    server.use(http.patch(`*/api/v1/events/${debate}`, () => HttpResponse.error()))
    await user.type(place, ' B')
    await user.click(screen.getByRole('button', { name: 'Save changes' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('No connection')

    await user.type(place, ' and C')
    expect(screen.getByRole('alert')).toHaveTextContent('No connection')
  })
})

describe('clubs', () => {
  it('creates a club, or says the name is taken', async () => {
    const { user } = openApp('/organize', { as: 'New Organizer' })
    const name = await screen.findByLabelText('Club name')
    await user.type(name, 'debate club')
    await user.click(screen.getByRole('button', { name: 'Create club' }))
    await waitFor(() => expect(name).toHaveAccessibleDescription(/already exists/))

    await user.clear(name)
    await user.type(name, 'Robotics')
    await user.click(screen.getByRole('button', { name: 'Create club' }))
    expect(await screen.findByRole('heading', { name: 'Robotics' })).toBeInTheDocument()
  })

  it('takes names that differ only in their white space for the same, as the server does', async () => {
    const { user } = openApp('/organize', { as: 'New Organizer' })
    const name = await screen.findByLabelText('Club name')
    await user.click(name)
    await user.paste('Debate \u00a0\tClub ')
    await user.click(screen.getByRole('button', { name: 'Create club' }))

    await waitFor(() => expect(name).toHaveAccessibleDescription(/already exists/))
  })

  it('creates one club for a double press, and says so', async () => {
    const answer = gate()
    const { user } = openApp('/organize', { as: 'New Organizer' })
    await user.type(await screen.findByLabelText('Club name'), 'Robotics')
    server.use(http.post('*/api/v1/clubs', async () => void (await answer.opened)))
    const requests = recordRequests()
    const button = screen.getByRole('button', { name: 'Create club' })
    await user.click(button)
    await user.click(button)
    answer.open()

    expect(await screen.findByText('Created Robotics.')).toBeInTheDocument()
    expect(requests.filter((r) => r.line === 'POST /clubs')).toHaveLength(1)
    expect(screen.queryByText(/already exists/)).not.toBeInTheDocument()
  })

  it('keeps all of a pasted club name, and says when it is too long', async () => {
    const { user } = openApp('/organize', { as: 'New Organizer' })
    const name = await screen.findByLabelText('Club name')
    await user.click(name)
    await user.paste('a'.repeat(81))
    await user.click(screen.getByRole('button', { name: 'Create club' }))

    await waitFor(() =>
      expect(name).toHaveAccessibleDescription('Use between 2 and 80 characters.'),
    )
    expect(name).toHaveValue('a'.repeat(81))
  })

  it('adds an organizer by username', async () => {
    const { user } = openApp('/organize', { as: 'New Organizer' })
    await user.type(await screen.findByLabelText('Club name'), 'Robotics')
    await user.click(screen.getByRole('button', { name: 'Create club' }))
    await user.click(await screen.findByText(/^Organizers/, { selector: 'summary' }))
    const username = screen.getByLabelText('Add an organizer by Telegram username')

    await user.type(username, '@nobody_here')
    await user.click(screen.getByRole('button', { name: 'Add organizer' }))
    await waitFor(() => expect(username).toHaveAccessibleDescription(/Nobody with that username/))

    await user.clear(username)
    await user.type(username, '@AIDANA')
    await user.click(screen.getByRole('button', { name: 'Add organizer' }))
    expect(await screen.findByText('Added @AIDANA.')).toBeInTheDocument()
    expect(screen.getByText('Aidana Serik')).toBeInTheDocument()
  })
})

describe('adding an organizer by the link Telegram copies', () => {
  it.each(['https://t.me/aidana', 't.me/aidana'])('takes %s', async (link) => {
    const { user } = openApp('/organize', { as: 'New Organizer' })
    await user.type(await screen.findByLabelText('Club name'), 'Robotics')
    await user.click(screen.getByRole('button', { name: 'Create club' }))
    await user.click(await screen.findByText(/^Organizers/, { selector: 'summary' }))
    await user.type(screen.getByLabelText('Add an organizer by Telegram username'), link)
    await user.click(screen.getByRole('button', { name: 'Add organizer' }))

    expect(await screen.findByText('Added @aidana.')).toBeInTheDocument()
    expect(screen.getByText('Aidana Serik')).toBeInTheDocument()
  })
})

const attendance = (event: string) => `/organize/events/${event}`
/** One of the big numbers: "14 came". */
const choice = (name: string) => screen.getByRole('radio', { name })
const findChoice = (name: string) => screen.findByRole('radio', { name })
const rows = () => screen.queryAllByRole('listitem')
const checkInButtons = () => screen.queryAllByRole('button', { name: /^Check in / })
const nameIn = (row: HTMLElement) => row.querySelector('p')!.textContent

/** The first person with a seat who hasn't come yet. */
const missing = (backend: ReturnType<typeof openApp>['backend']) =>
  backend.attendees(moot).find((p) => p.status === 'confirmed' && !p.checkedInAt)!

describe('attendance', () => {
  it('shows the event and the way to its door while the people are still loading', async () => {
    const answer = gate()
    openApp(attendance(moot), { as })
    server.use(
      http.get('*/api/v1/events/:eventId/attendees', async () => void (await answer.opened)),
    )
    expect(await screen.findByRole('heading', { level: 1 })).toHaveTextContent('Moot court')
    expect(screen.getByRole('link', { name: 'Scan at the door' })).toBeInTheDocument()
    expect(screen.getByText('Loading attendance')).toBeInTheDocument()
    answer.open()
    expect(await findChoice('22 with a seat')).toBeInTheDocument()
  })

  it('searches, checks in and undoes', async () => {
    const { user, backend } = openApp(attendance(songs), { as })
    const search = await screen.findByLabelText('Search by name')
    expect(choice('88 with a seat')).toBeChecked()
    expect(choice('0 came')).toBeInTheDocument()

    await user.type(search, 'aidana s')
    expect(rows()).toHaveLength(1)

    await user.click(screen.getByRole('button', { name: 'Check in Aidana Serik' }))
    expect(await screen.findByText('Aidana Serik is checked in.')).toBeInTheDocument()
    expect(screen.getByText(/^Came at \d\d:\d\d$/)).toBeInTheDocument()
    expect(choice('1 came')).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Undo check-in of Aidana Serik' }))
    expect(await screen.findByText('Aidana Serik is no longer checked in.')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Check in Aidana Serik' })).toBeInTheDocument()
    expect(choice('0 came')).toBeInTheDocument()
    const record = backend.state.registrations.find((r) => r.ticketCode === DEMO_TICKET)!
    expect(record.checkedInAt).toBeNull()

    await user.clear(search)
    await user.type(search, 'no such person')
    expect(screen.getByText(/Nobody with that name/)).toBeInTheDocument()
  })

  it('lists exactly the people each of the four numbers counts', async () => {
    const { user } = openApp(attendance(moot), { as })
    await findChoice('22 with a seat')
    expect(rows()).toHaveLength(22)

    await user.click(choice('14 came'))
    expect(rows()).toHaveLength(14)
    expect(checkInButtons()).toHaveLength(0)

    await user.click(choice('8 not yet'))
    expect(rows()).toHaveLength(8)
    expect(checkInButtons()).toHaveLength(8)

    await user.click(choice('2 waiting'))
    expect(rows()).toHaveLength(2)
    expect(rows()[0]).toHaveTextContent('1st in line')
  })

  it('calls those who are missing “didn’t come” once the event is over', async () => {
    openApp(attendance(moot), {
      as,
      prepare: (backend) => {
        backend.state.events.find((e) => e.id === moot)!.startsAt = new Date(
          Date.now() - 7 * 60 * 60_000,
        ).toISOString()
      },
    })
    expect(await findChoice('8 didn’t come')).toBeInTheDocument()
  })

  it('says who and why when a check-in fails, and can try it again', async () => {
    const { user } = openApp(attendance(songs), { as })
    await user.type(await screen.findByLabelText('Search by name'), 'aidana s')
    server.use(
      http.post('*/api/v1/events/:eventId/check-ins', () => HttpResponse.error(), { once: true }),
    )
    await user.click(screen.getByRole('button', { name: 'Check in Aidana Serik' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('Aidana Serik: No connection')
    expect(screen.getByRole('button', { name: 'Check in Aidana Serik' })).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Try again' }))
    expect(await screen.findByText('Aidana Serik is checked in.')).toBeInTheDocument()
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Undo check-in of Aidana Serik' })).toHaveFocus()
  })

  it('takes a failure away with the next change', async () => {
    const { user } = openApp(attendance(songs), { as })
    await findChoice('88 with a seat')
    server.use(
      http.post('*/api/v1/events/:eventId/check-ins', () => HttpResponse.error(), { once: true }),
    )
    const [first, second] = checkInButtons()
    await user.click(first!)
    await screen.findByRole('alert')
    await user.click(second!)

    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
    expect(await findChoice('1 came')).toBeInTheDocument()
  })

  it('takes the next person while a check-in is still on its way', async () => {
    const answer = gate()
    const { user } = openApp(attendance(songs), { as })
    await findChoice('88 with a seat')
    server.use(
      http.post('*/api/v1/events/:eventId/check-ins', async () => void (await answer.opened)),
    )
    const requests = recordRequests()
    const [first, second] = checkInButtons()

    await user.click(first!)
    await user.click(second!)
    // A second tap on the one still waiting is not a second request.
    await user.click(second!)
    answer.open()

    expect(await findChoice('2 came')).toBeInTheDocument()
    expect(requests.filter((r) => r.line.startsWith('POST'))).toHaveLength(2)
  })

  it('says when the list on screen may be old', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    openApp(attendance(songs), { as })
    await findChoice('88 with a seat')
    server.use(http.get('*/api/v1/events/:eventId/attendees', () => HttpResponse.error()))
    await act(() => vi.advanceTimersByTimeAsync(8000))

    expect(await screen.findByText(/this list may be old/)).toBeInTheDocument()
  })
})

describe('the attendance list under a finger', () => {
  it('keeps a row in “not yet” after its person came, until the number is chosen again', async () => {
    const { user } = openApp(attendance(moot), { as })
    await user.click(await findChoice('8 not yet'))
    const names = rows().map(nameIn)

    await user.click(checkInButtons()[0]!)
    await findChoice('7 not yet')
    expect(rows().map(nameIn)).toEqual(names)
    expect(rows()[0]).toHaveTextContent(/Came at \d\d:\d\d/)

    await user.click(choice('7 not yet'))
    expect(rows().map(nameIn)).toEqual(names.slice(1))
  })

  it('keeps the row of someone let in at the door meanwhile', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const { user, backend } = openApp(attendance(moot), { as })
    await user.click(await findChoice('8 not yet'))
    const names = rows().map(nameIn)

    backend.checkIn(moot, { registrationId: missing(backend).registrationId })
    await act(() => vi.advanceTimersByTimeAsync(6000))

    expect(await findChoice('7 not yet')).toBeChecked()
    expect(rows().map(nameIn)).toEqual(names)
    expect(checkInButtons()).toHaveLength(7)
  })

  it('keeps everyone in “came” while it is shown, and takes in those who arrive', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const { user, backend } = openApp(attendance(moot), { as })
    await user.click(await findChoice('14 came'))

    await user.click(screen.getAllByRole('button', { name: /^Undo/ })[0]!)
    await findChoice('13 came')
    expect(rows()).toHaveLength(14)
    expect(checkInButtons()).toHaveLength(1)

    const late = backend.attendees(moot).filter((p) => p.status === 'confirmed' && !p.checkedInAt)
    // Not the one just undone, who has a row already.
    const arrival = late.find((p) => !rows().some((row) => nameIn(row) === p.name))!
    backend.checkIn(moot, { registrationId: arrival.registrationId })
    await act(() => vi.advanceTimersByTimeAsync(6000))
    await findChoice('14 came')
    expect(rows()).toHaveLength(15)

    // One who joined the list this way stays in it too.
    await user.click(screen.getByRole('button', { name: `Undo check-in of ${arrival.name}` }))
    await findChoice('13 came')
    expect(rows()).toHaveLength(15)
  })
})

describe('searching the attendance list', () => {
  it('looks at everyone, then goes back to the number chosen before', async () => {
    const { user, backend } = openApp(attendance(moot), { as })
    await user.click(await findChoice('14 came'))
    const waiting = backend.attendees(moot).find((p) => p.status === 'waitlisted')!
    const search = field('Search by name')

    await user.type(search, waiting.name)
    expect(screen.getByRole('heading', { name: 'Waiting' })).toBeInTheDocument()
    expect(screen.getByText('1st in line')).toBeInTheDocument()
    for (const radio of screen.getAllByRole('radio')) expect(radio).not.toBeChecked()

    await user.clear(search)
    await user.type(search, missing(backend).name)
    expect(checkInButtons()).toHaveLength(1)

    await user.clear(search)
    expect(choice('14 came')).toBeChecked()
    expect(rows()).toHaveLength(14)
  })

  it('ends when a number is chosen, also the one chosen before', async () => {
    const { user } = openApp(attendance(moot), { as })
    await findChoice('22 with a seat')
    await user.type(field('Search by name'), 'zzz')
    await user.click(choice('22 with a seat'))

    expect(field('Search by name')).toHaveValue('')
    expect(rows()).toHaveLength(22)
  })

  it('selects what was typed when the field is returned to', async () => {
    const { user } = openApp(attendance(moot), { as })
    const search = await screen.findByLabelText<HTMLInputElement>('Search by name')
    await user.type(search, 'dana')
    await user.tab()
    act(() => search.focus())

    expect([search.selectionStart, search.selectionEnd]).toEqual([0, 4])
  })
})

const undoMine = () => screen.getByRole('button', { name: 'Undo check-in of Aidana Serik' })

/** The attendance list of the song evening, searched down to the demo person. */
async function findMe() {
  const app = openApp(attendance(songs), { as })
  await app.user.type(await screen.findByLabelText('Search by name'), 'aidana s')
  return app
}

describe('the keyboard on the attendance list', () => {
  it('goes on to Undo after a check-in, and back to “Check in” after an undo', async () => {
    const { user } = await findMe()
    screen.getByRole('button', { name: 'Check in Aidana Serik' }).focus()
    await user.keyboard('{Enter}')
    await screen.findByText('Aidana Serik is checked in.')
    expect(undoMine()).toHaveFocus()

    await user.keyboard('{Enter}')
    await screen.findByText('Aidana Serik is no longer checked in.')
    expect(screen.getByRole('button', { name: 'Check in Aidana Serik' })).toHaveFocus()
  })

  it('is left where it was when somebody is let in elsewhere', async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    const { backend } = await findMe()
    const me = backend.attendees(songs).find((p) => p.name === as)!
    backend.checkIn(songs, { registrationId: me.registrationId })
    await act(() => vi.advanceTimersByTimeAsync(6000))

    await waitFor(() => expect(undoMine()).toBeInTheDocument())
    expect(field('Search by name')).toHaveFocus()
  })
})

async function openOrganizers() {
  const app = openApp('/organize', { as })
  const club = await screen.findByRole('region', { name: 'Debate Club' })
  await app.user.click(await within(club).findByText('Organizers (2)', { selector: 'summary' }))
  return { ...app, club }
}

describe('removing organizers', () => {
  it('asks first, naming the person, then removes them', async () => {
    const { user, club, backend } = await openOrganizers()
    await user.click(within(club).getByRole('button', { name: 'Remove Нұрлан Әбдіғаппаров' }))

    let dialog = screen.getByRole('dialog', { name: 'Remove Нұрлан Әбдіғаппаров?' })
    await user.click(within(dialog).getByRole('button', { name: 'Keep them' }))
    expect(backend.getClub(debateClub).organizers).toHaveLength(2)

    await user.click(within(club).getByRole('button', { name: 'Remove Нұрлан Әбдіғаппаров' }))
    dialog = screen.getByRole('dialog')
    await user.click(within(dialog).getByRole('button', { name: 'Remove' }))

    expect(await screen.findByText('Removed Нұрлан Әбдіғаппаров.')).toBeInTheDocument()
    expect(backend.getClub(debateClub).organizers.map((o) => o.name)).toEqual(['Aidana Serik'])
    // The last one can't be removed.
    expect(within(club).queryByRole('button', { name: /^(Leave|Remove) / })).not.toBeInTheDocument()
    expect(within(club).getByText(/needs at least one organizer/)).toBeInTheDocument()
  })

  it('lets a person leave, says what is lost, and takes them off the club', async () => {
    const { user, club, router } = await openOrganizers()
    await user.click(within(club).getByRole('button', { name: 'Leave Debate Club' }))
    const dialog = screen.getByRole('dialog', { name: 'Leave Debate Club?' })
    expect(dialog).toHaveTextContent('Aidana Serik, you will lose access')
    await user.click(within(dialog).getByRole('button', { name: 'Leave the club' }))

    expect(await screen.findByText('You no longer organize Debate Club.')).toBeInTheDocument()
    expect(screen.queryByRole('region', { name: 'Debate Club' })).not.toBeInTheDocument()
    expect(screen.getByRole('region', { name: 'Домбыра үйірмесі' })).toBeInTheDocument()

    await act(() => router.navigate(`/organize/events/${debate}`))
    expect(
      await screen.findByRole('heading', { name: 'Only this club’s organizers can see this' }),
    ).toBeInTheDocument()
  })

  it('explains when they turn out to be the last organizer', async () => {
    const { user, club, backend } = await openOrganizers()
    // The other organizer left while this page was open.
    backend.state.clubs.find((c) => c.id === debateClub)!.organizerIds.pop()
    await user.click(within(club).getByRole('button', { name: 'Leave Debate Club' }))
    await user.click(screen.getByRole('button', { name: 'Leave the club' }))

    expect(await within(club).findByRole('alert')).toHaveTextContent('Add someone else first.')
    expect(screen.getByRole('region', { name: 'Debate Club' })).toBeInTheDocument()
  })
})

const dombyraClub = ids.club(2)

describe('the clubs page while it loads', () => {
  it('shows the clubs together, once every list of events has arrived', async () => {
    const answer = gate()
    const requests = recordRequests()
    openApp('/organize', { as })
    server.use(
      http.get(`*/api/v1/clubs/${dombyraClub}/events`, async () => void (await answer.opened)),
    )
    expect(await screen.findByText('Loading your clubs')).toBeInTheDocument()
    await waitFor(() => expect(requests.map((r) => r.line)).toHaveLength(4))

    // The other club's list has long arrived, but shown now it would jump when this one does.
    await act(() => new Promise((resolve) => setTimeout(resolve, 50)))
    expect(screen.queryByRole('region')).not.toBeInTheDocument()
    expect(screen.queryByLabelText('Club name')).not.toBeInTheDocument()

    answer.open()
    expect(await screen.findByRole('region', { name: 'Debate Club' })).toBeInTheDocument()
    expect(screen.getByRole('region', { name: 'Домбыра үйірмесі' })).toBeInTheDocument()
    expect(screen.queryByText('Loading your clubs')).not.toBeInTheDocument()
  })

  it('says under its own club that a list failed, and shows the others', async () => {
    openApp('/organize', { as })
    server.use(
      http.get(`*/api/v1/clubs/${dombyraClub}/events`, () =>
        errorResponse(400, 'invalid_request', 'That list could not be read.'),
      ),
    )

    const failed = await screen.findByRole('region', { name: 'Домбыра үйірмесі' })
    expect(within(failed).getByRole('alert')).toHaveTextContent('That list could not be read.')
    const fine = screen.getByRole('region', { name: 'Debate Club' })
    expect(within(fine).getByText('Moot court rehearsal')).toBeInTheDocument()
  })

  it('stays when a new club’s own list is still on its way', async () => {
    const answer = gate()
    const { user } = openApp('/organize', { as })
    await user.type(await screen.findByLabelText('Club name'), 'Robotics')
    server.use(http.get('*/api/v1/clubs/:clubId/events', async () => void (await answer.opened)))
    await user.click(screen.getByRole('button', { name: 'Create club' }))

    const added = await screen.findByRole('region', { name: 'Robotics' })
    expect(within(added).getByText('Loading events')).toBeInTheDocument()
    expect(screen.getByText('Moot court rehearsal')).toBeInTheDocument()
    expect(screen.queryByText('Loading your clubs')).not.toBeInTheDocument()
    answer.open()
    expect(await within(added).findByText(/No events yet/)).toBeInTheDocument()
  })
})

const debateSection = () => screen.findByRole('region', { name: 'Debate Club' })

describe('an event that is on now', () => {
  it('leads the list, with the door one tap away', async () => {
    openApp('/organize', { as })
    const club = await debateSection()
    await within(club).findByText('Moot court rehearsal')
    const [first] = within(club).getAllByRole('listitem')
    expect(first).toHaveTextContent('Moot court rehearsal')
    expect(within(first!).getByRole('link', { name: 'Scan at the door' })).toBeInTheDocument()
  })

  it('moves to the past ones when the door has been open long enough', async () => {
    openApp('/organize', {
      as,
      prepare: (backend) => {
        backend.state.events.find((e) => e.id === ids.event(9))!.startsAt = new Date(
          Date.now() - 7 * 60 * 60_000,
        ).toISOString()
      },
    })
    const club = await debateSection()
    const past = await within(club).findByText(/^Past and called off/, { selector: 'summary' })
    expect(past.parentElement).toHaveTextContent('Moot court rehearsal')
  })
})

describe('events that are over', () => {
  it('are put away, with their number showing', async () => {
    const { user } = openApp('/organize', { as })
    const club = await debateSection()
    const past = within(club).getByText('Past and called off (2)', { selector: 'summary' })
    expect(past.parentElement).not.toHaveAttribute('open')
    expect(past.parentElement).toHaveTextContent('Reading in the park')
    expect(past.parentElement).toHaveTextContent('English speaking practice')
    expect(past.parentElement).not.toHaveTextContent('Chess blitz')

    await user.click(past)
    expect(past.parentElement).toHaveAttribute('open')
  })
})

const busy = () => errorResponse(503, 'busy', 'busy', undefined, { 'Retry-After': '0' })

describe('a busy server', () => {
  it('is asked again when saving, without bothering the organizer', async () => {
    vi.spyOn(Math, 'random').mockReturnValue(0)
    let attempts = 0
    const { user, backend } = openApp(`/organize/events/${debate}/edit`, { as })
    server.use(
      http.patch(`*/api/v1/events/${debate}`, () => (++attempts === 1 ? busy() : undefined)),
    )
    const place = await screen.findByLabelText('Place')
    await user.clear(place)
    await user.type(place, 'Room 101')
    await user.click(screen.getByRole('button', { name: 'Save changes' }))

    expect(await screen.findByText('Saved.')).toBeInTheDocument()
    expect(attempts).toBe(2)
    expect(backend.state.events.find((e) => e.id === debate)!.location).toBe('Room 101')
  })

  it('leaves the event on, and says so, when it stays busy', async () => {
    vi.spyOn(Math, 'random').mockReturnValue(0)
    const { user, backend } = openApp(`/organize/events/${debate}/edit`, { as })
    server.use(http.post(`*/api/v1/events/${debate}/cancel`, busy))
    await user.click(await screen.findByRole('button', { name: 'Call off this event' }))
    await user.click(screen.getByRole('button', { name: 'Call it off' }))

    expect(await screen.findByRole('alert')).toHaveTextContent('nothing changed')
    expect(backend.state.events.find((e) => e.id === debate)!.cancelled).toBe(false)
  })
})

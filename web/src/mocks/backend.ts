/*
 * The API's rules in memory, close enough that every page and state can be seen
 * without it. The real rules live in the Go code; this only has to agree with
 * api/openapi.yaml.
 */
import type {
  Attendee,
  ClubWithOrganizers,
  EventChanges,
  EventInfo,
  Me,
  NewEvent,
  Registration,
  Ticket,
} from '../api/client'
import { uuid } from './seed'

export type MockUser = { id: string; name: string; username: string | null }
export type MockClub = { id: string; name: string; organizerIds: string[] }
export type MockEvent = {
  id: string
  clubId: string
  title: string
  description: string
  location: string
  startsAt: string
  capacity: number
  cancelled: boolean
}
export type MockRegistration = {
  id: string
  eventId: string
  userId: string
  status: 'confirmed' | 'waitlisted' | 'cancelled'
  queue: number
  ticketCode: string
  registeredAt: string
  checkedInAt: string | null
}
export type MockState = {
  users: MockUser[]
  clubs: MockClub[]
  events: MockEvent[]
  registrations: MockRegistration[]
  sessionUserId: string | null
  sequence: number
}

export class MockError extends Error {
  readonly status: number
  readonly code: string
  readonly fields: Record<string, string> | undefined
  constructor(status: number, code: string, message: string, fields?: Record<string, string>) {
    super(message)
    this.status = status
    this.code = code
    this.fields = fields
  }
}

/** Every run of white space as one space, as the server stores names, titles and places. */
const oneLine = (text: string) => text.replace(/\s+/g, ' ').trim()

const conflict = (code: string, message: string) => new MockError(409, code, message)
const missing = (code: string, message: string) => new MockError(404, code, message)
const invalid = (fields: Record<string, string>) =>
  new MockError(422, 'validation_failed', 'Some fields need another look.', fields)

export class MockBackend {
  state: MockState

  constructor(state: MockState) {
    this.state = state
  }

  private next() {
    return ++this.state.sequence
  }

  private user(id: string) {
    return this.state.users.find((u) => u.id === id)!
  }

  private signedIn(): MockUser {
    const id = this.state.sessionUserId
    if (!id) throw new MockError(401, 'unauthenticated', 'Log in first.')
    return this.user(id)
  }

  private event(id: string): MockEvent {
    const event = this.state.events.find((e) => e.id === id)
    if (!event) throw missing('event_not_found', 'There is no such event.')
    return event
  }

  private club(id: string): MockClub {
    const club = this.state.clubs.find((c) => c.id === id)
    if (!club) throw missing('club_not_found', 'There is no such club.')
    return club
  }

  private organizing(clubId: string): MockClub {
    const user = this.signedIn()
    const club = this.club(clubId)
    if (!club.organizerIds.includes(user.id)) {
      throw new MockError(403, 'forbidden', 'Only the club’s organizers may do this.')
    }
    return club
  }

  private started(event: MockEvent) {
    return Date.parse(event.startsAt) <= Date.now()
  }

  private status(event: MockEvent): EventInfo['status'] {
    return event.cancelled ? 'cancelled' : this.started(event) ? 'started' : 'upcoming'
  }

  private live(eventId: string) {
    return this.state.registrations.filter((r) => r.eventId === eventId && r.status !== 'cancelled')
  }

  private waiting(eventId: string) {
    return this.live(eventId)
      .filter((r) => r.status === 'waitlisted')
      .sort((a, b) => a.queue - b.queue)
  }

  private taken(eventId: string) {
    return this.live(eventId).filter((r) => r.status === 'confirmed').length
  }

  private position(registration: MockRegistration) {
    return registration.status === 'waitlisted'
      ? this.waiting(registration.eventId).indexOf(registration) + 1
      : null
  }

  private registrationView(registration: MockRegistration): Registration {
    return {
      id: registration.id,
      eventId: registration.eventId,
      status: registration.status === 'confirmed' ? 'confirmed' : 'waitlisted',
      waitlistPosition: this.position(registration),
      ticketCode: registration.status === 'confirmed' ? registration.ticketCode : null,
      registeredAt: registration.registeredAt,
      checkedInAt: registration.checkedInAt,
    }
  }

  private attendee(registration: MockRegistration): Attendee {
    const user = this.user(registration.userId)
    return {
      registrationId: registration.id,
      name: user.name,
      telegramUsername: user.username,
      status: registration.status === 'confirmed' ? 'confirmed' : 'waitlisted',
      waitlistPosition: this.position(registration),
      registeredAt: registration.registeredAt,
      checkedInAt: registration.checkedInAt,
    }
  }

  private clubRef(id: string) {
    const club = this.club(id)
    return { id: club.id, name: club.name }
  }

  private mine(eventId: string) {
    return this.live(eventId).find((r) => r.userId === this.state.sessionUserId)
  }

  private view(event: MockEvent): EventInfo {
    const mine = this.mine(event.id)
    const userId = this.state.sessionUserId
    return {
      id: event.id,
      club: this.clubRef(event.clubId),
      title: event.title,
      description: event.description,
      location: event.location,
      startsAt: event.startsAt,
      status: this.status(event),
      capacity: event.capacity,
      confirmedCount: this.taken(event.id),
      waitlistCount: this.waiting(event.id).length,
      myRegistration: mine ? this.registrationView(mine) : null,
      canManage: userId !== null && this.club(event.clubId).organizerIds.includes(userId),
    }
  }

  me(): Me {
    const user = this.signedIn()
    return {
      id: user.id,
      name: user.name,
      telegramUsername: user.username,
      clubs: this.state.clubs
        .filter((c) => c.organizerIds.includes(user.id))
        .map((c) => ({ id: c.id, name: c.name }))
        .sort((a, b) => a.name.localeCompare(b.name)),
    }
  }

  private cleanName(typed: string) {
    const name = oneLine(typed)
    if (name.length < 1 || name.length > 100) {
      throw invalid({ name: 'Use between 1 and 100 characters.' })
    }
    return name
  }

  devLogin(typed: string): Me {
    const name = this.cleanName(typed)
    let user = this.state.users.find((u) => u.name === name)
    if (!user) {
      user = { id: uuid('0a0a0a0a', this.next()), name, username: null }
      this.state.users.push(user)
    }
    this.state.sessionUserId = user.id
    return this.me()
  }

  logout() {
    this.state.sessionUserId = null
  }

  rename(name: string): Me {
    const user = this.signedIn()
    user.name = this.cleanName(name)
    return this.me()
  }

  listEvents(cursor: string | null, limit = 50) {
    const upcoming = this.state.events
      .filter((e) => this.status(e) === 'upcoming')
      .sort((a, b) => a.startsAt.localeCompare(b.startsAt))
    const from = Number(cursor ?? 0)
    return {
      items: upcoming.slice(from, from + limit).map((e) => this.view(e)),
      nextCursor: from + limit < upcoming.length ? String(from + limit) : null,
    }
  }

  getEvent(id: string): EventInfo {
    return this.view(this.event(id))
  }

  register(eventId: string): { registration: Registration; created: boolean } {
    const user = this.signedIn()
    const event = this.event(eventId)
    const existing = this.mine(eventId)
    if (existing) return { registration: this.registrationView(existing), created: false }
    if (event.cancelled) throw conflict('event_cancelled', 'This event was called off.')
    if (this.started(event)) {
      throw conflict('event_started', 'Registration closed when the event started.')
    }
    const registration = this.add(event, user.id)
    return { registration: this.registrationView(registration), created: true }
  }

  private add(event: MockEvent, userId: string): MockRegistration {
    const sequence = this.next()
    const registration: MockRegistration = {
      id: uuid('4e4e4e4e', sequence),
      eventId: event.id,
      userId,
      status: this.taken(event.id) < event.capacity ? 'confirmed' : 'waitlisted',
      queue: sequence,
      ticketCode: uuid('7e57c0de', sequence),
      registeredAt: new Date().toISOString(),
      checkedInAt: null,
    }
    this.state.registrations.push(registration)
    return registration
  }

  private promote(event: MockEvent) {
    let free = event.capacity - this.taken(event.id)
    for (const registration of this.waiting(event.id)) {
      if (free-- <= 0) break
      registration.status = 'confirmed'
    }
  }

  cancelRegistration(eventId: string) {
    this.signedIn()
    const event = this.event(eventId)
    const registration = this.mine(eventId)
    if (!registration) throw missing('not_registered', 'You aren’t registered.')
    if (event.cancelled) throw conflict('event_cancelled', 'This event was called off.')
    if (this.started(event)) throw conflict('event_started', 'The event has started.')
    if (registration.checkedInAt) throw conflict('already_checked_in', 'You are already inside.')
    registration.status = 'cancelled'
    this.promote(event)
  }

  myRegistrations(): Ticket[] {
    const user = this.signedIn()
    const now = Date.now()
    return this.state.registrations
      .filter((r) => r.userId === user.id && r.status !== 'cancelled')
      .map((r) => {
        const event = this.event(r.eventId)
        return {
          registration: this.registrationView(r),
          event: {
            id: event.id,
            title: event.title,
            club: this.clubRef(event.clubId),
            location: event.location,
            startsAt: event.startsAt,
            status: this.status(event),
          },
        }
      })
      .sort((a, b) => {
        const [first, second] = [Date.parse(a.event.startsAt), Date.parse(b.event.startsAt)]
        if (first > now !== second > now) return first > now ? -1 : 1
        return first > now ? first - second : second - first
      })
      .slice(0, 100)
  }

  attendees(eventId: string): Attendee[] {
    const event = this.event(eventId)
    this.organizing(event.clubId)
    const seated = this.live(eventId)
      .filter((r) => r.status === 'confirmed')
      .map((r) => this.attendee(r))
      .sort((a, b) => a.name.localeCompare(b.name))
    return [...seated, ...this.waiting(eventId).map((r) => this.attendee(r))]
  }

  checkIn(eventId: string, body: { ticketCode?: string; registrationId?: string }) {
    this.signedIn()
    const event = this.event(eventId)
    this.organizing(event.clubId)
    const registration = this.state.registrations.find((r) =>
      body.ticketCode
        ? r.ticketCode === body.ticketCode.toLowerCase()
        : r.id === body.registrationId,
    )
    if (!registration) throw missing('ticket_not_found', 'There is no such ticket.')
    if (registration.eventId !== eventId) {
      throw conflict('ticket_for_another_event', 'This ticket is for another event.')
    }
    if (registration.status === 'cancelled') {
      throw conflict('registration_cancelled', 'This seat was given up.')
    }
    if (registration.status === 'waitlisted') {
      throw conflict('on_waitlist', 'This person is still waiting.')
    }
    if (event.cancelled) throw conflict('event_cancelled', 'This event was called off.')
    const already = registration.checkedInAt !== null
    registration.checkedInAt ??= new Date().toISOString()
    return {
      result: already ? ('already_checked_in' as const) : ('checked_in' as const),
      attendee: this.attendee(registration),
    }
  }

  undoCheckIn(eventId: string, registrationId: string) {
    const event = this.event(eventId)
    this.organizing(event.clubId)
    const registration = this.live(eventId).find((r) => r.id === registrationId)
    if (registration) registration.checkedInAt = null
  }

  createClub(name: string) {
    const user = this.signedIn()
    const tidy = oneLine(name)
    if (tidy.length < 2 || tidy.length > 80) {
      throw invalid({ name: 'Use between 2 and 80 characters.' })
    }
    if (this.state.clubs.some((c) => c.name.toLowerCase() === tidy.toLowerCase())) {
      throw conflict('club_name_taken', 'A club with this name already exists.')
    }
    if (this.state.clubs.filter((c) => c.organizerIds[0] === user.id).length >= 5) {
      throw conflict('too_many_clubs', 'You already have 5 clubs.')
    }
    const club = { id: uuid('c1c1c1c1', this.next()), name: tidy, organizerIds: [user.id] }
    this.state.clubs.push(club)
    return { id: club.id, name: club.name }
  }

  private clubView(club: MockClub): ClubWithOrganizers {
    return {
      id: club.id,
      name: club.name,
      organizers: club.organizerIds.map((id) => {
        const user = this.user(id)
        return { id, name: user.name, telegramUsername: user.username }
      }),
    }
  }

  getClub(clubId: string): ClubWithOrganizers {
    return this.clubView(this.organizing(clubId))
  }

  removeOrganizer(clubId: string, userId: string): ClubWithOrganizers {
    const club = this.organizing(clubId)
    if (club.organizerIds.includes(userId)) {
      if (club.organizerIds.length === 1) {
        throw conflict('last_organizer', 'A club needs at least one organizer.')
      }
      club.organizerIds = club.organizerIds.filter((id) => id !== userId)
    }
    return this.clubView(club)
  }

  addOrganizer(clubId: string, username: string): ClubWithOrganizers {
    const club = this.organizing(clubId)
    const wanted = username
      .trim()
      .replace(/^(https:\/\/)?(t\.me\/)?@?/, '')
      .toLowerCase()
    if (!wanted) throw invalid({ telegramUsername: 'Type a username.' })
    const user = this.state.users.find((u) => u.username?.toLowerCase() === wanted)
    if (!user) throw missing('user_not_found', 'Nobody has that username.')
    if (!club.organizerIds.includes(user.id)) club.organizerIds.push(user.id)
    return this.getClub(clubId)
  }

  clubEvents(clubId: string): EventInfo[] {
    this.organizing(clubId)
    return this.state.events
      .filter((e) => e.clubId === clubId)
      .sort((a, b) => b.startsAt.localeCompare(a.startsAt))
      .slice(0, 200)
      .map((e) => this.view(e))
  }

  private cleanFields<Fields extends EventChanges>(sent: Fields): Fields {
    const clean = { ...sent }
    if (clean.title !== undefined) clean.title = oneLine(clean.title)
    if (clean.description !== undefined) clean.description = clean.description.trim()
    if (clean.location !== undefined) clean.location = oneLine(clean.location)
    return clean
  }

  private checkFields(changes: EventChanges) {
    const fields: Record<string, string> = {}
    const { title, description, location, startsAt, capacity } = changes
    if (title !== undefined && (title.length < 3 || title.length > 120)) {
      fields.title = 'Use between 3 and 120 characters.'
    }
    if (description !== undefined && description.length > 4000) {
      fields.description = 'Use at most 4000 characters.'
    }
    if (location !== undefined && (location.length < 2 || location.length > 200)) {
      fields.location = 'Use between 2 and 200 characters.'
    }
    if (startsAt !== undefined && !(Date.parse(startsAt) > Date.now())) {
      fields.startsAt = 'Choose a time in the future.'
    }
    if (
      capacity !== undefined &&
      !(Number.isInteger(capacity) && capacity >= 1 && capacity <= 10_000)
    ) {
      fields.capacity = 'Between 1 and 10,000 seats.'
    }
    if (Object.keys(fields).length > 0) throw invalid(fields)
  }

  createEvent(clubId: string, sent: NewEvent): EventInfo {
    this.organizing(clubId)
    const body = this.cleanFields(sent)
    this.checkFields(body)
    const event: MockEvent = {
      description: '',
      ...body,
      id: uuid('e0e0e0e0', this.next()),
      clubId,
      cancelled: false,
    }
    this.state.events.push(event)
    return this.view(event)
  }

  updateEvent(eventId: string, sent: EventChanges): EventInfo {
    const event = this.event(eventId)
    this.organizing(event.clubId)
    if (event.cancelled) throw conflict('event_cancelled', 'This event was called off.')
    if (this.started(event)) throw conflict('event_started', 'The event has started.')
    const changes = this.cleanFields(sent)
    this.checkFields(changes)
    if (changes.capacity !== undefined && changes.capacity < this.taken(eventId)) {
      throw conflict('capacity_below_confirmed', 'More seats than that are already given.')
    }
    Object.assign(event, changes)
    this.promote(event)
    return this.view(event)
  }

  cancelEvent(eventId: string): EventInfo {
    const event = this.event(eventId)
    this.organizing(event.clubId)
    if (!event.cancelled && this.started(event)) {
      throw conflict('event_started', 'The event has started.')
    }
    event.cancelled = true
    return this.view(event)
  }

  /** Someone else registers or gives up, so that numbers move while you watch. */
  simulate() {
    const open = this.state.events.filter((e) => this.status(e) === 'upcoming')
    const event = open[Math.floor(Math.random() * open.length)]
    if (!event) return
    const others = this.live(event.id).filter((r) => r.userId !== this.state.sessionUserId)
    if (Math.random() < 0.25 && others.length > 0) {
      others[Math.floor(Math.random() * others.length)]!.status = 'cancelled'
      this.promote(event)
      return
    }
    const newcomer = this.state.users[2 + Math.floor(Math.random() * 1000)]!
    if (!this.live(event.id).some((r) => r.userId === newcomer.id)) this.add(event, newcomer.id)
  }
}

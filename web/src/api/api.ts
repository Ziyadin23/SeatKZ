import {
  ApiError,
  errorCode,
  http,
  send,
  type CheckInRequest,
  type EventChanges,
  type Me,
  type NewEvent,
} from './client'

const data = <T>(result: { data: T }) => result.data

const inEvent = (eventId: string) => ({ params: { path: { eventId } } })
const inClub = (clubId: string) => ({ params: { path: { clubId } } })

export const getConfig = () => send(http.GET('/config')).then(data)

/** `null` means nobody is logged in, which is an answer and not a failure. */
export async function getMe(): Promise<Me | null> {
  try {
    return (await send(http.GET('/me'))).data
  } catch (error) {
    if (errorCode(error) === 'unauthenticated') return null
    throw error
  }
}

export const devLogin = (name: string) =>
  send(http.POST('/auth/dev-login', { body: { name } })).then(data)
export const logout = () => send(http.POST('/auth/logout')).then(data)
export const updateName = (name: string) => send(http.PATCH('/me', { body: { name } })).then(data)

export const listMyRegistrations = () =>
  send(http.GET('/me/registrations')).then((result) => result.data.items)

export const listEvents = (cursor: string | undefined) =>
  send(http.GET('/events', { params: { query: { cursor } } })).then(data)
export const getEvent = (eventId: string) =>
  send(http.GET('/events/{eventId}', inEvent(eventId))).then(data)

export async function register(eventId: string) {
  const result = await send(http.POST('/events/{eventId}/registration', inEvent(eventId)))
  return { registration: result.data, created: result.status === 201 }
}

export async function giveUp(eventId: string): Promise<void> {
  try {
    await send(http.DELETE('/events/{eventId}/registration', inEvent(eventId)))
  } catch (error) {
    // Already gone, for example after a repeated tap: that is what was asked for.
    if (errorCode(error) !== 'not_registered') throw error
  }
}

export const listAttendees = (eventId: string) =>
  send(http.GET('/events/{eventId}/attendees', inEvent(eventId))).then(
    (result) => result.data.items,
  )

export const checkIn = (eventId: string, body: CheckInRequest, signal?: AbortSignal) =>
  send(http.POST('/events/{eventId}/check-ins', { ...inEvent(eventId), body, signal })).then(data)

export const undoCheckIn = (eventId: string, registrationId: string) =>
  send(
    http.DELETE('/events/{eventId}/check-ins/{registrationId}', {
      params: { path: { eventId, registrationId } },
    }),
  ).then(data)

export const createClub = (name: string) => send(http.POST('/clubs', { body: { name } })).then(data)
export const getClub = (clubId: string) =>
  send(http.GET('/clubs/{clubId}', inClub(clubId))).then(data)
export const addOrganizer = (clubId: string, telegramUsername: string) =>
  send(
    http.POST('/clubs/{clubId}/organizers', { ...inClub(clubId), body: { telegramUsername } }),
  ).then(data)

export const removeOrganizer = (clubId: string, userId: string) =>
  send(
    http.DELETE('/clubs/{clubId}/organizers/{userId}', {
      params: { path: { clubId, userId } },
    }),
  ).then(data)

export const listClubEvents = (clubId: string) =>
  send(http.GET('/clubs/{clubId}/events', inClub(clubId))).then((result) => result.data.items)
export const createEvent = (clubId: string, body: NewEvent) =>
  send(http.POST('/clubs/{clubId}/events', { ...inClub(clubId), body })).then(data)
export const updateEvent = (eventId: string, body: EventChanges) =>
  send(http.PATCH('/events/{eventId}', { ...inEvent(eventId), body })).then(data)
export const cancelEvent = (eventId: string) =>
  send(http.POST('/events/{eventId}/cancel', inEvent(eventId))).then(data)

export { ApiError, errorCode }

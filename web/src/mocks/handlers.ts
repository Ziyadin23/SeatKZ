import { delay, http, HttpResponse, type HttpResponseResolver } from 'msw'
import type { CheckInRequest, Config, EventChanges, NewEvent } from '../api/client'
import { MockBackend, MockError } from './backend'
import { UTC_OFFSET_MINUTES, ZONE } from './seed'

export const mockConfig: Config = {
  telegramLogin: true,
  devLogin: true,
  botUsername: 'seatkz_demo_bot',
  timezone: ZONE,
  utcOffsetMinutes: UTC_OFFSET_MINUTES,
}

type Options = { latency?: number; changed?: () => void }

export function errorResponse(
  status: number,
  code: string,
  message = code,
  fields?: Record<string, string>,
  headers?: Record<string, string>,
) {
  return HttpResponse.json({ error: { code, message, fields } }, { status, headers })
}

export function createHandlers(backend: () => MockBackend, options: Options = {}) {
  type Info = Parameters<HttpResponseResolver>[0]

  const route =
    (answer: (info: Info, params: Record<string, string>) => unknown, status = 200) =>
    async (info: Info) => {
      if (options.latency) await delay(options.latency)
      try {
        const body = await answer(info, info.params as Record<string, string>)
        if (info.request.method !== 'GET') options.changed?.()
        if (body instanceof Response) return body
        return body === undefined
          ? new HttpResponse(null, { status: 204 })
          : HttpResponse.json(body as object, { status })
      } catch (error) {
        if (!(error instanceof MockError)) throw error
        return errorResponse(error.status, error.code, error.message, error.fields)
      }
    }

  const body = <T>({ request }: Info) => request.json() as Promise<T>
  const api = '*/api/v1'

  return [
    http.get(
      `${api}/config`,
      route(() => mockConfig),
    ),
    http.post(
      `${api}/auth/dev-login`,
      route(async (info) => backend().devLogin((await body<{ name: string }>(info)).name)),
    ),
    http.post(
      `${api}/auth/logout`,
      route(() => backend().logout()),
    ),
    http.get(
      `${api}/me`,
      route(() => backend().me()),
    ),
    http.patch(
      `${api}/me`,
      route(async (info) => backend().rename((await body<{ name: string }>(info)).name)),
    ),
    http.get(
      `${api}/me/registrations`,
      route(() => ({ items: backend().myRegistrations() })),
    ),
    http.get(
      `${api}/events`,
      route(({ request }) => backend().listEvents(new URL(request.url).searchParams.get('cursor'))),
    ),
    http.get(
      `${api}/events/:eventId`,
      route((_, p) => backend().getEvent(p.eventId!)),
    ),
    http.patch(
      `${api}/events/:eventId`,
      route(async (info, p) => backend().updateEvent(p.eventId!, await body<EventChanges>(info))),
    ),
    http.post(
      `${api}/events/:eventId/cancel`,
      route((_, p) => backend().cancelEvent(p.eventId!)),
    ),
    http.post(
      `${api}/events/:eventId/registration`,
      route((_, p) => {
        const { registration, created } = backend().register(p.eventId!)
        return HttpResponse.json(registration, { status: created ? 201 : 200 })
      }),
    ),
    http.delete(
      `${api}/events/:eventId/registration`,
      route((_, p) => backend().cancelRegistration(p.eventId!)),
    ),
    http.get(
      `${api}/events/:eventId/attendees`,
      route((_, p) => ({ items: backend().attendees(p.eventId!) })),
    ),
    http.post(
      `${api}/events/:eventId/check-ins`,
      route(async (info, p) => backend().checkIn(p.eventId!, await body<CheckInRequest>(info))),
    ),
    http.delete(
      `${api}/events/:eventId/check-ins/:registrationId`,
      route((_, p) => backend().undoCheckIn(p.eventId!, p.registrationId!)),
    ),
    http.post(
      `${api}/clubs`,
      route(async (info) => backend().createClub((await body<{ name: string }>(info)).name), 201),
    ),
    http.get(
      `${api}/clubs/:clubId`,
      route((_, p) => backend().getClub(p.clubId!)),
    ),
    http.post(
      `${api}/clubs/:clubId/organizers`,
      route(async (info, p) => {
        const { telegramUsername } = await body<{ telegramUsername: string }>(info)
        return backend().addOrganizer(p.clubId!, telegramUsername)
      }),
    ),
    http.delete(
      `${api}/clubs/:clubId/organizers/:userId`,
      route((_, p) => backend().removeOrganizer(p.clubId!, p.userId!)),
    ),
    http.get(
      `${api}/clubs/:clubId/events`,
      route((_, p) => ({ items: backend().clubEvents(p.clubId!) })),
    ),
    http.post(
      `${api}/clubs/:clubId/events`,
      route(async (info, p) => backend().createEvent(p.clubId!, await body<NewEvent>(info)), 201),
    ),
  ]
}

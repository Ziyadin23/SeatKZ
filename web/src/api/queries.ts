import {
  infiniteQueryOptions,
  MutationCache,
  QueryCache,
  QueryClient,
  queryOptions,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query'
import * as api from './api'
import { ApiError, errorCode, type EventInfo, type Me } from './client'

export const keys = {
  config: ['config'] as const,
  me: ['me'] as const,
  events: ['events'] as const,
  event: (eventId: string) => ['event', eventId] as const,
  tickets: ['tickets'] as const,
  attendees: (eventId: string) => ['attendees', eventId] as const,
  club: (clubId: string) => ['club', clubId] as const,
  clubEvents: (clubId: string) => ['club-events', clubId] as const,
}

export function createQueryClient(): QueryClient {
  // A session can end while the page is open. Whatever noticed it, show logged out.
  // So can a place among a club's organizers: ask again which clubs are ours.
  const onError = (error: unknown) => {
    if (errorCode(error) === 'unauthenticated') client.setQueryData(keys.me, null)
    if (errorCode(error) === 'forbidden') void client.invalidateQueries({ queryKey: keys.me })
  }
  const client: QueryClient = new QueryClient({
    queryCache: new QueryCache({ onError }),
    mutationCache: new MutationCache({ onError }),
    defaultOptions: {
      queries: {
        staleTime: 2000,
        // Without this a request made while offline waits silently instead of failing.
        networkMode: 'always',
        retry: (failures, error) =>
          failures < 1 && error instanceof ApiError && (error.status === 0 || error.status >= 500),
      },
      mutations: { networkMode: 'always' },
    },
  })
  return client
}

export const configQuery = queryOptions({
  queryKey: keys.config,
  queryFn: api.getConfig,
  staleTime: Infinity,
  // It was asked for before the first render. If that failed, Root says so instead of asking again.
  retryOnMount: false,
})

export const meQuery = queryOptions({
  queryKey: keys.me,
  queryFn: api.getMe,
  staleTime: 60_000,
  // A session can end elsewhere, by logging out in another tab for one, and an open page would
  // go on treating the person as logged in. Both are paused while the tab is hidden.
  refetchInterval: 60_000,
  refetchOnWindowFocus: 'always',
})

export const useMe = () => useQuery(meQuery)

export const eventsQuery = infiniteQueryOptions({
  queryKey: keys.events,
  queryFn: ({ pageParam }) => api.listEvents(pageParam),
  initialPageParam: undefined as string | undefined,
  getNextPageParam: (page) => page.nextCursor ?? undefined,
  refetchInterval: 30_000,
})

export const EVENT_REFRESH_MS = 5000

export const eventQuery = (eventId: string) =>
  queryOptions({
    queryKey: keys.event(eventId),
    queryFn: () => api.getEvent(eventId),
    // Seats change while people look. TanStack pauses this while the tab is hidden.
    refetchInterval: (query) =>
      query.state.data?.status === 'upcoming' ? EVENT_REFRESH_MS : false,
  })

/* The lists hold each event whole. Of those that have this one, the last fetched knows most. */
function listedEvent(client: QueryClient, eventId: string) {
  let newest: { event: EventInfo; at: number } | undefined
  const look = (events: EventInfo[] | undefined, at: number) => {
    const event = events?.find((e) => e.id === eventId)
    if (event && at > (newest?.at ?? 0)) newest = { event, at }
  }
  const upcoming = client.getQueryState(eventsQuery.queryKey)
  look(
    upcoming?.data?.pages.flatMap((page) => page.items),
    upcoming?.dataUpdatedAt ?? 0,
  )
  for (const list of client.getQueryCache().findAll({ queryKey: ['club-events'] })) {
    look(list.state.data as EventInfo[] | undefined, list.state.dataUpdatedAt)
  }
  return newest
}

/** An event, shown at once when a list already has it. The route's loader asks for it again. */
export function useEvent(eventId: string) {
  const client = useQueryClient()
  return useQuery({
    ...eventQuery(eventId),
    // Only used while the event itself isn't in the cache, so it never covers anything newer.
    initialData: () => listedEvent(client, eventId)?.event,
    initialDataUpdatedAt: () => listedEvent(client, eventId)?.at,
  })
}

/* For the edit form, which starts from what it is given and stays with it. So each visit asks
 * the server, never the cache, and then nothing refreshes it by itself. The key is below the
 * event's, so that invalidating the event after a failed save reaches it. */
export const eventToEditQuery = (eventId: string) =>
  queryOptions({
    queryKey: [...keys.event(eventId), 'edit'],
    queryFn: () => api.getEvent(eventId),
    gcTime: 0,
    refetchOnWindowFocus: false,
  })

export const ticketsQuery = queryOptions({
  queryKey: keys.tickets,
  queryFn: api.listMyRegistrations,
  refetchInterval: 15_000,
})

export const attendeesQuery = (eventId: string) =>
  queryOptions({
    queryKey: keys.attendees(eventId),
    queryFn: () => api.listAttendees(eventId),
    refetchInterval: EVENT_REFRESH_MS,
  })

export const clubQuery = (clubId: string) =>
  queryOptions({ queryKey: keys.club(clubId), queryFn: () => api.getClub(clubId) })

export const clubEventsQuery = (clubId: string) =>
  queryOptions({ queryKey: keys.clubEvents(clubId), queryFn: () => api.listClubEvents(clubId) })

/** Drops what was fetched while we could still run this club. */
export function forgetClub(client: QueryClient, clubId: string): void {
  client.setQueryData<Me | null>(
    keys.me,
    (me) => me && { ...me, clubs: me.clubs.filter((club) => club.id !== clubId) },
  )
  client.removeQueries({ queryKey: keys.club(clubId) })
  client.removeQueries({ queryKey: keys.clubEvents(clubId) })
  // Attendance lists, and events that still say we may manage them.
  client.removeQueries({ queryKey: ['attendees'] })
  client.removeQueries({ queryKey: ['event'] })
  client.removeQueries({ queryKey: keys.events })
  void client.invalidateQueries({ queryKey: keys.me })
}

/** Drops everything that belonged to whoever was logged in before. */
export async function forgetPrivateData(client: QueryClient): Promise<void> {
  await client.cancelQueries()
  client.removeQueries({ predicate: (query) => query.queryKey[0] !== keys.config[0] })
}

/** The list of upcoming events has its own copy of each one. This puts a newer one in its
 * place, so that the list is right on going back, before it has been asked for again. */
export function putEventInList(client: QueryClient, event: EventInfo): void {
  client.setQueryData(
    eventsQuery.queryKey,
    (list) =>
      list && {
        ...list,
        pages: list.pages.map((page) => ({
          ...page,
          items: page.items.map((old) => (old.id === event.id ? event : old)),
        })),
      },
  )
}

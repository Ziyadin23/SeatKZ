import { useInfiniteQuery } from '@tanstack/react-query'
import { useCallback, useRef, ViewTransition, type Ref } from 'react'
import { Link } from 'react-router'
import type { EventInfo } from '../api/client'
import { eventsQuery, useMe } from '../api/queries'
import { useConfig } from '../app/config'
import { SeatRow } from '../components/SeatRow'
import { button, ErrorText, link, LoadFailed, Loading } from '../components/ui'
import { dayKey, formatDay, formatTime, relativeDay } from '../lib/time'
import { usePageTitle } from '../lib/usePageTitle'

function byDay(events: EventInfo[], timeZone: string) {
  const days: { key: string; events: EventInfo[] }[] = []
  for (const event of events) {
    const key = dayKey(event.startsAt, timeZone)
    const last = days.at(-1)
    if (last?.key === key) last.events.push(event)
    else days.push({ key, events: [event] })
  }
  return days
}

export function Home() {
  usePageTitle('Upcoming events')
  const { timezone } = useConfig()
  const events = useInfiniteQuery(eventsQuery)
  const me = useMe()
  const all = events.data?.pages.flatMap((page) => page.items) ?? []
  // What stands above the list depends on who is looking. A list drawn before that answer would
  // be pushed down by the introduction. An answer that failed counts too.
  const settled = !events.isPending && me.isFetched

  // "Show later events" goes away with the last of them. If it had the focus, the first event
  // that came takes it, or a keyboard would be left nowhere.
  const firstOfLastPage = events.data?.pages.at(-1)?.items[0]?.id
  const arrival = useRef<HTMLAnchorElement>(null)
  const handOn = useCallback((control: HTMLButtonElement | null) => {
    return () => {
      // Moved once React has finished, when the new events are there.
      if (document.activeElement === control) queueMicrotask(() => arrival.current?.focus())
    }
  }, [])

  return (
    <div className="pb-10">
      <h1 className="sr-only">Upcoming events</h1>
      {me.data === null && (
        <p className="max-w-prose pt-4 text-lg">
          University clubs publish their events here, you register on this site or in Telegram, and
          your QR code gets you in at the door.
        </p>
      )}
      {!settled ? (
        <Loading what="events" />
      ) : (
        <>
          {events.isError && !events.data && (
            <LoadFailed error={events.error} onRetry={() => void events.refetch()} />
          )}
          {events.data && all.length === 0 && (
            <div className="max-w-prose space-y-2 py-10">
              <p className="text-xl font-bold">No events are coming up</p>
              <p>
                New ones appear here as soon as a club publishes them. If you run a club,{' '}
                <Link className={link} to="/organize">
                  publish an event
                </Link>
                .
              </p>
            </div>
          )}

          {/* Air between the header and the first rule on a wide screen. */}
          <div className="lg:pt-6">
            {byDay(all, timezone).map((day) => {
              const first = day.events[0]!.startsAt
              // From the last answer, so "Tomorrow" doesn't survive midnight in an open tab.
              const near = relativeDay(first, timezone, new Date(events.dataUpdatedAt))
              return (
                <section
                  key={day.key}
                  className="lg:grid lg:grid-cols-[13rem_minmax(0,1fr)] lg:gap-x-8"
                >
                  {/* Stays in sight while its day scrolls past. */}
                  <h2 className="sticky top-0 z-10 border-b-2 border-ink bg-ground pt-5 pb-2 text-base font-bold lg:self-start lg:border-b-0 lg:border-t-2 lg:pt-4">
                    {near && <span className="block text-2xl">{near}</span>}
                    {formatDay(first, timezone)}
                  </h2>
                  <ul className="divide-y divide-ink/15 lg:border-t-2 lg:border-ink">
                    {day.events.map((event) => (
                      <li key={event.id}>
                        <EventRow
                          ref={event.id === firstOfLastPage ? arrival : undefined}
                          event={event}
                          timeZone={timezone}
                        />
                      </li>
                    ))}
                  </ul>
                </section>
              )
            })}
          </div>

          {events.isFetchNextPageError && <ErrorText>{events.error.message}</ErrorText>}
          {/* The button keeps its words, and so its width, while it waits: it only dims and
              pulses. This says it to a screen reader. */}
          <p role="status" className="sr-only">
            {events.isFetchingNextPage && 'Loading later events'}
          </p>
          {events.hasNextPage && (
            <button
              ref={handOn}
              type="button"
              className={`${button.secondary} mt-6`}
              aria-disabled={events.isFetchingNextPage}
              onClick={() => {
                // A second press would ask all over again.
                if (!events.isFetchingNextPage) void events.fetchNextPage()
              }}
            >
              Show later events
            </button>
          )}
        </>
      )}
    </div>
  )
}

type EventRowProps = { event: EventInfo; timeZone: string; ref?: Ref<HTMLAnchorElement> }

function EventRow({ event, timeZone, ref }: EventRowProps) {
  return (
    <Link
      ref={ref}
      to={`/events/${event.id}`}
      // The margin keeps a row that gets the focus clear of the day stuck to the top above it.
      className="group grid scroll-mt-24 grid-cols-[4rem_minmax(0,1fr)] gap-x-3 py-4 sm:grid-cols-[5.5rem_minmax(0,1fr)] lg:scroll-mt-0"
    >
      <time dateTime={event.startsAt} className="font-display text-2xl font-medium tabular-nums">
        {formatTime(event.startsAt, timeZone)}
      </time>
      <span className="flex min-w-0 flex-col gap-1">
        {/* The title and the chairs grow into those of the event's page, which has the same names. */}
        <ViewTransition name={`title-${event.id}`} share="grow" default="none">
          <span className="font-display text-[1.375rem] leading-tight font-medium break-words group-hover:underline">
            {event.title}
          </span>
        </ViewTransition>
        <span className="flex flex-wrap gap-x-4 text-[0.9375rem] break-words">
          <span className="min-w-0 font-semibold">{event.club.name}</span>
          <span className="min-w-0 text-ink-soft">{event.location}</span>
        </span>
        <ViewTransition name={`seats-${event.id}`} share="grow" default="none">
          <span className="self-start">
            <SeatRow
              capacity={event.capacity}
              taken={event.confirmedCount}
              waiting={event.waitlistCount}
              mine={event.myRegistration}
            />
          </span>
        </ViewTransition>
      </span>
    </Link>
  )
}

import { useState, ViewTransition } from 'react'
import { Link, useLocation, useParams } from 'react-router'
import { errorCode } from '../api/api'
import { useEvent, useMe } from '../api/queries'
import { useConfig } from '../app/config'
import { Room } from '../components/Room'
import { ShareEvent } from '../components/ShareEvent'
import { button, LoadFailed, Loading } from '../components/ui'
import { formatDayAndTime } from '../lib/time'
import { usePageTitle } from '../lib/usePageTitle'
import { NotFound } from './NotFound'
import { SeatPanel } from './SeatPanel'

export function EventPage() {
  const { eventId = '' } = useParams()
  const { timezone } = useConfig()
  const location = useLocation()
  const me = useMe()
  const query = useEvent(eventId)
  const event = query.data
  // The id of the event where this visit's own registration has just landed.
  const [arrivedAt, setArrivedAt] = useState<string | null>(null)
  usePageTitle(event?.title)

  // A malformed id in the address is as good as an unknown one.
  if (['event_not_found', 'invalid_request'].includes(errorCode(query.error)!)) {
    return <NotFound what="This event doesn’t exist" />
  }
  if (!event) {
    return query.isError ? (
      <LoadFailed error={query.error} onRetry={() => void query.refetch()} />
    ) : (
      <Loading what="the event" />
    )
  }

  const published = (location.state as { published?: boolean } | null)?.published

  return (
    <article className="flex flex-1 flex-col lg:grid lg:grid-cols-[minmax(0,1fr)_25rem] lg:grid-rows-[auto_1fr] lg:items-start lg:gap-x-14">
      <header className="order-1 space-y-3 pt-4 lg:pt-8">
        {published && event.status !== 'cancelled' && (
          <div className="border-l-4 border-sky py-1 pl-3">
            <p role="status" className="font-semibold">
              Published. Now send it to your members.
            </p>
            <ShareEvent event={event} />
          </div>
        )}
        <ViewTransition name={`title-${event.id}`} share="grow" default="none">
          <h1 className="font-display text-[2rem] leading-[1.1] font-semibold break-words sm:text-5xl sm:leading-[1.08]">
            {event.title}
          </h1>
        </ViewTransition>
        <p className="text-lg font-semibold break-words">{event.club.name}</p>
        <dl className="space-y-1">
          <div>
            <dt className="sr-only">When</dt>
            <dd className="text-lg">
              <time dateTime={event.startsAt}>{formatDayAndTime(event.startsAt, timezone)}</time>
            </dd>
          </div>
          <div>
            <dt className="sr-only">Where</dt>
            <dd className="text-lg break-words">{event.location}</dd>
          </div>
        </dl>
        {event.canManage && me.data && (
          <p className="flex flex-wrap gap-x-5 border-t border-ink/15 pt-1">
            <Link className={button.quiet} to={`/organize/events/${event.id}`}>
              Attendance
            </Link>
            {event.status !== 'cancelled' && (
              <Link className={button.quiet} to={`/organize/events/${event.id}/scan`}>
                Scan at the door
              </Link>
            )}
            {event.status === 'upcoming' && (
              <Link className={button.quiet} to={`/organize/events/${event.id}/edit`}>
                Edit event
              </Link>
            )}
          </p>
        )}
      </header>

      {/* On a phone the two parts join the page's own column, so the action can stick to the bottom. */}
      <div className="contents lg:sticky lg:top-4 lg:col-start-2 lg:row-span-2 lg:row-start-1 lg:block lg:pt-8">
        <div className="order-2 pt-6 lg:pt-0">
          <ViewTransition name={`seats-${event.id}`} share="grow" default="none">
            <Room
              capacity={event.capacity}
              taken={event.confirmedCount}
              waiting={event.waitlistCount}
              mine={event.myRegistration}
              arriving={arrivedAt === event.id}
            />
          </ViewTransition>
          {query.isError && (
            <p role="status" className="mt-2 text-sm font-semibold">
              Couldn’t refresh, so these numbers may be old.
            </p>
          )}
        </div>
        <SeatPanel
          key={event.id}
          event={event}
          asOf={query.dataUpdatedAt}
          onArrive={(arrived) => setArrivedAt(arrived ? event.id : null)}
        />
      </div>

      {event.description && (
        <p className="order-3 max-w-[65ch] pt-6 text-[1.0625rem] leading-relaxed break-words whitespace-pre-line">
          {event.description}
        </p>
      )}
    </article>
  )
}

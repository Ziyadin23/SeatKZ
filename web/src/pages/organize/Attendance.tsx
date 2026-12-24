import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { Link, useLocation, useParams } from 'react-router'
import * as api from '../../api/api'
import type { Attendee, EventInfo } from '../../api/client'
import { attendeesQuery, eventQuery, keys } from '../../api/queries'
import { useConfig } from '../../app/config'
import { RequireLogin } from '../../components/RequireLogin'
import { button, inputClass, LoadFailed, Loading } from '../../components/ui'
import { count, ordinal } from '../../lib/room'
import { formatDayAndTime, formatTime } from '../../lib/time'
import { usePageTitle } from '../../lib/usePageTitle'
import { NotFound } from '../NotFound'
import { matching, putAttendee } from './attendees'

export function Attendance() {
  const { eventId = '' } = useParams()
  return (
    <RequireLogin reason="Log in to see who is coming">
      {() => <AttendanceList key={eventId} eventId={eventId} />}
    </RequireLogin>
  )
}

type Change = { person: Attendee; to: 'in' | 'out' }

function AttendanceList({ eventId }: { eventId: string }) {
  const { timezone } = useConfig()
  const location = useLocation()
  const client = useQueryClient()
  const event = useQuery(eventQuery(eventId))
  const list = useQuery(attendeesQuery(eventId))
  const [search, setSearch] = useState('')
  const [said, setSaid] = useState<{ text: string; failed: boolean } | null>(null)
  usePageTitle(event.data ? `Attendance, ${event.data.title}` : 'Attendance')

  const change = useMutation({
    mutationFn: async ({ person, to }: Change) => {
      if (to === 'in') {
        return api.checkIn(eventId, { registrationId: person.registrationId })
      }
      await api.undoCheckIn(eventId, person.registrationId)
      return null
    },
    onSuccess: async (result, { person }) => {
      await putAttendee(client, eventId, result?.attendee ?? { ...person, checkedInAt: null })
      const at = result?.attendee.checkedInAt
      setSaid({
        failed: false,
        text: !result
          ? `${person.name} is no longer checked in.`
          : result.result === 'already_checked_in' && at
            ? `${person.name} was already checked in at ${formatTime(at, timezone)}.`
            : `${person.name} is checked in.`,
      })
    },
    onError: (error, { person }) => {
      setSaid({ failed: true, text: `${person.name}: ${error.message}` })
      void client.invalidateQueries({ queryKey: keys.attendees(eventId) })
    },
  })

  const code = api.errorCode(list.error) ?? api.errorCode(event.error)
  if (code === 'forbidden') return <NotFound what="Only this club’s organizers can see this" />
  if (code === 'event_not_found' || code === 'invalid_request') {
    return <NotFound what="This event doesn’t exist" />
  }
  if (!event.data || !list.data) {
    const failed = event.isError ? event : list.isError ? list : null
    return failed ? (
      <LoadFailed error={failed.error} onRetry={() => void failed.refetch()} />
    ) : (
      <Loading what="attendance" />
    )
  }

  const { status } = event.data
  const seated = list.data.filter((p) => p.status === 'confirmed')
  const waiting = list.data.filter((p) => p.status === 'waitlisted')
  const came = seated.filter((p) => p.checkedInAt)
  const found = matching(seated, search)
  const foundWaiting = matching(waiting, search)
  const notice = (location.state as { notice?: string } | null)?.notice
  const person = (attendee: Attendee) => (
    <Person
      key={attendee.registrationId}
      person={attendee}
      // Nobody can be let into an event that is off.
      locked={status === 'cancelled'}
      busy={change.isPending && change.variables.person.registrationId === attendee.registrationId}
      onChange={(to) => {
        setSaid(null)
        change.mutate({ person: attendee, to })
      }}
    />
  )

  return (
    <div className="mx-auto w-full max-w-3xl pt-5 pb-12">
      {notice && (
        <p role="status" className="mb-4 border-l-4 border-sky py-1 pl-3 font-semibold">
          {notice}
        </p>
      )}
      <Summary event={event.data} />

      <dl className="my-5 flex gap-8 border-y-2 border-ink py-3">
        <Stat label="with a seat" value={seated.length} />
        <Stat label="came" value={came.length} />
        <Stat label="waiting" value={waiting.length} />
      </dl>

      <label className="block font-semibold" htmlFor="search">
        Search by name
      </label>
      <input
        id="search"
        type="search"
        className={`${inputClass} mt-1`}
        value={search}
        onChange={(e) => setSearch(e.target.value)}
      />

      {/* Stays in view while the list is scrolled, and is read out. */}
      <p
        role="status"
        className={`sticky top-0 z-10 bg-ground py-2 font-semibold break-words empty:py-0 ${said?.failed ? 'text-stop' : ''}`}
      >
        {said?.text}
      </p>

      {list.isError && (
        <p role="status" className="py-2 font-semibold">
          Couldn’t refresh, so this list may be old.
        </p>
      )}
      {list.data.length === 0 && <p className="py-4">Nobody has registered yet.</p>}
      {list.data.length > 0 && found.length + foundWaiting.length === 0 && (
        <p className="py-4">
          Nobody with that name. Check the spelling, or type only part of the name.
        </p>
      )}

      {status === 'started' ? (
        <>
          <Group title="Came" people={found.filter((p) => p.checkedInAt)} row={person} />
          <Group title="Didn’t come" people={found.filter((p) => !p.checkedInAt)} row={person} />
          <Group title="Stayed on the waitlist" people={foundWaiting} row={person} />
        </>
      ) : (
        <>
          <Group title="With a seat" people={found} row={person} />
          <Group title="Waiting, first in line at the top" people={foundWaiting} row={person} />
        </>
      )}
    </div>
  )
}

function Summary({ event }: { event: EventInfo }) {
  const { timezone } = useConfig()
  return (
    <>
      <h1 className="font-display text-3xl leading-tight font-semibold break-words">
        {event.title}
      </h1>
      <p className="mt-1">
        {event.status === 'cancelled' && <strong className="text-stop">Called off. </strong>}
        {formatDayAndTime(event.startsAt, timezone)}
      </p>
      <p className="mt-2 flex flex-wrap items-center gap-x-5 gap-y-2">
        {event.status !== 'cancelled' && (
          <Link className={button.primary} to={`/organize/events/${event.id}/scan`}>
            Scan at the door
          </Link>
        )}
        <Link className={button.quiet} to={`/events/${event.id}`}>
          Event page
        </Link>
        {event.status === 'upcoming' && (
          <Link className={button.quiet} to={`/organize/events/${event.id}/edit`}>
            Edit event
          </Link>
        )}
      </p>
    </>
  )
}

function Stat({ label, value }: { label: string; value: number }) {
  return (
    <div className="flex flex-col-reverse">
      <dt className="text-sm text-ink-soft">{label}</dt>
      <dd className="font-display text-4xl font-semibold tabular-nums">{count(value)}</dd>
    </div>
  )
}

type GroupProps = { title: string; people: Attendee[]; row: (person: Attendee) => React.ReactNode }

function Group({ title, people, row }: GroupProps) {
  if (people.length === 0) return null
  return (
    <section className="mt-4">
      <h2 className="border-b border-ink pb-1 text-lg font-bold">
        {title} <span className="text-ink-soft">{count(people.length)}</span>
      </h2>
      <ul className="divide-y divide-ink/15">{people.map(row)}</ul>
    </section>
  )
}

type PersonProps = {
  person: Attendee
  locked: boolean
  busy: boolean
  onChange: (to: 'in' | 'out') => void
}

function Person({ person, locked, busy, onChange }: PersonProps) {
  const { timezone } = useConfig()
  return (
    <li className="flex items-center gap-3 py-2">
      {/* Columns on a wide screen, so usernames and times line up from row to row. */}
      <div className="min-w-0 flex-1 sm:grid sm:grid-cols-[minmax(0,1fr)_12rem_8rem] sm:items-baseline sm:gap-x-4">
        <p className="font-semibold break-words">{person.name}</p>
        <p className="text-sm break-words text-ink-soft">
          {person.status === 'waitlisted' && (
            <span className="mr-3">{ordinal(person.waitlistPosition ?? 1)} in line</span>
          )}
          {person.telegramUsername && `@${person.telegramUsername}`}
        </p>
        {person.checkedInAt && (
          <p className="text-sm font-semibold">
            Came at {formatTime(person.checkedInAt, timezone)}
          </p>
        )}
      </div>
      {/* Kept when empty: rows with and without a button must give the columns the same width. */}
      <div className="shrink-0 whitespace-nowrap sm:flex sm:w-28 sm:justify-end">
        {person.status === 'confirmed' && !locked && (
          <button
            type="button"
            className={person.checkedInAt ? button.quiet : button.secondary}
            aria-disabled={busy}
            aria-label={`${person.checkedInAt ? 'Undo' : 'Check in'} ${person.name}`}
            onClick={() => {
              // A double tap. Other people's buttons keep working meanwhile.
              if (!busy) onChange(person.checkedInAt ? 'out' : 'in')
            }}
          >
            {person.checkedInAt ? 'Undo' : 'Check in'}
          </button>
        )}
      </div>
    </li>
  )
}

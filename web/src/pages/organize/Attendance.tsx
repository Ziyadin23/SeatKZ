import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useCallback, useRef, useState } from 'react'
import { Link, useLocation, useParams } from 'react-router'
import * as api from '../../api/api'
import type { Attendee, EventInfo } from '../../api/client'
import { attendeesQuery, keys, useEvent } from '../../api/queries'
import { useConfig } from '../../app/config'
import { RequireLogin } from '../../components/RequireLogin'
import { button, easyTap, inputClass, link, LoadFailed, Loading } from '../../components/ui'
import { count, ordinal } from '../../lib/room'
import { formatDayAndTime, formatTime, notOverYet } from '../../lib/time'
import { usePageTitle } from '../../lib/usePageTitle'
import { NotFound } from '../NotFound'
import { ScanLink } from '../scan/ScanLink'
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

type Show = 'seated' | 'came' | 'notYet' | 'waiting'

const idOf = (person: Attendee) => person.registrationId

function AttendanceList({ eventId }: { eventId: string }) {
  const { timezone } = useConfig()
  const location = useLocation()
  const client = useQueryClient()
  const event = useEvent(eventId)
  const list = useQuery(attendeesQuery(eventId))
  const [search, setSearch] = useState('')
  const [show, setShow] = useState<Show>('seated')
  // Who is listed under "came" or "not yet". A row must not leave from under a finger, so
  // somebody checked in or undone since the list was chosen keeps their place in it.
  const [kept, setKept] = useState(new Set<string>())
  const [said, setSaid] = useState('')
  const [failure, setFailure] = useState<(Change & { message: string }) | null>(null)
  const searchField = useRef<HTMLInputElement>(null)
  usePageTitle(event.data ? `Attendance, ${event.data.title}` : 'Attendance')

  const change = useMutation({
    mutationFn: async ({ person, to }: Change) => {
      if (to === 'in') {
        return api.checkIn(eventId, { registrationId: person.registrationId })
      }
      await api.undoCheckIn(eventId, person.registrationId)
      return null
    },
    onMutate: () => {
      setSaid('')
      setFailure(null)
    },
    onSuccess: async (result, { person }) => {
      await putAttendee(client, eventId, result?.attendee ?? { ...person, checkedInAt: null })
      const at = result?.attendee.checkedInAt
      setSaid(
        !result
          ? `${person.name} is no longer checked in.`
          : result.result === 'already_checked_in' && at
            ? `${person.name} was already checked in at ${formatTime(at, timezone)}.`
            : `${person.name} is checked in.`,
      )
    },
    onError: (error, attempt) => {
      setFailure({ ...attempt, message: error.message })
      void client.invalidateQueries({ queryKey: keys.attendees(eventId) })
    },
  })

  const code = api.errorCode(list.error) ?? api.errorCode(event.error)
  if (code === 'forbidden') return <NotFound what="Only this club’s organizers can see this" />
  if (code === 'event_not_found' || code === 'invalid_request') {
    return <NotFound what="This event doesn’t exist" />
  }
  const notice = (location.state as { notice?: string } | null)?.notice
  const top = event.data && (
    <>
      {notice && (
        <p role="status" className="mb-4 border-l-4 border-sky py-1 pl-3 font-semibold">
          {notice}
        </p>
      )}
      <Summary event={event.data} />
    </>
  )
  if (!event.data || !list.data) {
    const failed = event.isError ? event : list.isError ? list : null
    return (
      <div className="mx-auto w-full max-w-3xl pt-5">
        {/* The event is often known before the people are, and its door may be waiting. Somebody
            who isn't its organizer is about to be refused, and is shown none of it. */}
        {event.data?.canManage && top}
        {failed ? (
          <LoadFailed error={failed.error} onRetry={() => void failed.refetch()} />
        ) : (
          <Loading what="attendance" />
        )}
      </div>
    )
  }

  const { status, startsAt } = event.data
  const seated = list.data.filter((p) => p.status === 'confirmed')
  const waiting = list.data.filter((p) => p.status === 'waitlisted')
  const came = seated.filter((p) => p.checkedInAt)
  const notYet = seated.filter((p) => !p.checkedInAt)

  // Those who arrive while "came" is shown join it.
  if (show === 'came' && came.some((p) => !kept.has(idOf(p)))) {
    setKept(new Set([...kept, ...came.map(idOf)]))
  }
  const stillListed = list.data.filter((p) => kept.has(idOf(p)))
  const listed = { seated, came: stillListed, notYet: stillListed, waiting }[show]

  const searching = search.trim() !== ''
  const found = matching(seated, search)
  const foundWaiting = matching(waiting, search)

  const choice = (value: Show, number: number, label: string) => (
    <Choice
      number={number}
      label={label}
      // A search looks at everyone, so then none of the lists is the one shown.
      checked={!searching && show === value}
      onChoose={() => {
        setSearch('')
        setShow(value)
        setKept(new Set(value === 'notYet' ? notYet.map(idOf) : []))
      }}
    />
  )
  const rows = (people: Attendee[]) => (
    <ul className="divide-y divide-ink/15">
      {people.map((attendee) => (
        <Person
          key={idOf(attendee)}
          person={attendee}
          // Nobody can be let into an event that is off.
          locked={status === 'cancelled'}
          busy={change.isPending && idOf(change.variables.person) === idOf(attendee)}
          onChange={(to) => change.mutate({ person: attendee, to })}
        />
      ))}
    </ul>
  )

  return (
    // The room below the list is for the bar that says what went wrong. The same room, as the
    // buttons' scroll margin, keeps one that has the keyboard's focus from going behind the bar.
    <div className="mx-auto w-full max-w-3xl pt-5 pb-32">
      {top}

      <fieldset className="my-5 min-w-0 border-y-2 border-ink">
        <legend className="sr-only">Who to list</legend>
        <div className="flex flex-wrap">
          {choice('seated', seated.length, 'with a seat')}
          {choice('came', came.length, 'came')}
          {choice(
            'notYet',
            notYet.length,
            notOverYet(startsAt, list.dataUpdatedAt) ? 'not yet' : 'didn’t come',
          )}
          {choice('waiting', waiting.length, 'waiting')}
        </div>
      </fieldset>

      <label className="block font-semibold" htmlFor="search">
        Search by name
      </label>
      <input
        ref={searchField}
        id="search"
        type="search"
        className={`${inputClass} mt-1 mb-2`}
        value={search}
        onChange={(e) => setSearch(e.target.value)}
        // Ready for the next name: typing replaces the last one.
        onFocus={(e) => e.target.select()}
      />

      {/* Read out only: everyone else sees the row itself change. */}
      <p role="status" className="sr-only">
        {said}
      </p>

      {list.data.length === 0 ? (
        <p className="py-4">Nobody has registered yet.</p>
      ) : searching ? (
        <>
          {found.length + foundWaiting.length === 0 && (
            <p className="py-4">
              Nobody with that name. Check the spelling, or type only part of the name.
            </p>
          )}
          {rows(found)}
          {foundWaiting.length > 0 && (
            <>
              <h2 className="mt-4 border-b border-ink pb-1 text-lg font-bold">Waiting</h2>
              {rows(foundWaiting)}
            </>
          )}
        </>
      ) : listed.length === 0 ? (
        <p className="py-4">Nobody in this list.</p>
      ) : (
        rows(listed)
      )}

      {/* At the bottom of the screen: a line above the list would move it under a finger. */}
      {(failure || list.isError) && (
        <div
          className={`fixed inset-x-0 bottom-0 z-10 max-h-[50dvh] overflow-y-auto border-t-4 bg-surface px-4 pt-3 pb-[max(0.75rem,env(safe-area-inset-bottom))] ${failure ? 'border-stop' : 'border-ink'}`}
        >
          <div className="mx-auto max-w-3xl space-y-2">
            {list.isError && (
              <p role="status" className="font-semibold">
                Couldn’t refresh, so this list may be old.
              </p>
            )}
            {failure && (
              <div className="flex flex-wrap items-center justify-end gap-3">
                <p
                  role="alert"
                  className="min-w-0 flex-1 basis-48 font-semibold break-words text-stop"
                >
                  {failure.person.name}: {failure.message}
                </p>
                <button
                  type="button"
                  className={button.secondary}
                  onClick={() => {
                    // The bar goes with this press, so the focus goes to the row's button.
                    const row = document.getElementById(idOf(failure.person))
                    const next = row?.querySelector('button') ?? searchField.current
                    next?.focus({ preventScroll: true })
                    change.mutate({ person: failure.person, to: failure.to })
                  }}
                >
                  Try again
                </button>
              </div>
            )}
          </div>
        </div>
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
        {event.status !== 'cancelled' && <ScanLink className={button.primary} eventId={event.id} />}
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

type ChoiceProps = { number: number; label: string; checked: boolean; onChoose: () => void }

/** One of the big numbers, which is also the way to see whom it counts. */
function Choice({ number, label, checked, onChoose }: ChoiceProps) {
  return (
    <label className="relative flex grow basis-16 cursor-pointer flex-col border-b-6 border-transparent px-1.5 pt-3 pb-1 first:pl-0 has-checked:border-ink has-focus-visible:outline-3 has-focus-visible:outline-sky sm:grow-0 sm:basis-32">
      <input
        type="radio"
        name="list"
        className="peer sr-only"
        checked={checked}
        onChange={onChoose}
        // Pressing the chosen one changes nothing, but asks for a fresh list.
        onClick={() => {
          if (checked) onChoose()
        }}
      />
      <span className="font-display text-4xl font-semibold tabular-nums">{count(number)}</span>{' '}
      <span className="text-sm text-ink-soft peer-checked:text-ink">{label}</span>
    </label>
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
  const changeable = person.status === 'confirmed' && !locked
  const at = person.checkedInAt && formatTime(person.checkedInAt, timezone)

  // "Check in" and "Undo" replace each other. If the one that goes had the keyboard's focus,
  // the one that comes takes it.
  const hadFocus = useRef(false)
  const handOn = useCallback((control: HTMLButtonElement | null) => {
    if (!control) return
    if (hadFocus.current) control.focus()
    hadFocus.current = false
    return () => {
      hadFocus.current = document.activeElement === control
    }
  }, [])
  const press = (to: 'in' | 'out') => {
    // A double tap. Other people's buttons keep working meanwhile.
    if (!busy) onChange(to)
  }

  return (
    <li id={idOf(person)} className="flex flex-wrap items-center gap-x-3 py-2">
      {/* Columns on a wide screen, so usernames line up from row to row. */}
      <div className="min-w-0 flex-1 basis-36 sm:grid sm:grid-cols-[minmax(0,3fr)_minmax(0,2fr)_4rem] sm:items-center sm:gap-x-4">
        <p className="font-semibold break-words">{person.name}</p>
        {/* Always a line high and never two, so that "Undo" arriving in it moves nothing. */}
        <div className="flex min-h-5 items-center gap-x-3 sm:contents">
          {changeable && at && (
            <button
              ref={handOn}
              type="button"
              className={`${link} ${easyTap} scroll-mb-32 justify-self-start text-sm sm:order-last`}
              aria-disabled={busy}
              aria-label={`Undo check-in of ${person.name}`}
              onClick={() => press('out')}
            >
              Undo
            </button>
          )}
          <p className="min-w-0 truncate text-sm text-ink-soft">
            {person.status === 'waitlisted' && (
              <span className="mr-3">{ordinal(person.waitlistPosition ?? 1)} in line</span>
            )}
            {person.telegramUsername && `@${person.telegramUsername}`}
          </p>
        </div>
      </div>
      {/* As wide with a button, a time or neither, so that no name wraps differently. The time
          takes the button's place, where a second tap then does nothing. */}
      <div className="ml-auto flex w-26 shrink-0 justify-center">
        {changeable && !at && (
          <button
            ref={handOn}
            type="button"
            className={`${button.secondary} w-full scroll-mb-32`}
            aria-disabled={busy}
            aria-label={`Check in ${person.name}`}
            onClick={() => press('in')}
          >
            Check in
          </button>
        )}
        {at && (
          <p className="flex min-h-11 items-center font-semibold text-go tabular-nums">
            <span aria-hidden="true">✓ {at}</span>
            <span className="sr-only">Came at {at}</span>
          </p>
        )}
      </div>
    </li>
  )
}

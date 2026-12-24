import {
  useMutation,
  useQueries,
  useQuery,
  useQueryClient,
  type UseQueryResult,
} from '@tanstack/react-query'
import { useState, type FormEvent } from 'react'
import { Link } from 'react-router'
import * as api from '../../api/api'
import type { ClubWithOrganizers, EventInfo, Me } from '../../api/client'
import { clubEventsQuery, clubQuery, forgetClub, keys } from '../../api/queries'
import { useConfig } from '../../app/config'
import { ConfirmDialog } from '../../components/ConfirmDialog'
import { RequireLogin } from '../../components/RequireLogin'
import {
  button,
  easyTap,
  ErrorText,
  Field,
  inputClass,
  LoadFailed,
  Loading,
} from '../../components/ui'
import { count, seatsSentence } from '../../lib/room'
import { formatDayAndTime, notOverYet } from '../../lib/time'
import { usePageTitle } from '../../lib/usePageTitle'
import { ScanLink } from '../scan/ScanLink'

export function Organize() {
  usePageTitle('Organize')
  return (
    <RequireLogin reason="Log in to organize events">{(me) => <MyClubs me={me} />}</RequireLogin>
  )
}

function MyClubs({ me }: { me: Me }) {
  // Kept here, because the club's own section goes away when someone leaves it.
  const [left, setLeft] = useState('')
  // The clubs appear together, once every list of events has arrived or failed: one by one,
  // each would push the ones below it down. Only at first, so that a club that is new later
  // doesn't take the page away.
  const lists = useQueries({ queries: me.clubs.map((club) => clubEventsQuery(club.id)) })
  const [shown, setShown] = useState(false)
  if (!shown && lists.every((list) => !list.isPending)) setShown(true)
  return (
    <div className="mx-auto w-full max-w-3xl space-y-10 pt-5 pb-12">
      <div>
        <h1 className="text-3xl font-bold">My clubs</h1>
        <p
          role="status"
          className="mt-2 border-l-4 border-sky py-1 pl-3 font-semibold break-words empty:sr-only"
        >
          {left && `You no longer organize ${left}.`}
        </p>
        {me.clubs.length === 0 && (
          <p className="mt-2">
            You don’t run a club yet. Create one to publish events, or ask an organizer to add you
            {me.telegramUsername ? ` as @${me.telegramUsername}` : ''}.
          </p>
        )}
      </div>
      {shown ? (
        <>
          {me.clubs.map((club, index) => (
            <Club
              key={club.id}
              clubId={club.id}
              name={club.name}
              events={lists[index]!}
              me={me}
              onLeft={() => {
                setLeft(club.name)
                window.scrollTo(0, 0)
              }}
            />
          ))}
          <CreateClub />
        </>
      ) : (
        <Loading what="your clubs" />
      )}
    </div>
  )
}

/** Looks like a link, and is as easy to hit as a button. */
const summary = 'flex min-h-11 items-center text-sky underline underline-offset-4'

type ClubProps = {
  clubId: string
  name: string
  events: UseQueryResult<EventInfo[]>
  me: Me
  onLeft: () => void
}

function Club({ clubId, name, events, me, onLeft }: ClubProps) {
  // One that has just started is exactly the one whose door needs scanning.
  const on = (event: EventInfo) =>
    event.status !== 'cancelled' && notOverYet(event.startsAt, events.dataUpdatedAt)
  // The server sends the latest start first, so reversed, one that is on now leads.
  const coming = events.data?.filter(on).reverse() ?? []
  const over = events.data?.filter((event) => !on(event)) ?? []

  return (
    <section aria-label={name}>
      <div className="flex flex-wrap items-center justify-between gap-3 border-b-2 border-ink pb-2">
        <h2 className="min-w-0 text-xl font-bold break-words">{name}</h2>
        <Link className={button.primary} to={`/organize/clubs/${clubId}/new-event`}>
          New event
        </Link>
      </div>

      {events.isPending && <Loading what="events" />}
      {events.isError && !events.data && (
        <LoadFailed error={events.error} onRetry={() => void events.refetch()} />
      )}
      {events.data?.length === 0 && (
        <p className="py-3">No events yet. Publish the first one with “New event”.</p>
      )}
      <ul className="divide-y divide-ink/15">
        {coming.map((event) => (
          <ClubEvent key={event.id} event={event} />
        ))}
      </ul>
      {over.length > 0 && (
        <details className="mt-3 border-t border-ink/15">
          <summary className={summary}>Past and called off ({count(over.length)})</summary>
          <ul className="divide-y divide-ink/15">
            {over.map((event) => (
              <ClubEvent key={event.id} event={event} />
            ))}
          </ul>
        </details>
      )}

      <Organizers clubId={clubId} clubName={name} me={me} onLeft={onLeft} />
    </section>
  )
}

function ClubEvent({ event }: { event: EventInfo }) {
  const { timezone } = useConfig()
  return (
    <li className="py-3">
      <p className="font-semibold break-words">
        <Link className={`${easyTap} block hover:underline`} to={`/events/${event.id}`}>
          {event.title}
        </Link>
      </p>
      <p className="text-sm">
        {event.status === 'cancelled' && <strong className="text-stop">Called off. </strong>}
        {formatDayAndTime(event.startsAt, timezone)}
      </p>
      <p className="text-sm text-ink-soft">
        {seatsSentence(event.capacity, event.confirmedCount, event.waitlistCount)}
      </p>
      <p className="flex flex-wrap gap-x-5">
        <Link className={button.quiet} to={`/organize/events/${event.id}`}>
          Attendance
        </Link>
        {event.status !== 'cancelled' && <ScanLink className={button.quiet} eventId={event.id} />}
        {event.status === 'upcoming' && (
          <Link className={button.quiet} to={`/organize/events/${event.id}/edit`}>
            Edit
          </Link>
        )}
      </p>
    </li>
  )
}

type OrganizersProps = {
  clubId: string
  clubName: string
  me: Me
  /** The person removed themselves, and this section is about to disappear. */
  onLeft: () => void
}

type Organizer = ClubWithOrganizers['organizers'][number]

function Organizers({ clubId, clubName, me, onLeft }: OrganizersProps) {
  const club = useQuery(clubQuery(clubId))
  const client = useQueryClient()
  const [username, setUsername] = useState('')
  const [said, setSaid] = useState('')
  const [asking, setAsking] = useState<Organizer | null>(null)
  const add = useMutation({
    mutationFn: (name: string) => api.addOrganizer(clubId, name),
    onSuccess: (updated, name) => {
      client.setQueryData(keys.club(clubId), updated)
      setUsername('')
      // The server takes a t.me link too.
      setSaid(`Added @${name.replace(/^(https:\/\/)?(t\.me\/)?@?/, '')}.`)
    },
  })
  const remove = useMutation({
    mutationFn: (organizer: Organizer) => api.removeOrganizer(clubId, organizer.id),
    onSuccess: (updated, organizer) => {
      if (organizer.id === me.id) {
        onLeft()
        forgetClub(client, clubId)
      } else {
        client.setQueryData(keys.club(clubId), updated)
        setSaid(`Removed ${organizer.name}.`)
      }
    },
    onError: () => void client.invalidateQueries({ queryKey: keys.club(clubId) }),
  })

  const submit = (event: FormEvent) => {
    event.preventDefault()
    setSaid('')
    remove.reset()
    add.mutate(username.trim())
  }

  let error: string | undefined
  if (add.error instanceof api.ApiError) {
    error =
      add.error.code === 'user_not_found'
        ? 'Nobody with that username has used SeatKZ yet. Ask them to log in or open the bot once.'
        : (add.error.fields.telegramUsername ?? add.error.message)
  }

  const organizers = club.data?.organizers ?? []
  const self = asking?.id === me.id

  return (
    <details className="mt-3 border-t border-ink/15">
      <summary className={summary}>Organizers{club.data ? ` (${organizers.length})` : ''}</summary>
      {club.isError && !club.data && (
        <LoadFailed error={club.error} onRetry={() => void club.refetch()} />
      )}
      <ul className="max-w-md divide-y divide-ink/15">
        {organizers.map((organizer) => (
          <li key={organizer.id} className="flex min-h-11 flex-wrap items-center gap-x-3">
            {/* With very large text the button goes under, not beside a name it would cut up. */}
            <p className="min-w-0 flex-1 basis-40 break-words">
              {organizer.name}
              {organizer.telegramUsername && (
                <span className="ml-2 text-ink-soft">@{organizer.telegramUsername}</span>
              )}
              {organizer.id === me.id && <span className="ml-2 text-ink-soft">(you)</span>}
            </p>
            {organizers.length > 1 && (
              <button
                type="button"
                className={button.quiet}
                aria-label={
                  organizer.id === me.id ? `Leave ${clubName}` : `Remove ${organizer.name}`
                }
                aria-disabled={remove.isPending}
                onClick={() => {
                  if (remove.isPending) return
                  setSaid('')
                  remove.reset()
                  setAsking(organizer)
                }}
              >
                {organizer.id === me.id ? 'Leave' : 'Remove'}
              </button>
            )}
          </li>
        ))}
      </ul>
      {organizers.length === 1 && (
        <p className="text-sm text-ink-soft">
          A club needs at least one organizer. Add another before you leave.
        </p>
      )}
      {remove.isError && (
        <ErrorText>
          {api.errorCode(remove.error) === 'last_organizer'
            ? 'A club needs at least one organizer. Add someone else first.'
            : remove.error.message}
        </ErrorText>
      )}
      <form onSubmit={submit} noValidate className="mt-4 max-w-md space-y-3 pb-3">
        <Field
          label="Add an organizer by Telegram username"
          hint="Organizers can publish events and scan tickets."
          error={error}
        >
          {(attributes) => (
            <input
              {...attributes}
              className={inputClass}
              value={username}
              placeholder="@username"
              autoCapitalize="none"
              autoCorrect="off"
              spellCheck={false}
              onChange={(event) => setUsername(event.target.value)}
            />
          )}
        </Field>
        <button type="submit" className={button.secondary} aria-disabled={add.isPending}>
          Add organizer
        </button>
      </form>
      <p role="status" className="break-words">
        {said}
      </p>

      {asking && (
        <ConfirmDialog
          title={self ? `Leave ${clubName}?` : `Remove ${asking.name}?`}
          keepLabel={self ? 'Stay' : 'Keep them'}
          confirmLabel={self ? 'Leave the club' : 'Remove'}
          onConfirm={() => remove.mutate(asking)}
          onClose={() => setAsking(null)}
        >
          <p className="break-words">
            {self
              ? `${asking.name}, you will lose access to its events, attendance lists and the door scanner. Another organizer would have to add you back.`
              : `${asking.name} will no longer be able to publish events or check people in for ${clubName}.`}
          </p>
        </ConfirmDialog>
      )}
    </details>
  )
}

function CreateClub() {
  const client = useQueryClient()
  const [name, setName] = useState('')
  const create = useMutation({
    mutationFn: api.createClub,
    onSuccess: () => setName(''),
    // Also after a lost answer, when the club may well have been created.
    onSettled: () => client.invalidateQueries({ queryKey: keys.me }),
  })

  const submit = (event: FormEvent) => {
    event.preventDefault()
    // A second send would be told that the name is taken, by the first one.
    if (!create.isPending) create.mutate(name.trim())
  }

  let error: string | undefined
  if (create.error instanceof api.ApiError) {
    const messages: Record<string, string> = {
      club_name_taken: 'A club with this name already exists. Choose another name.',
      too_many_clubs: 'You already run 5 clubs, the most one person can create.',
    }
    error = messages[create.error.code] ?? create.error.fields.name ?? create.error.message
  }

  return (
    <form onSubmit={submit} noValidate className="max-w-md space-y-3 border-t-2 border-ink pt-4">
      <h2 className="text-xl font-bold">Create a club</h2>
      <Field label="Club name" error={error}>
        {(attributes) => (
          <input
            {...attributes}
            className={inputClass}
            value={name}
            onChange={(event) => setName(event.target.value)}
          />
        )}
      </Field>
      <button type="submit" className={button.secondary} aria-disabled={create.isPending}>
        Create club
      </button>
      {/* The club appears above, among the others, which may be out of sight. */}
      <p role="status" className="break-words empty:sr-only">
        {create.isSuccess && `Created ${create.data.name}.`}
      </p>
    </form>
  )
}

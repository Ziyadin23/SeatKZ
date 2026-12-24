import { useMutation, useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import * as api from '../../api/api'
import type { EventChanges, EventInfo } from '../../api/client'
import { eventToEditQuery, keys } from '../../api/queries'
import { useConfig } from '../../app/config'
import { ConfirmDialog } from '../../components/ConfirmDialog'
import { RequireLogin } from '../../components/RequireLogin'
import { button, ErrorText, link, LoadFailed, Loading } from '../../components/ui'
import { retryWhileBusy, STILL_BUSY } from '../../lib/busy'
import { draftKey, inTabStorage } from '../../lib/drafts'
import { toWallTime } from '../../lib/time'
import { usePageTitle } from '../../lib/usePageTitle'
import { NotFound } from '../NotFound'
import { EventForm, type EventDraft, type EventValues } from './EventForm'

const page = 'mx-auto w-full max-w-xl pt-5 pb-12'
const heading = 'text-3xl font-bold'
const empty: EventDraft = { title: '', description: '', location: '', startsAt: '', capacity: '' }

function refreshLists(client: QueryClient, clubId: string) {
  void client.invalidateQueries({ queryKey: keys.clubEvents(clubId) })
  void client.invalidateQueries({ queryKey: keys.events })
  void client.invalidateQueries({ queryKey: keys.tickets })
}

export function NewEventPage() {
  usePageTitle('New event')
  const { clubId = '' } = useParams()
  return (
    <RequireLogin reason="Log in to publish an event">
      {(me) => {
        const club = me.clubs.find((c) => c.id === clubId)
        return club ? (
          <NewEventForm key={club.id} clubId={club.id} clubName={club.name} />
        ) : (
          <NotFound what="Only this club’s organizers can publish its events" />
        )
      }}
    </RequireLogin>
  )
}

function NewEventForm({ clubId, clubName }: { clubId: string; clubName: string }) {
  const client = useQueryClient()
  const navigate = useNavigate()
  const create = useMutation({
    mutationFn: (values: EventValues) => api.createEvent(clubId, values),
    onSuccess: async (event) => {
      inTabStorage((tab) => tab.removeItem(draftKey(clubId)))
      client.setQueryData(keys.event(event.id), event)
      refreshLists(client, clubId)
      await navigate(`/events/${event.id}`, { state: { published: true } })
    },
  })

  return (
    <div className={page}>
      <h1 className={heading}>New event</h1>
      <p className="mt-1 mb-6 break-words">{clubName}</p>
      <EventForm
        initial={empty}
        submitLabel="Publish event"
        keptAs={draftKey(clubId)}
        lostAnswer="No connection, so we don’t know if it was published. Look on the Organize page before you publish it again."
        pending={create.isPending}
        error={create.error}
        onSubmit={(values) => create.mutate(values)}
      />
    </div>
  )
}

export function EditEventPage() {
  usePageTitle('Edit event')
  const { eventId = '' } = useParams()
  return (
    <RequireLogin reason="Log in to edit this event">
      {() => <EditEvent key={eventId} eventId={eventId} />}
    </RequireLogin>
  )
}

function EditEvent({ eventId }: { eventId: string }) {
  const event = useQuery(eventToEditQuery(eventId))

  if (['event_not_found', 'invalid_request'].includes(api.errorCode(event.error)!)) {
    return <NotFound what="This event doesn’t exist" />
  }
  if (!event.data) {
    return event.isError ? (
      <LoadFailed error={event.error} onRetry={() => void event.refetch()} />
    ) : (
      <Loading what="the event" />
    )
  }
  if (!event.data.canManage) {
    return <NotFound what="Only this club’s organizers can edit this event" />
  }
  if (event.data.status !== 'upcoming') {
    return (
      <div className={`${page} space-y-3`}>
        <h1 className={heading}>
          {event.data.status === 'cancelled' ? 'Called off' : 'This event has started'}
        </h1>
        <p>It can’t be changed any more.</p>
        <Link className={link} to={`/organize/events/${eventId}`}>
          See attendance
        </Link>
      </div>
    )
  }
  return <EditForm event={event.data} />
}

/** The API treats a field that is sent as a change, so send only what differs. */
function changes(before: EventDraft, after: EventValues, timeZone: string): EventChanges {
  const changed: EventChanges = {}
  if (after.title !== before.title) changed.title = after.title
  if (after.description !== before.description) changed.description = after.description
  if (after.location !== before.location) changed.location = after.location
  // Compared as typed: the stored time may have seconds the field can't show.
  if (toWallTime(after.startsAt, timeZone) !== before.startsAt) changed.startsAt = after.startsAt
  if (String(after.capacity) !== before.capacity) changed.capacity = after.capacity
  return changed
}

function EditForm({ event }: { event: EventInfo }) {
  const { timezone } = useConfig()
  const client = useQueryClient()
  const navigate = useNavigate()
  const attendance = `/organize/events/${event.id}`
  const [asking, setAsking] = useState(false)
  // What the form started from. Later refreshes must not move the goalposts.
  const [before] = useState<EventDraft>(() => ({
    title: event.title,
    description: event.description,
    location: event.location,
    startsAt: toWallTime(event.startsAt, timezone),
    capacity: String(event.capacity),
  }))

  const done = async (updated: EventInfo, notice: string) => {
    client.setQueryData(keys.event(event.id), updated)
    refreshLists(client, event.club.id)
    void client.invalidateQueries({ queryKey: keys.attendees(event.id) })
    await navigate(attendance, { state: { notice } })
  }

  const save = useMutation({
    mutationFn: (changed: EventChanges) => retryWhileBusy(() => api.updateEvent(event.id, changed)),
    onSuccess: (updated) => done(updated, 'Saved.'),
    onError: () => void client.invalidateQueries({ queryKey: keys.event(event.id) }),
  })
  const callOff = useMutation({
    mutationFn: () => retryWhileBusy(() => api.cancelEvent(event.id)),
    onSuccess: (updated) => done(updated, 'Called off. Everyone registered is being told.'),
    onError: () => void client.invalidateQueries({ queryKey: keys.event(event.id) }),
  })

  return (
    <div className={page}>
      <h1 className={`${heading} mb-2`}>Edit event</h1>
      <p className="mb-6">If you change the time or place, everyone registered is told.</p>
      <EventForm
        initial={before}
        submitLabel="Save changes"
        pending={save.isPending}
        error={save.error}
        given={event.confirmedCount}
        onSubmit={(values) => {
          const changed = changes(before, values, timezone)
          if (Object.keys(changed).length === 0) void navigate(attendance)
          else save.mutate(changed)
        }}
      />

      <section className="mt-12 border-t-2 border-ink pt-4">
        <h2 className="text-xl font-bold">Call off the event</h2>
        <p className="mt-1 mb-3">Everyone registered is told. This can’t be undone.</p>
        {callOff.isError && (
          <ErrorText>
            {api.errorCode(callOff.error) === 'busy' ? STILL_BUSY : callOff.error.message}
          </ErrorText>
        )}
        <button
          type="button"
          className={`${button.secondary} text-stop`}
          aria-disabled={callOff.isPending}
          onClick={() => setAsking(true)}
        >
          Call off this event
        </button>
      </section>

      {asking && (
        <ConfirmDialog
          title="Call off this event?"
          keepLabel="Keep the event"
          confirmLabel="Call it off"
          onKeep={() => setAsking(false)}
          onConfirm={() => {
            setAsking(false)
            callOff.mutate()
          }}
        >
          <p className="break-words">
            Everyone registered for “{event.title}” gets a message that it’s off. This can’t be
            undone.
          </p>
        </ConfirmDialog>
      )}
    </div>
  )
}

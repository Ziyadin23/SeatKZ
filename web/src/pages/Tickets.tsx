import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { QRCodeSVG } from 'qrcode.react'
import { useEffect, ViewTransition } from 'react'
import { Link, useLocation, useNavigate } from 'react-router'
import * as api from '../api/api'
import type { Me, Ticket } from '../api/client'
import { forgetPrivateData, keys, ticketsQuery } from '../api/queries'
import { useConfig } from '../app/config'
import { NameLine } from '../components/NameLine'
import { RequireLogin } from '../components/RequireLogin'
import { button, easyTap, ErrorText, link, LoadFailed, Loading } from '../components/ui'
import { forgetDrafts } from '../lib/drafts'
import { ordinal } from '../lib/room'
import { formatDayAndTime, notOverYet } from '../lib/time'
import { usePageTitle } from '../lib/usePageTitle'

export function Tickets() {
  usePageTitle('My tickets')
  return (
    <RequireLogin reason="Log in to see your tickets">{(me) => <MyTickets me={me} />}</RequireLogin>
  )
}

function MyTickets({ me }: { me: Me }) {
  const tickets = useQuery(ticketsQuery)
  const client = useQueryClient()
  const navigate = useNavigate()
  const logOut = useMutation({
    mutationFn: api.logout,
    onSuccess: async () => {
      // The next person at this computer mustn't find them.
      forgetDrafts()
      await navigate('/')
      await forgetPrivateData(client)
      client.setQueryData(keys.me, null)
    },
  })

  // The time of the last answer: steady between renders, and fresh enough.
  const now = tickets.dataUpdatedAt
  const on = (ticket: Ticket) => notOverYet(ticket.event.startsAt, now)
  // Soonest first. The server puts one that has started among the past ones.
  const ahead =
    tickets.data
      ?.filter(on)
      .sort((a, b) => Date.parse(a.event.startsAt) - Date.parse(b.event.startsAt)) ?? []
  const past = tickets.data?.filter((t) => !on(t)) ?? []

  // "Show my QR code" on an event page asks for that event's ticket. Left at the top of the
  // list, someone with two events would hold up the wrong code at the door.
  const wanted = useLocation().hash.slice(1)
  const found = ahead.some((t) => t.registration.id === wanted)
  useEffect(() => {
    if (!found) return
    const ticket = document.getElementById(wanted)
    ticket?.focus({ preventScroll: true })
    ticket?.scrollIntoView()
  }, [wanted, found])

  return (
    <div className="mx-auto w-full max-w-xl pt-5 pb-10">
      <h1 className="text-3xl font-bold">My tickets</h1>
      <div className="mt-2">
        <NameLine me={me} />
      </div>

      {tickets.isPending && <Loading what="your tickets" />}
      {tickets.isError && !tickets.data && (
        <LoadFailed error={tickets.error} onRetry={() => void tickets.refetch()} />
      )}
      {tickets.data?.length === 0 && (
        <p className="py-8">
          You haven’t registered for anything yet.{' '}
          <Link className={link} to="/">
            See upcoming events
          </Link>
          .
        </p>
      )}

      <ul className="mt-6 space-y-8">
        {ahead.map((ticket) => (
          <li
            key={ticket.registration.id}
            id={ticket.registration.id}
            tabIndex={-1}
            className="scroll-mt-4 rounded-xl"
          >
            <Upcoming ticket={ticket} />
          </li>
        ))}
      </ul>

      {past.length > 0 && (
        <section className="mt-12">
          <h2 className="border-b-2 border-ink pb-2 text-xl font-bold">Past events</h2>
          <ul className="divide-y divide-ink/15">
            {past.map((ticket) => (
              <li key={ticket.registration.id}>
                <Past ticket={ticket} />
              </li>
            ))}
          </ul>
        </section>
      )}

      <div className="mt-10 border-t border-ink/15 pt-3">
        <button
          type="button"
          className={button.quiet}
          aria-disabled={logOut.isPending}
          onClick={() => logOut.mutate()}
        >
          Log out
        </button>
        {logOut.isError && <ErrorText>You’re still logged in. Try again.</ErrorText>}
      </div>
    </div>
  )
}

function Facts({ ticket }: { ticket: Ticket }) {
  const { timezone } = useConfig()
  const { event } = ticket
  const askedFor = useLocation().hash.slice(1) === ticket.registration.id
  return (
    <>
      {/* The same name as on the event's page, so that the title moves from there to here. Only for
          the ticket asked for there: coming from the menu, every title would fly over from the
          list of events. */}
      <ViewTransition name={askedFor ? `title-${event.id}` : undefined} share="grow" default="none">
        <h2 className="font-display text-2xl leading-tight font-semibold break-words">
          <Link className={`${easyTap} block hover:underline`} to={`/events/${event.id}`}>
            {event.title}
          </Link>
        </h2>
      </ViewTransition>
      <p className="mt-1">
        <time dateTime={event.startsAt}>{formatDayAndTime(event.startsAt, timezone)}</time>
      </p>
      <p className="break-words text-ink-soft">{event.location}</p>
      <p className="break-words text-ink-soft">{event.club.name}</p>
    </>
  )
}

function Upcoming({ ticket }: { ticket: Ticket }) {
  const { registration, event } = ticket

  if (event.status === 'cancelled') {
    return (
      <article className="border-l-4 border-stop pl-4">
        <p className="font-semibold text-stop">Called off</p>
        <Facts ticket={ticket} />
      </article>
    )
  }

  if (registration.status === 'waitlisted') {
    return (
      <article>
        <p className="mb-2">
          <span className="rounded-sm border border-ink bg-you px-2 py-0.5 font-semibold">
            You’re {ordinal(registration.waitlistPosition ?? 1)} in line
          </span>
        </p>
        <Facts ticket={ticket} />
        <p className="mt-1">
          {event.status === 'upcoming'
            ? 'If a seat frees up for you, the bot tells you and your ticket appears here.'
            : 'The event has started, so the line is closed.'}
        </p>
      </article>
    )
  }

  return (
    <article className="overflow-hidden rounded-xl border-2 border-ink bg-surface">
      <p className="border-b-2 border-ink bg-you px-4 py-2 font-semibold">
        {registration.checkedInAt ? 'You’re checked in' : 'You have a seat'}
      </p>
      <div className="p-4">
        <Facts ticket={ticket} />
      </div>
      {/* The tear line of a paper ticket, between the details and the part shown at the door. */}
      <div className="relative border-t-2 border-dashed border-ink/50" aria-hidden="true">
        <span className="absolute top-[-13px] -left-[14px] size-6 rounded-full border-2 border-ink bg-ground" />
        <span className="absolute top-[-13px] -right-[14px] size-6 rounded-full border-2 border-ink bg-ground" />
      </div>
      {registration.ticketCode && (
        <div className="flex flex-col items-center gap-2 p-4">
          <QRCodeSVG
            value={registration.ticketCode}
            size={288}
            marginSize={2}
            level="M"
            role="img"
            title={`QR code for ${event.title}`}
            className="h-auto w-full max-w-72"
          />
          <p className="text-sm text-ink-soft">Show this at the door.</p>
        </div>
      )}
    </article>
  )
}

function Past({ ticket }: { ticket: Ticket }) {
  const { timezone } = useConfig()
  const { registration, event } = ticket
  const outcome =
    event.status === 'cancelled'
      ? 'Called off'
      : registration.status === 'waitlisted'
        ? 'You stayed on the waitlist'
        : registration.checkedInAt
          ? 'You came'
          : 'You weren’t checked in'
  return (
    <Link to={`/events/${event.id}`} className="block py-3">
      <span className="block font-display text-lg font-medium break-words">{event.title}</span>
      <span className="block text-sm text-ink-soft">
        {formatDayAndTime(event.startsAt, timezone)}
      </span>
      <span className="block text-sm">{outcome}</span>
    </Link>
  )
}

import { useMutation, useQueryClient, type QueryClient } from '@tanstack/react-query'
import { useEffect, useState } from 'react'
import { Link, useNavigate } from 'react-router'
import * as api from '../api/api'
import type { EventInfo } from '../api/client'
import { keys, useMe } from '../api/queries'
import { useConfig } from '../app/config'
import { ConfirmDialog } from '../components/ConfirmDialog'
import { NameLine } from '../components/NameLine'
import { button, ErrorText, link } from '../components/ui'
import { retryWhileBusy, STILL_BUSY } from '../lib/busy'
import { ordinal, plural } from '../lib/room'
import { loginPath } from '../lib/returnTo'
import { notOverYet } from '../lib/time'

/** The event as it is now, or nothing: the change itself already succeeded. */
const reread = (eventId: string) => api.getEvent(eventId).catch(() => null)

function refreshEverywhere(client: QueryClient, eventId: string) {
  void client.invalidateQueries({ queryKey: keys.event(eventId) })
  void client.invalidateQueries({ queryKey: keys.events })
  void client.invalidateQueries({ queryKey: keys.tickets })
}

function problem(error: unknown, action: 'register' | 'give up'): string | null {
  switch (api.errorCode(error)) {
    case 'busy':
      return action === 'register'
        ? 'Too many people are registering at once, so nothing changed. Try again.'
        : STILL_BUSY
    // Sent, perhaps, and only the answer got lost.
    case 'offline':
      return action === 'register'
        ? 'No connection, so we don’t know if you got in. Check your internet and try again.'
        : 'No connection, so we don’t know if that worked. Check your internet and try again.'
    case 'already_checked_in':
      return 'You’re already checked in, so the seat stays yours.'
    case 'event_not_found':
      return 'This event no longer exists.'
    // The refetched event says these itself.
    case 'event_started':
    case 'event_cancelled':
    case 'unauthenticated':
      return null
    default:
      return error instanceof api.ApiError ? error.message : 'Something went wrong. Try again.'
  }
}

type SeatPanelProps = {
  event: EventInfo
  /** When the server last answered, which serves as "now" between renders. */
  asOf: number
  /** Whether a registration made here, just now, put the person in the room or line. */
  onArrive: (arrived: boolean) => void
}

export function SeatPanel({ event, asOf, onArrive }: SeatPanelProps) {
  const { botUsername } = useConfig()
  const me = useMe()
  const client = useQueryClient()
  const navigate = useNavigate()
  const [stillTrying, setStillTrying] = useState(false)
  // The registration being asked about, so that the question can't reappear for a later one.
  const [asking, setAsking] = useState<string | null>(null)
  const path = `/events/${event.id}`
  // Otherwise the page stops showing a seat that is still held, and says nothing.
  const toLogin = (error: unknown) => {
    if (api.errorCode(error) === 'unauthenticated') void navigate(loginPath(path))
  }

  /* Show what the server said, together with the counts that go with it. */
  async function show(fresh: EventInfo | null, mine: EventInfo['myRegistration']) {
    // A refresh that left before the change would put the old answer back.
    await client.cancelQueries({ queryKey: keys.event(event.id) })
    client.setQueryData<EventInfo>(keys.event(event.id), (old) =>
      fresh && Boolean(fresh.myRegistration) === Boolean(mine)
        ? fresh
        : old && { ...old, myRegistration: mine },
    )
  }

  const register = useMutation({
    mutationFn: async () => {
      setStillTrying(false)
      const result = await retryWhileBusy(() => api.register(event.id), {
        onBusy: () => setStillTrying(true),
      })
      return { ...result, fresh: await reread(event.id) }
    },
    onSuccess: async ({ registration, created, fresh }) => {
      leave.reset()
      onArrive(created)
      await show(fresh, fresh?.myRegistration ?? registration)
    },
    onError: toLogin,
    onSettled: () => refreshEverywhere(client, event.id),
  })

  const leave = useMutation({
    mutationFn: async () => {
      await retryWhileBusy(() => api.giveUp(event.id))
      return reread(event.id)
    },
    onSuccess: async (fresh) => {
      register.reset()
      onArrive(false)
      await show(fresh, null)
    },
    onError: toLogin,
    onSettled: () => refreshEverywhere(client, event.id),
  })

  const mine = event.myRegistration
  const upcoming = event.status === 'upcoming'
  const seated = mine?.status === 'confirmed'
  const left = event.capacity - event.confirmedCount
  // An error about registering is over once the page has seen the registration, and one about
  // giving up once it has seen that it is gone. Kept, it would come back when the seat is given
  // up or taken again somewhere else, long after it stopped being true.
  useEffect(() => {
    if (mine && register.isError) register.reset()
    if (!mine && leave.isError) leave.reset()
  }, [mine, register, leave])
  // Only while the same thing can be tried again. A lost answer can turn out to have
  // been a yes, and then "we don't know if you got in" would no longer be true.
  const error = !upcoming
    ? null
    : register.isError && !mine
      ? problem(register.error, 'register')
      : leave.isError && mine
        ? problem(leave.error, 'give up')
        : null

  return (
    <>
      {/* The bar at the bottom of a phone holds only the person's state and what to do. */}
      <section
        aria-label="Your seat"
        className="sticky bottom-0 z-10 order-5 -mx-4 mt-auto space-y-3 border-t-2 border-ink bg-surface px-4 pt-3 pb-[max(0.75rem,env(safe-area-inset-bottom))] short:static short:order-2 lg:static lg:order-none lg:mx-0 lg:mt-6 lg:bg-transparent lg:px-0 lg:pt-4"
      >
        {/* Announced by screen readers whenever the person's own situation changes. */}
        <div role="status" className="space-y-1 empty:sr-only">
          {event.status === 'cancelled' ? (
            <p className="text-lg font-semibold">This event was called off.</p>
          ) : mine?.checkedInAt ? (
            <p className="text-lg font-semibold">
              <You>You’re checked in</You>
            </p>
          ) : seated ? (
            <p className="text-lg font-semibold">
              <You>You have a seat</You>
            </p>
          ) : mine ? (
            <>
              <p className="text-lg font-semibold">
                <You>You’re {ordinal(mine.waitlistPosition ?? 1)} in line</You>
              </p>
              <p>
                {upcoming
                  ? 'If someone cancels, the next person gets the seat and the bot tells you.'
                  : 'The event has started, so the line is closed.'}
              </p>
            </>
          ) : event.status === 'started' ? (
            <p className="text-lg font-semibold">Registration closed when the event started.</p>
          ) : register.isPending && stillTrying ? (
            <p>Lots of people are registering right now. Still trying.</p>
          ) : leave.isSuccess ? (
            <p>You’re not registered any more.</p>
          ) : null}
        </div>

        {/* A wide screen shows the drawing's caption right above, with the same count. */}
        {!mine && upcoming && left > 0 && (
          <p className="text-ink-soft lg:hidden">{plural(left, 'seat')} left</p>
        )}
        {!mine && upcoming && left <= 0 && (
          <p className="text-ink-soft">
            <span className="lg:hidden">All seats are taken. </span>Registering puts you in line.
          </p>
        )}

        {error && <ErrorText>{error}</ErrorText>}

        <div className="flex flex-wrap items-center gap-x-5 gap-y-2">
          {!mine && upcoming && me.data === null && (
            <>
              <Link className={`${button.primary} w-full`} to={loginPath(path)}>
                Register
              </Link>
              <p className="text-sm text-ink-soft">You log in first, then come back here.</p>
            </>
          )}
          {!mine && upcoming && me.data !== null && (
            <button
              type="button"
              className={`${button.primary} w-full`}
              aria-disabled={register.isPending}
              onClick={() => {
                // Even if /me failed: the server knows from the cookie who this is.
                if (!register.isPending) register.mutate()
              }}
            >
              {register.isPending
                ? stillTrying
                  ? 'Still trying'
                  : 'Registering'
                : register.isError && ['busy', 'offline'].includes(api.errorCode(register.error)!)
                  ? 'Try again'
                  : 'Register'}
            </button>
          )}
          {seated && event.status !== 'cancelled' && notOverYet(event.startsAt, asOf) && (
            <Link className={button.primary} to={`/tickets#${mine.id}`}>
              Show my QR code
            </Link>
          )}
          {mine && upcoming && !mine.checkedInAt && (
            <button
              type="button"
              className={button.quiet}
              aria-disabled={leave.isPending}
              onClick={() => {
                if (!leave.isPending) setAsking(mine.id)
              }}
            >
              {leave.isPending ? 'Giving it up' : seated ? 'Give up my seat' : 'Leave the line'}
            </button>
          )}
        </div>
      </section>

      <div className="order-4 space-y-1 py-4">
        {botUsername && (
          <p>
            <a
              className={`${link} inline-flex min-h-11 items-center`}
              href={`https://t.me/${botUsername}?start=e_${event.id.replaceAll('-', '')}`}
              target="_blank"
              rel="noreferrer"
            >
              Open in the Telegram bot
            </a>
          </p>
        )}
        {mine && me.data && upcoming && <NameLine me={me.data} />}
        <p>
          <Link className={`${link} inline-flex min-h-11 items-center`} to="/">
            All upcoming events
          </Link>
        </p>
      </div>

      {upcoming && mine && asking === mine.id && (
        <ConfirmDialog
          title={seated ? 'Give up your seat?' : 'Leave the line?'}
          keepLabel={seated ? 'Keep my seat' : 'Stay in line'}
          confirmLabel={seated ? 'Give up my seat' : 'Leave the line'}
          onKeep={() => setAsking(null)}
          onConfirm={() => {
            setAsking(null)
            leave.mutate()
          }}
        >
          {seated ? (
            <>
              <p>
                {event.waitlistCount > 0
                  ? 'The seat goes to the next person in line at once.'
                  : 'The seat goes to the next person who registers.'}
              </p>
              <p>If you register again you may have to wait in line.</p>
            </>
          ) : (
            <p>If you register again you start at the back of the line.</p>
          )}
        </ConfirmDialog>
      )}
    </>
  )
}

function You({ children }: { children: React.ReactNode }) {
  return (
    <span className="inline-block rounded-sm border border-ink bg-you px-2 py-0.5">{children}</span>
  )
}

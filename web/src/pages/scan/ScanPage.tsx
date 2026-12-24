import { useQuery, useQueryClient } from '@tanstack/react-query'
import { useContext, useEffect, useRef, useState, useSyncExternalStore } from 'react'
import { Link, useParams } from 'react-router'
import * as api from '../../api/api'
import { attendeesQuery, eventQuery } from '../../api/queries'
import { useConfig } from '../../app/config'
import { RequireLogin } from '../../components/RequireLogin'
import { button } from '../../components/ui'
import { count } from '../../lib/room'
import { formatTime } from '../../lib/time'
import { loginPath } from '../../lib/returnTo'
import { usePageTitle } from '../../lib/usePageTitle'
import { putAttendee } from '../organize/attendees'
import { NotFound } from '../NotFound'
import { Answer } from './Answer'
import { CameraError, ScannerContext, type CameraProblem } from './camera'
import { createDoor } from './door'
import { createFeedback } from './feedback'
import { FindByName } from './FindByName'
import { useWakeLock } from './useWakeLock'
import { describe } from './words'

/** A door is crowded; an answer that takes longer than this is no answer. */
const CHECK_TIMEOUT_MS = 8000
const MUTED_KEY = 'seatkz:muted'

export function ScanPage() {
  const { eventId = '' } = useParams()
  return (
    // The padding is for what stands in for the door: the login prompt and "not found".
    <div className="flex min-h-dvh flex-col px-4">
      <RequireLogin reason="Log in to check people in">
        {() => <Door key={eventId} eventId={eventId} />}
      </RequireLogin>
    </div>
  )
}

const PROBLEMS: Record<CameraProblem, { title: string; advice: string; retry: boolean }> = {
  insecure: {
    title: 'The camera needs a secure address',
    advice: 'Open this page with https:// at the start. Until then, find people by name.',
    retry: false,
  },
  denied: {
    title: 'Camera access is blocked',
    advice: 'Allow the camera for this site in your browser’s settings, then try again.',
    retry: true,
  },
  missing: {
    title: 'No camera found',
    advice: 'Use a phone with a camera, or find people by name.',
    retry: true,
  },
  failed: {
    title: 'The camera didn’t start',
    advice: 'Close other apps that use the camera, then try again.',
    retry: true,
  },
  stopped: {
    title: 'The camera stopped',
    advice: 'Close other apps that use the camera, then try again.',
    retry: true,
  },
  decoder: {
    title: 'The scanner didn’t load',
    advice: 'Check your connection and try again. You can still find people by name.',
    retry: true,
  },
}

function storedMuted(): boolean {
  try {
    return localStorage.getItem(MUTED_KEY) === 'yes'
  } catch {
    return false
  }
}

function Door({ eventId }: { eventId: string }) {
  const { timezone } = useConfig()
  const client = useQueryClient()
  const event = useQuery(eventQuery(eventId))
  const attendees = useQuery(attendeesQuery(eventId))
  usePageTitle(event.data ? `Door, ${event.data.title}` : 'Door')
  useWakeLock()

  const [muted, setMuted] = useState(storedMuted)
  const [feedback] = useState(() => createFeedback(storedMuted()))
  const [door] = useState(() =>
    createDoor({
      check: async (request) => {
        const answer = await api.checkIn(eventId, request, AbortSignal.timeout(CHECK_TIMEOUT_MS))
        await putAttendee(client, eventId, answer.attendee)
        return answer
      },
      onAnswer: (verdict) => feedback.answer(verdict.kind === 'in'),
    }),
  )
  const state = useSyncExternalStore(door.subscribe, door.getState)
  const [finding, setFinding] = useState(false)
  // A new number mounts the camera afresh, which is what "Try again" does.
  const [attempt, setAttempt] = useState(0)

  const refused = api.errorCode(attendees.error) ?? api.errorCode(event.error)
  const blocked = ['forbidden', 'event_not_found', 'invalid_request'].includes(refused!)

  useEffect(
    () => () => {
      door.destroy()
      feedback.close()
    },
    [door, feedback],
  )

  useEffect(() => door.pause(finding), [door, finding])

  if (refused === 'forbidden') {
    return <NotFound what="Only this club’s organizers can check people in" />
  }
  if (blocked) return <NotFound what="This event doesn’t exist" />

  const seated = attendees.data?.filter((p) => p.status === 'confirmed')
  const came = seated?.filter((p) => p.checkedInAt).length
  const words =
    state.status === 'answer' ? describe(state.verdict, (iso) => formatTime(iso, timezone)) : null
  // What an answer covers must be out of reach of the Tab key and of screen readers too.
  const covered = words !== null

  return (
    <div
      className="fixed inset-0 flex flex-col bg-ink text-white"
      onPointerDown={() => feedback.wake()}
    >
      <header
        inert={covered}
        className="on-dark flex items-center gap-3 px-4 pt-[max(0.5rem,env(safe-area-inset-top))] pb-2"
      >
        <Link
          className="inline-flex min-h-11 min-w-11 items-center font-semibold underline underline-offset-4"
          to={`/organize/events/${eventId}`}
        >
          Close
        </Link>
        <h1 className="min-w-0 flex-1 truncate text-center font-semibold">{event.data?.title}</h1>
        <button
          type="button"
          className="inline-flex min-h-11 items-center gap-1.5 font-semibold"
          aria-pressed={!muted}
          onClick={() => {
            const next = !muted
            setMuted(next)
            feedback.mute(next)
            try {
              localStorage.setItem(MUTED_KEY, next ? 'yes' : 'no')
            } catch {
              // Private windows may refuse; the choice then lasts for this visit.
            }
          }}
        >
          <SoundIcon muted={muted} />
          Sound
        </button>
      </header>

      <div inert={covered} className="relative min-h-0 flex-1 overflow-hidden">
        <CameraView key={attempt} onCodes={door.see} onRetry={() => setAttempt((n) => n + 1)} />
        {state.status === 'checking' && (
          <p className="absolute inset-x-0 bottom-4 mx-auto w-fit rounded-md bg-surface px-4 py-2 text-lg font-semibold text-ink">
            Checking{state.name ? ` ${state.name}` : ''}
          </p>
        )}
      </div>

      <footer
        inert={covered}
        className="on-dark flex flex-wrap items-center justify-between gap-3 px-4 pt-3 pb-[max(1rem,env(safe-area-inset-bottom))]"
      >
        <p className="font-display text-3xl font-semibold tabular-nums">
          {seated ? `${count(came!)} of ${count(seated.length)} came` : ''}
          {attendees.isError && (
            <span className="block font-sans text-sm font-normal">
              The count may be old: no connection.
            </span>
          )}
        </p>
        {/* Not during a check: its answer would arrive behind the list, unseen, and a pick
            made before it arrived would be thrown away. */}
        <button
          type="button"
          className={button.secondary}
          aria-disabled={state.status === 'checking'}
          onClick={() => {
            if (state.status !== 'checking') setFinding(true)
          }}
        >
          Find by name
        </button>
      </footer>

      {finding && (
        <FindByName
          people={attendees.data}
          onClose={() => setFinding(false)}
          onPick={(person) => {
            setFinding(false)
            door.pause(false)
            door.checkPerson(person)
          }}
        />
      )}

      {words && (
        <Answer
          words={words}
          kind={state.status === 'answer' ? state.verdict.kind : 'failed'}
          onDone={door.dismiss}
          onRetry={words.tone === 'none' ? door.retry : undefined}
          loginTo={
            state.status === 'answer' && state.verdict.kind === 'logged_out'
              ? loginPath(`/organize/events/${eventId}/scan`)
              : undefined
          }
        />
      )}

      {/* Read out at once. Kept on the page so that changes to it are noticed. */}
      <p aria-live="assertive" aria-atomic="true" className="sr-only">
        {words ? `${words.headline}. ${words.line}` : ''}
      </p>
    </div>
  )
}

type CameraViewProps = { onCodes: (...codes: string[]) => void; onRetry: () => void }

/** Mounting it switches the camera on; leaving the page switches it off. */
function CameraView({ onCodes, onRetry }: CameraViewProps) {
  const scanner = useContext(ScannerContext)
  const video = useRef<HTMLVideoElement>(null)
  const [camera, setCamera] = useState<'starting' | 'on' | CameraProblem>('starting')

  useEffect(() => {
    const leaving = new AbortController()
    const lost = () => setCamera('stopped')
    scanner(video.current!, onCodes, leaving.signal, lost).then(
      () => {
        if (!leaving.signal.aborted) setCamera('on')
      },
      (error: unknown) => {
        if (!leaving.signal.aborted) {
          setCamera(error instanceof CameraError ? error.problem : 'failed')
        }
      },
    )
    return () => leaving.abort()
  }, [scanner, onCodes])

  const problem = camera === 'on' || camera === 'starting' ? null : PROBLEMS[camera]

  return (
    <>
      <video
        ref={video}
        className="absolute inset-0 size-full object-cover"
        muted
        playsInline
        aria-label="Camera"
      />
      {camera === 'on' && (
        <div className="pointer-events-none absolute inset-0 grid place-items-center">
          <Viewfinder />
        </div>
      )}
      {camera === 'starting' && (
        <p className="absolute inset-0 grid place-items-center p-6 text-center text-lg">
          Starting the camera
        </p>
      )}
      {problem && (
        <div role="alert" className="on-dark absolute inset-0 flex flex-col overflow-y-auto p-6">
          {/* Margins, not justify-center, which cuts the top off large text for good. */}
          <div className="m-auto flex flex-col items-center gap-3 text-center">
            <p className="text-2xl font-bold text-balance">{problem.title}</p>
            <p className="max-w-sm text-lg">{problem.advice}</p>
            {problem.retry && (
              <button type="button" className={button.secondary} onClick={onRetry}>
                Try again
              </button>
            )}
          </div>
        </div>
      )}
    </>
  )
}

function Viewfinder() {
  return (
    <svg viewBox="0 0 100 100" className="w-[min(70vw,55vh)]" aria-hidden="true">
      <path
        d="M2 22V8a6 6 0 0 1 6-6h14M78 2h14a6 6 0 0 1 6 6v14M98 78v14a6 6 0 0 1-6 6H78M22 98H8a6 6 0 0 1-6-6V78"
        className="fill-none stroke-white [stroke-linecap:round] [stroke-width:2.5]"
      />
    </svg>
  )
}

function SoundIcon({ muted }: { muted: boolean }) {
  return (
    <svg viewBox="0 0 24 24" className="size-6" aria-hidden="true">
      <path d="M4 9h4l5-4v14l-5-4H4z" className="fill-current" />
      <path
        d={muted ? 'm16 9 6 6m0-6-6 6' : 'M16 8.5a5 5 0 0 1 0 7M18.5 6a8.5 8.5 0 0 1 0 12'}
        className="fill-none stroke-current [stroke-linecap:round] [stroke-width:2]"
      />
    </svg>
  )
}

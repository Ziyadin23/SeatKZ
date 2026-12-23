/*
 * What happens at the door, without a camera or a screen: which codes are worth
 * asking the server about, and what its answer means.
 */
import { errorCode } from '../../api/api'
import type { components } from '../../api/schema'
import type { CheckInRequest } from '../../api/client'

type CheckInResult = components['schemas']['CheckInResult']

export type Verdict =
  | { kind: 'in'; name: string }
  | { kind: 'already'; name: string; at: string | null }
  | {
      kind:
        | 'waitlist'
        | 'gave_up'
        | 'other_event'
        | 'unknown'
        | 'called_off'
        | 'offline'
        | 'logged_out'
        | 'forbidden'
      /** Known only when the person was picked from the list. */
      name?: string
    }
  | { kind: 'failed'; name?: string; message: string }

export type DoorState =
  | { status: 'scanning' }
  | { status: 'checking'; name?: string }
  | { status: 'answer'; verdict: Verdict }

/** A code must be out of view this long before it counts again. */
export const REARM_MS = 3000
/** After a lost connection, showing the ticket again should try again soon. */
export const OFFLINE_REARM_MS = 800
/** An answer stays up this long before the next person's code may replace it. */
export const MIN_SHOWN_MS = 1200
export const SHOWN_MS = { yes: 2500, no: 5000 }

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i

const KINDS: Record<string, Exclude<Verdict['kind'], 'in' | 'already' | 'failed'>> = {
  on_waitlist: 'waitlist',
  registration_cancelled: 'gave_up',
  ticket_for_another_event: 'other_event',
  ticket_not_found: 'unknown',
  invalid_request: 'unknown',
  event_cancelled: 'called_off',
  offline: 'offline',
  unauthenticated: 'logged_out',
  forbidden: 'forbidden',
}

type DoorOptions = {
  check: (request: CheckInRequest) => Promise<CheckInResult>
  onAnswer?: (verdict: Verdict) => void
}

export function createDoor({ check, onAnswer }: DoorOptions) {
  let state: DoorState = { status: 'scanning' }
  let paused = false
  let answeredAt = 0
  let timer: ReturnType<typeof setTimeout> | undefined
  let last: { request: CheckInRequest; name?: string } | undefined
  const listeners = new Set<() => void>()
  // Codes seen lately. Ticket codes are secrets: they live here and nowhere else.
  const seen = new Map<string, { at: number; rearm: number }>()

  function set(next: DoorState) {
    state = next
    listeners.forEach((listener) => listener())
  }

  function dismiss() {
    clearTimeout(timer)
    set({ status: 'scanning' })
  }

  async function verdictFor(request: CheckInRequest, name?: string): Promise<Verdict> {
    if (request.ticketCode !== undefined && !UUID.test(request.ticketCode)) {
      return { kind: 'unknown' }
    }
    try {
      const { result, attendee } = await check(request)
      return result === 'checked_in'
        ? { kind: 'in', name: attendee.name }
        : { kind: 'already', name: attendee.name, at: attendee.checkedInAt }
    } catch (error) {
      const kind = KINDS[errorCode(error) ?? '']
      if (kind) return { kind, name }
      const message = error instanceof Error ? error.message : 'Try again.'
      return { kind: 'failed', name, message }
    }
  }

  async function ask(request: CheckInRequest, name?: string) {
    clearTimeout(timer)
    last = { request, name }
    set({ status: 'checking', name })
    const verdict = await verdictFor(request, name)
    if (verdict.kind === 'offline' && request.ticketCode !== undefined) {
      const entry = seen.get(request.ticketCode)
      if (entry) entry.rearm = OFFLINE_REARM_MS
    }
    answeredAt = Date.now()
    set({ status: 'answer', verdict })
    onAnswer?.(verdict)
    timer = setTimeout(dismiss, verdict.kind === 'in' ? SHOWN_MS.yes : SHOWN_MS.no)
  }

  return {
    getState: () => state,
    subscribe(listener: () => void) {
      listeners.add(listener)
      return () => void listeners.delete(listener)
    },

    /** Call for every code in every frame the camera reads. */
    see(code: string) {
      const now = Date.now()
      const entry = seen.get(code)
      if (entry && now - entry.at <= entry.rearm) {
        entry.at = now
        return
      }
      // Not remembered when turned away, so that a later frame picks it up.
      if (paused || state.status === 'checking') return
      if (state.status === 'answer' && now - answeredAt < MIN_SHOWN_MS) return
      seen.set(code, { at: now, rearm: REARM_MS })
      void ask({ ticketCode: code })
    },

    /** Someone picked from the list, for a dead phone. */
    checkPerson(person: { registrationId: string; name: string }) {
      if (state.status === 'checking') return
      void ask({ registrationId: person.registrationId }, person.name)
    },

    retry() {
      if (last && state.status !== 'checking') void ask(last.request, last.name)
    },

    dismiss,
    /** While the list is open the camera is still on, but nothing it reads counts. */
    pause(value: boolean) {
      paused = value
    },
    destroy: () => clearTimeout(timer),
  }
}

export type Door = ReturnType<typeof createDoor>

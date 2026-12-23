import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '../../api/client'
import type { components } from '../../api/schema'
import { createDoor, MIN_SHOWN_MS, REARM_MS, SHOWN_MS, type Door } from './door'
import { describe as words } from './words'

type CheckInResult = components['schemas']['CheckInResult']

const code = (n: number) => `00000000-0000-4000-8000-00000000000${n}`

const answered = (result: CheckInResult['result'], name = 'Dana Serik'): CheckInResult => ({
  result,
  attendee: {
    registrationId: code(9),
    name,
    telegramUsername: null,
    status: 'confirmed',
    waitlistPosition: null,
    registeredAt: '2026-12-20T10:00:00Z',
    checkedInAt: '2026-12-24T13:04:00Z',
  },
})

const failure = (errorCode: string, status = 409) =>
  new ApiError({ code: errorCode, status, message: 'A plain sentence.' })

const check = vi.fn()
const onAnswer = vi.fn()
let door: Door

const wait = (ms: number) => vi.advanceTimersByTimeAsync(ms)

/** The camera reports what it sees several times a second. */
async function hold(ticket: string, ms: number) {
  for (let passed = 0; passed < ms; passed += 150) {
    door.see(ticket)
    await wait(150)
  }
}

beforeEach(() => {
  vi.useFakeTimers()
  check.mockReset().mockResolvedValue(answered('checked_in'))
  onAnswer.mockReset()
  door = createDoor({ check, onAnswer })
})

const verdict = () => {
  const state = door.getState()
  return state.status === 'answer' ? state.verdict : null
}

describe('each answer', () => {
  it('lets a person with a seat in', async () => {
    door.see(code(1))
    await wait(0)
    expect(check).toHaveBeenCalledWith({ ticketCode: code(1) })
    expect(verdict()).toEqual({ kind: 'in', name: 'Dana Serik' })
    expect(onAnswer).toHaveBeenCalledTimes(1)
  })

  it('says when a person already came in', async () => {
    check.mockResolvedValue(answered('already_checked_in'))
    door.see(code(1))
    await wait(0)
    expect(verdict()).toEqual({ kind: 'already', name: 'Dana Serik', at: '2026-12-24T13:04:00Z' })
  })

  it.each([
    ['on_waitlist', 'waitlist', 'stop'],
    ['registration_cancelled', 'gave_up', 'stop'],
    ['ticket_for_another_event', 'other_event', 'stop'],
    ['ticket_not_found', 'unknown', 'stop'],
    ['event_cancelled', 'called_off', 'stop'],
    ['offline', 'offline', 'none'],
    ['unauthenticated', 'logged_out', 'none'],
    ['forbidden', 'forbidden', 'none'],
    ['internal', 'failed', 'none'],
  ])('reads %s as %s', async (errorCode, kind, tone) => {
    check.mockRejectedValue(failure(errorCode))
    door.see(code(1))
    await wait(0)
    expect(verdict()).toMatchObject({ kind })
    expect(words(verdict()!, () => '18:04').tone).toBe(tone)
  })

  it('knows a code that is not a ticket without asking the server', async () => {
    door.see('https://t.me/some_bot')
    await wait(0)
    expect(check).not.toHaveBeenCalled()
    expect(verdict()).toEqual({ kind: 'unknown' })
  })

  it('goes back to scanning by itself, sooner after a yes', async () => {
    door.see(code(1))
    await wait(SHOWN_MS.yes)
    expect(door.getState()).toEqual({ status: 'scanning' })

    check.mockRejectedValue(failure('on_waitlist'))
    door.see(code(2))
    await wait(SHOWN_MS.yes)
    expect(verdict()).toMatchObject({ kind: 'waitlist' })
    await wait(SHOWN_MS.no - SHOWN_MS.yes)
    expect(door.getState()).toEqual({ status: 'scanning' })
  })
})

describe('a code held in front of the camera', () => {
  it('counts once, however long it stays', async () => {
    await hold(code(1), 12_000)
    expect(check).toHaveBeenCalledTimes(1)
    expect(door.getState()).toEqual({ status: 'scanning' })
  })

  it('counts again after it has been away', async () => {
    await hold(code(1), 1000)
    await wait(REARM_MS + 100)
    door.see(code(1))
    await wait(0)
    expect(check).toHaveBeenCalledTimes(2)
  })

  it('counts once while a slow answer is on its way', async () => {
    let answer!: (result: CheckInResult) => void
    check.mockReturnValue(new Promise<CheckInResult>((resolve) => (answer = resolve)))
    await hold(code(1), 5000)
    expect(door.getState()).toEqual({ status: 'checking', name: undefined })
    answer(answered('checked_in'))
    await hold(code(1), 3000)
    expect(check).toHaveBeenCalledTimes(1)
  })

  it('does not alternate when two phones are in view', async () => {
    for (let i = 0; i < 60; i++) {
      door.see(code(1))
      door.see(code(2))
      await wait(150)
    }
    expect(check).toHaveBeenCalledTimes(2)
  })
})

describe('the next person', () => {
  it('can be scanned over the last answer, once it has been readable', async () => {
    door.see(code(1))
    await wait(MIN_SHOWN_MS - 100)
    door.see(code(2))
    expect(check).toHaveBeenCalledTimes(1)
    await wait(100)
    door.see(code(2))
    await wait(0)
    expect(check).toHaveBeenCalledTimes(2)
  })
})

describe('a lost connection', () => {
  beforeEach(() => {
    check.mockRejectedValue(failure('offline', 0))
  })

  it('does not repeat while the code is held there', async () => {
    await hold(code(1), 8000)
    expect(check).toHaveBeenCalledTimes(1)
  })

  it('tries again when the ticket is shown again', async () => {
    door.see(code(1))
    await wait(1500)
    check.mockResolvedValue(answered('checked_in'))
    door.see(code(1))
    await wait(0)
    expect(verdict()).toMatchObject({ kind: 'in' })
  })

  it('tries again on request', async () => {
    door.see(code(1))
    await wait(0)
    check.mockResolvedValue(answered('checked_in'))
    door.retry()
    await wait(0)
    expect(check).toHaveBeenLastCalledWith({ ticketCode: code(1) })
    expect(verdict()).toMatchObject({ kind: 'in' })
  })
})

it('ignores the camera while the list is open, then picks the code up', async () => {
  door.pause(true)
  door.see(code(1))
  expect(check).not.toHaveBeenCalled()
  door.pause(false)
  door.see(code(1))
  expect(check).toHaveBeenCalledTimes(1)
})

it('checks in a person picked from the list, and names them in a refusal', async () => {
  check.mockRejectedValue(failure('on_waitlist'))
  door.checkPerson({ registrationId: code(9), name: 'Dana Serik' })
  await wait(0)
  expect(check).toHaveBeenCalledWith({ registrationId: code(9) })
  expect(words(verdict()!, () => '')).toMatchObject({ headline: 'Dana Serik', tone: 'stop' })
})

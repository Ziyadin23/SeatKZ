import { beforeEach, describe, expect, it, vi } from 'vitest'
import { ApiError } from '../../api/client'
import type { components } from '../../api/schema'
import { createDoor, GONE_MS, MIN_SHOWN_MS, REARM_MS, SHOWN_MS, type Door } from './door'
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

/** The camera reports what it sees several times a second, all the codes of a picture at once. */
async function hold(ms: number, ...codes: string[]) {
  for (let passed = 0; passed < ms; passed += 150) {
    door.see(...codes)
    await wait(150)
  }
}

beforeEach(() => {
  vi.useFakeTimers()
  check.mockReset().mockResolvedValue(answered('checked_in'))
  onAnswer.mockReset()
  door = createDoor({ check, onAnswer })
})

const asked = () => check.mock.calls.map(([request]) => request.ticketCode)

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
    await hold(12_000, code(1))
    expect(check).toHaveBeenCalledTimes(1)
    expect(door.getState()).toEqual({ status: 'scanning' })
  })

  it('counts again after it has been away', async () => {
    await hold(1000, code(1))
    await wait(REARM_MS + 100)
    door.see(code(1))
    await wait(0)
    expect(check).toHaveBeenCalledTimes(2)
  })

  it('counts once while a slow answer is on its way', async () => {
    let answer!: (result: CheckInResult) => void
    check.mockReturnValue(new Promise<CheckInResult>((resolve) => (answer = resolve)))
    await hold(5000, code(1))
    expect(door.getState()).toEqual({ status: 'checking', name: undefined })
    answer(answered('checked_in'))
    await hold(3000, code(1))
    expect(check).toHaveBeenCalledTimes(1)
  })

  it('does not alternate when two refused phones are in view', async () => {
    check.mockRejectedValue(failure('on_waitlist'))
    await hold(9000, code(1), code(2))
    expect(check).toHaveBeenCalledTimes(2)
  })
})

describe('two codes in one picture', () => {
  const tonight = code(1)
  const nextWeek = code(2)
  const poster = 'WIFI:S:campus;P:secret;;'
  const friend = code(3)

  /** Every ticket gets a yes, but the one for next week. */
  beforeEach(() => {
    check.mockImplementation(async ({ ticketCode }) => {
      if (ticketCode === nextWeek) throw failure('ticket_for_another_event')
      return answered('checked_in', ticketCode === friend ? 'Erlan' : 'Dana')
    })
  })

  it.each([
    ['next week’s ticket', nextWeek],
    ['a code that is no ticket', poster],
    ['a friend’s ticket', friend],
  ])('lets a yes stand beside %s', async (_, other) => {
    await hold(MIN_SHOWN_MS + 300, tonight, other)
    expect(verdict()).toEqual({ kind: 'in', name: 'Dana' })
    await hold(10_000, tonight, other)
    expect(door.getState()).toEqual({ status: 'scanning' })
    expect(asked()).toEqual([tonight])
    expect(onAnswer).toHaveBeenCalledTimes(1)
  })

  it('does so for someone who already came in, too', async () => {
    check.mockResolvedValue(answered('already_checked_in'))
    await hold(10_000, tonight, nextWeek)
    expect(asked()).toEqual([tonight])
  })

  it.each([
    ['next week’s ticket', nextWeek],
    ['a code that is no ticket', poster],
  ])('follows a refusal with the right ticket: %s read first', async (_, other) => {
    await hold(150, other, tonight)
    expect(verdict()).toMatchObject({ kind: other === poster ? 'unknown' : 'other_event' })
    await hold(MIN_SHOWN_MS + 150, other, tonight)
    expect(verdict()).toEqual({ kind: 'in', name: 'Dana' })
    await hold(10_000, other, tonight)
    expect(onAnswer).toHaveBeenCalledTimes(2)
  })

  it('reads the second student about a second after the first has walked in', async () => {
    await hold(3000, tonight, friend)
    await hold(GONE_MS - 150, friend)
    expect(asked()).toEqual([tonight])
    await hold(450, friend)
    expect(asked()).toEqual([tonight, friend])
    expect(verdict()).toEqual({ kind: 'in', name: 'Erlan' })
  })

  it('refuses the second student’s wrong ticket once the first has left', async () => {
    await hold(3000, tonight, nextWeek)
    await hold(GONE_MS + 300, nextWeek)
    expect(verdict()).toMatchObject({ kind: 'other_event' })
  })

  it('stays quiet about a poster when the student beside it has walked in', async () => {
    await hold(300, tonight, poster)
    await hold(10_000, poster)
    expect(onAnswer).toHaveBeenCalledTimes(1)
    // Nor does it get in the way of the next student.
    await hold(300, poster, friend)
    expect(verdict()).toEqual({ kind: 'in', name: 'Erlan' })
  })

  it('refuses the next student’s wrong ticket as soon as ever', async () => {
    await hold(300, tonight)
    await hold(MIN_SHOWN_MS, nextWeek)
    expect(verdict()).toMatchObject({ kind: 'other_event' })
  })

  it('counts a picture with both from while the question was on its way', async () => {
    let answer!: (result: CheckInResult) => void
    check.mockReturnValueOnce(new Promise<CheckInResult>((resolve) => (answer = resolve)))
    await hold(150, tonight)
    await hold(150, tonight, nextWeek)
    answer(answered('checked_in'))
    await hold(MIN_SHOWN_MS, tonight)
    // From here on the camera misses tonight's ticket in a picture or two.
    await hold(300, nextWeek)
    expect(asked()).toEqual([tonight])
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
    await hold(8000, code(1))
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

  it('is as patient as ever with a ticket that got through on the second try', async () => {
    door.see(code(1))
    await wait(0)
    check.mockResolvedValue(answered('checked_in'))
    door.retry()
    // The camera misses the ticket for a moment. It mustn't now read as already used.
    await wait(1500)
    door.see(code(1))
    await wait(0)
    expect(check).toHaveBeenCalledTimes(2)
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

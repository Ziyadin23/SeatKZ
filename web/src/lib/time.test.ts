// This test moves the process between time zones, which needs Node's `process`.
/// <reference types="node" />
import { afterAll, describe, expect, it } from 'vitest'
import {
  dayKey,
  formatDay,
  formatTime,
  fromWallTime,
  relativeDay,
  toWallTime,
  zoneName,
  zoneToCalculateWith,
} from './time'

const ALMATY = 'Asia/Almaty'
const machine = process.env.TZ

// Node re-reads TZ when it changes, so one run can stand in for several phones.
const phones = ['America/St_Johns', 'Pacific/Chatham', 'UTC', 'Asia/Almaty']

afterAll(() => {
  process.env.TZ = machine
})

it('runs its other tests away from the zone of the events', () => {
  expect(machine).not.toBe(ALMATY)
  expect(new Date(2026, 0, 1).getTimezoneOffset()).not.toBe(-300)
})

describe.each(phones)('on a phone set to %s', (zone) => {
  const onPhone = <T>(run: () => T) => {
    process.env.TZ = zone
    return run()
  }

  it('shows a UTC time as the time in Almaty', () => {
    onPhone(() => {
      expect(formatTime('2026-12-24T13:00:00Z', ALMATY)).toBe('18:00')
      expect(toWallTime('2026-12-24T13:00:00Z', ALMATY)).toBe('2026-12-24T18:00')
      expect(formatDay('2026-12-24T13:00:00Z', ALMATY, new Date('2026-12-23T00:00:00Z'))).toBe(
        'Thursday 24 December',
      )
    })
  })

  it('reads a typed time as the time in Almaty', () => {
    onPhone(() => {
      expect(fromWallTime('2026-12-24T18:00', ALMATY)).toBe('2026-12-24T13:00:00.000Z')
      // Just after midnight there is still the day before in UTC.
      expect(fromWallTime('2027-01-01T00:30', ALMATY)).toBe('2026-12-31T19:30:00.000Z')
    })
  })

  it('puts a late evening on the Almaty day', () => {
    onPhone(() => {
      expect(dayKey('2026-12-24T19:30:00Z', ALMATY)).toBe('2026-12-25')
      const now = new Date('2026-12-24T19:00:00Z')
      expect(relativeDay('2026-12-24T19:30:00Z', ALMATY, now)).toBe('Today')
      expect(relativeDay('2026-12-25T19:30:00Z', ALMATY, now)).toBe('Tomorrow')
      expect(relativeDay('2026-12-27T10:00:00Z', ALMATY, now)).toBeNull()
    })
  })
})

it('converts both ways in a zone with daylight saving', () => {
  const zone = 'Europe/London'
  for (const wall of ['2027-01-15T12:00', '2027-07-15T12:00', '2027-03-28T02:30']) {
    expect(toWallTime(fromWallTime(wall, zone)!, zone)).toBe(wall)
  }
  expect(fromWallTime('2027-07-15T12:00', zone)).toBe('2027-07-15T11:00:00.000Z')
})

it('refuses what is not a time', () => {
  expect(fromWallTime('', ALMATY)).toBeNull()
  expect(fromWallTime('tomorrow', ALMATY)).toBeNull()
})

it('names the zone', () => {
  const at = new Date('2026-12-24T00:00:00Z')
  expect(zoneName(ALMATY, ALMATY, at)).toBe('Almaty time (GMT+5)')
  expect(zoneName('Etc/GMT-5', ALMATY, at)).toBe('Almaty time (GMT+5)')
})

describe('the zone to calculate with', () => {
  const now = '2026-12-27T09:00:00Z'
  const pick = (timeZone: string, minutes: number, at = now) =>
    zoneToCalculateWith(timeZone, minutes, Date.parse(at))

  it('is the zone itself where the browser agrees with the server', () => {
    expect(pick(ALMATY, 300)).toBe(ALMATY)
    // Not a fixed zone, which would miss the next change of the clocks.
    expect(pick('Europe/London', 60, '2027-07-15T12:00:00Z')).toBe('Europe/London')
  })

  // Omsk is at UTC+6, where a browser with old zone data still has Almaty.
  it('is a fixed zone with the server’s offset where the browser disagrees', () => {
    expect(pick('Asia/Omsk', 300)).toBe('Etc/GMT-5')
    const hours = [
      [300, '14:00'],
      [0, '09:00'],
      [-180, '06:00'],
      [-720, '21:00'],
      [840, '23:00'],
    ] as const
    for (const [minutes, shown] of hours) {
      expect(formatTime(now, pick('Asia/Omsk', minutes))).toBe(shown)
    }
  })

  it('stays the zone itself when there is no fixed zone for the offset', () => {
    for (const minutes of [330, -210, 900, -780]) {
      expect(pick('Asia/Omsk', minutes)).toBe('Asia/Omsk')
    }
  })
})

/*
 * An event happens in a place, so its time is that place's time. Everything here
 * takes the zone from the server's config and ignores the phone's own setting.
 */

type WallClock = { year: number; month: number; day: number; hour: number; minute: number }

function wallClock(instant: number, timeZone: string): WallClock {
  const parts = new Intl.DateTimeFormat('en-GB', {
    timeZone,
    year: 'numeric',
    month: '2-digit',
    day: '2-digit',
    hour: '2-digit',
    minute: '2-digit',
    hourCycle: 'h23',
  }).formatToParts(instant)
  const part = (type: Intl.DateTimeFormatPartTypes) =>
    Number(parts.find((p) => p.type === type)?.value)
  return {
    year: part('year'),
    month: part('month'),
    day: part('day'),
    hour: part('hour'),
    minute: part('minute'),
  }
}

const asUtc = (w: WallClock) => Date.UTC(w.year, w.month - 1, w.day, w.hour, w.minute)

/** How far the zone's clock is ahead of UTC at that instant, in milliseconds. */
const offsetAt = (instant: number, timeZone: string) =>
  asUtc(wallClock(instant, timeZone)) - Math.floor(instant / 60_000) * 60_000

/**
 * The zone to calculate with, given how far the server says its clock is ahead of UTC at `at`.
 * A browser's zone data can be old: one from before March 2024 still has Almaty at UTC+6 and would
 * show every event an hour late. Where the browser disagrees, a fixed zone takes over.
 */
export function zoneToCalculateWith(
  timeZone: string,
  utcOffsetMinutes: number,
  at: number,
): string {
  if (offsetAt(at, timeZone) === utcOffsetMinutes * 60_000) return timeZone
  const hours = utcOffsetMinutes / 60
  // There are fixed zones for these alone. For anything else, a doubtful zone beats an error.
  if (!Number.isInteger(hours) || hours < -12 || hours > 14) return timeZone
  // In these names the sign is the other way round: Etc/GMT-5 is five hours ahead of UTC.
  return `Etc/GMT${hours > 0 ? '-' : '+'}${Math.abs(hours)}`
}

const two = (n: number) => String(n).padStart(2, '0')

const dateKey = (w: WallClock) => `${w.year}-${two(w.month)}-${two(w.day)}`

/** RFC 3339 to the value of a `datetime-local` input, in the given zone. */
export function toWallTime(iso: string, timeZone: string): string {
  const w = wallClock(Date.parse(iso), timeZone)
  return `${dateKey(w)}T${two(w.hour)}:${two(w.minute)}`
}

/** The value of a `datetime-local` input, read as a time in the given zone. */
export function fromWallTime(value: string, timeZone: string): string | null {
  const match = /^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2})/.exec(value)
  if (!match) return null
  const [, year, month, day, hour, minute] = match.map(Number)
  const wanted = asUtc({
    year: year!,
    month: month!,
    day: day!,
    hour: hour!,
    minute: minute!,
  })
  // The offset depends on the instant we are looking for, so guess and correct once.
  const first = wanted - offsetAt(wanted, timeZone)
  const second = wanted - offsetAt(first, timeZone)
  const instant = asUtc(wallClock(second, timeZone)) === wanted ? second : first
  return new Date(instant).toISOString()
}

export const dayKey = (iso: string, timeZone: string) =>
  dateKey(wallClock(Date.parse(iso), timeZone))

export function formatTime(iso: string, timeZone: string): string {
  const w = wallClock(Date.parse(iso), timeZone)
  return `${two(w.hour)}:${two(w.minute)}`
}

/** "Thursday 24 December", with the year only when it isn't this one. */
export function formatDay(iso: string, timeZone: string, now = new Date()): string {
  const instant = Date.parse(iso)
  const sameYear = wallClock(instant, timeZone).year === wallClock(now.getTime(), timeZone).year
  const parts = new Intl.DateTimeFormat('en-GB', {
    timeZone,
    weekday: 'long',
    day: 'numeric',
    month: 'long',
    year: sameYear ? undefined : 'numeric',
  }).formatToParts(instant)
  // en-GB puts a comma after the weekday in some engines and not in others.
  return parts
    .map((p) => p.value)
    .join('')
    .replace(',', '')
}

export const formatDayAndTime = (iso: string, timeZone: string, now = new Date()) =>
  `${formatDay(iso, timeZone, now)} at ${formatTime(iso, timeZone)}`

/** "Today" or "Tomorrow" when that is true where the event is. */
export function relativeDay(iso: string, timeZone: string, now = new Date()): string | null {
  const key = dayKey(iso, timeZone)
  const today = wallClock(now.getTime(), timeZone)
  if (key === dateKey(today)) return 'Today'
  const tomorrow = new Date(Date.UTC(today.year, today.month - 1, today.day + 1))
  return key === tomorrow.toISOString().slice(0, 10) ? 'Tomorrow' : null
}

/** "Almaty time (GMT+5)". `cityZone` names the city, which a fixed zone can't. */
export function zoneName(timeZone: string, cityZone = timeZone, at = new Date()): string {
  const city = cityZone.split('/').pop()!.replaceAll('_', ' ')
  const offset = new Intl.DateTimeFormat('en-GB', { timeZone, timeZoneName: 'shortOffset' })
    .formatToParts(at)
    .find((p) => p.type === 'timeZoneName')?.value
  return `${city} time (${offset})`
}

// Events have no end time, and people arrive late. For this long after its start an event still
// counts as on: its ticket shows the QR code and its organizers find it among the current ones.
const DOOR_OPEN_MS = 6 * 60 * 60 * 1000

export const notOverYet = (startsAt: string, now: number) =>
  Date.parse(startsAt) > now - DOOR_OPEN_MS

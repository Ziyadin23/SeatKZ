/* The numbers behind the drawing of an event's seats. */

const MAX_MARKS = 400
const SEATS_PER_MARK = [1, 2, 5, 10, 25, 50]

export function seatsPerMark(capacity: number): number {
  return (
    SEATS_PER_MARK.find((size) => Math.ceil(capacity / size) <= MAX_MARKS) ??
    Math.ceil(capacity / MAX_MARKS)
  )
}

/**
 * How many of `marks` to fill. A mark that stands for several seats rounds down,
 * but one taken seat is never drawn as an empty room, and a room with a free seat
 * is never drawn as full.
 */
export function filledMarks(taken: number, capacity: number, marks: number): number {
  if (taken >= capacity) return marks
  if (taken <= 0) return 0
  return Math.min(marks - 1, Math.max(1, Math.floor((taken * marks) / capacity)))
}

/** Seats to a row. Even from two up, so that an aisle splits it into halves. */
export function seatsPerRow(marks: number): number {
  if (marks <= 1) return 1
  const wide = Math.ceil(Math.sqrt(marks * 1.9))
  return Math.min(24, marks, wide + (wide % 2))
}

const number = new Intl.NumberFormat('en-US')
export const count = (n: number) => number.format(n)

export const plural = (n: number, one: string, many = `${one}s`) =>
  `${count(n)} ${n === 1 ? one : many}`

/** The room in words, for people who don't see the drawing and for those who do. */
export function seatsSentence(capacity: number, taken: number, waiting = 0): string {
  const left = Math.max(0, capacity - taken)
  const sentence = `${count(taken)} of ${plural(capacity, 'seat')} taken, ${
    left === 0 ? 'none' : count(left)
  } left`
  return waiting > 0 ? `${sentence}, ${count(waiting)} in line` : sentence
}

export function ordinal(n: number): string {
  const tens = n % 100
  if (tens >= 11 && tens <= 13) return `${count(n)}th`
  const suffix = ['th', 'st', 'nd', 'rd'][n % 10] ?? 'th'
  return `${count(n)}${suffix}`
}

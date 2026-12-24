import { chair } from '../lib/chair'
import { count, filledMarks, ordinal, plural, seatsSentence } from '../lib/room'
import type { Mine } from './Room'

const MARKS = 20
const PITCH = 12.5
const IN_LINE = 5

type SeatRowProps = { capacity: number; taken: number; waiting: number; mine: Mine }

/** The room in one row, for the list of events. */
export function SeatRow({ capacity, taken, waiting, mine }: SeatRowProps) {
  const seated = mine?.status === 'confirmed'
  const position = mine?.status === 'waitlisted' ? (mine.waitlistPosition ?? 1) : null
  const takenSeats = position !== null ? capacity : Math.max(taken, seated ? 1 : 0)
  const inLine = Math.max(waiting, position ?? 0)

  const marks = Math.min(capacity, MARKS)
  const filled = filledMarks(takenSeats, capacity, marks)
  const queue = Math.min(inLine, IN_LINE)
  const myPlace = position === null ? null : Math.min(position, IN_LINE) - 1
  const queueLeft = marks * PITCH + 8
  const width = queue > 0 ? queueLeft + queue * PITCH : marks * PITCH

  const left = capacity - takenSeats
  const words = seated
    ? 'You have a seat'
    : position !== null
      ? `You’re ${ordinal(position)} in line`
      : left > 0
        ? `${plural(left, 'seat')} left`
        : inLine > 0
          ? `Full, ${count(inLine)} in line`
          : 'Full'

  return (
    <span className="flex flex-col items-start gap-1 sm:flex-row sm:items-center sm:gap-x-3">
      <svg
        viewBox={`-1 -1 ${width + 2} 12`}
        width={(width + 2) * 0.76}
        height={12 * 0.76}
        className="h-auto max-w-full shrink-0"
        aria-hidden="true"
        focusable="false"
      >
        {Array.from({ length: marks }, (_, i) => (
          <path
            key={i}
            d={chair(i * PITCH, 0)}
            className={
              seated && i === filled - 1
                ? 'fill-you stroke-ink [stroke-width:1.8]'
                : i < filled
                  ? 'fill-sky'
                  : 'fill-surface stroke-seat-line [stroke-width:1.3]'
            }
          />
        ))}
        {Array.from({ length: queue }, (_, i) => (
          <circle
            key={i}
            cx={queueLeft + i * PITCH + 5}
            cy={5}
            r={4.5}
            className={i === myPlace ? 'fill-you stroke-ink [stroke-width:1.8]' : 'fill-sky'}
          />
        ))}
      </svg>
      <span
        aria-hidden="true"
        className={`text-sm ${
          mine ? 'rounded-sm border border-ink bg-you px-1.5 font-semibold' : 'text-ink-soft'
        }`}
      >
        {words}
      </span>
      <span className="sr-only">
        {seatsSentence(capacity, takenSeats, inLine)}.{mine ? ` ${words}.` : ''}
      </span>
    </span>
  )
}

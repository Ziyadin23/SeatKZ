import { useState } from 'react'
import { chair } from '../lib/chair'
import { count, filledMarks, seatsPerMark, seatsPerRow, seatsSentence } from '../lib/room'

export type Mine = { status: 'confirmed' | 'waitlisted'; waitlistPosition: number | null } | null

const PITCH = 13
const SEAT = 10
const WALL = 10
const STAGE = 12
const QUEUE_ROWS = 3

// A seat that somebody else takes or gives up while you watch changes its colour softly. Your own
// mark has its arrival instead. The clear outline lets the free seat's outline fade, not jump.
const soft = 'transition-[fill,stroke] duration-400'
const taken = `fill-sky stroke-transparent ${soft}`
const free = `fill-surface stroke-seat-line [stroke-width:1.2] ${soft}`
const you = 'fill-you stroke-ink [stroke-width:1.6]'

type RoomProps = {
  capacity: number
  taken: number
  waiting: number
  mine: Mine
  /** True when this visit's registration just put the person here. */
  arriving?: boolean
}

export function Room(props: RoomProps) {
  const { capacity, mine, arriving = false } = props
  const seated = mine?.status === 'confirmed'
  const position = mine?.status === 'waitlisted' ? (mine.waitlistPosition ?? 1) : null

  // The person's own answer can be newer than the counts. Never draw a room that
  // contradicts it: a seat is one of the taken ones, and a line means a full room.
  const takenSeats = position !== null ? capacity : Math.max(props.taken, seated ? 1 : 0)
  const waiting = Math.max(props.waiting, position ?? 0)

  const perMark = seatsPerMark(capacity)
  const marks = Math.ceil(capacity / perMark)
  const filled = filledMarks(takenSeats, capacity, marks)

  // Seats aren't numbered, so which mark is "you" means nothing. It is the newest
  // taken one, and then it stays put while others fill in after it.
  const [remembered, setRemembered] = useState<number | null>(null)
  const myMark = seated ? Math.min(remembered ?? filled - 1, filled - 1) : null
  if (myMark !== remembered) setRemembered(myMark)

  const columns = seatsPerRow(marks)
  const rows = Math.ceil(marks / columns)
  const aisle = columns >= 6 && columns % 2 === 0 ? 9 : 0
  const roomWidth = Math.max(columns * PITCH - (PITCH - SEAT) + aisle + WALL * 2, 6 * PITCH)
  const seatsLeft = (roomWidth - (columns * PITCH - (PITCH - SEAT) + aisle)) / 2
  // In front of a single row the curve reads as a face over two eyes, not as a stage.
  const stage = rows >= 2
  const front = WALL + (stage ? STAGE : 0)
  const roomHeight = front + rows * PITCH - (PITCH - SEAT) + WALL
  const seatShape = (i: number) => {
    const column = i % columns
    const x = seatsLeft + column * PITCH + (column >= columns / 2 ? aisle : 0)
    return chair(x, front + Math.floor(i / columns) * PITCH)
  }
  const width = Math.max(roomWidth, 12 * PITCH)

  const doorFrom = 8
  const doorTo = doorFrom + 2 * PITCH

  // The line starts under the door and runs to the right.
  const perRow = Math.floor((width - doorFrom - PITCH) / PITCH) + 1
  const room = perRow * QUEUE_ROWS
  const drawn = Math.min(waiting, room)
  const cut = waiting > room
  const myPlace = position === null ? null : position <= drawn - (cut ? 2 : 0) ? position - 1 : -1
  const queueRows = Math.ceil(drawn / perRow)
  const queueTop = roomHeight + 16
  const height = waiting > 0 ? queueTop + queueRows * PITCH : roomHeight + 12

  return (
    <figure className="m-0">
      <svg
        viewBox={`-1 -1 ${width + 2} ${height + 2}`}
        className="block h-auto w-full"
        style={{ maxWidth: width * 2.1 }}
        aria-hidden="true"
        focusable="false"
      >
        {/* The walls, open at the door. */}
        <path
          d={`M${doorTo} ${roomHeight}H${roomWidth - 6}a6 6 0 0 0 6-6V6a6 6 0 0 0-6-6H6a6 6 0 0 0-6 6v${roomHeight - 12}a6 6 0 0 0 6 6H${doorFrom}`}
          className="fill-none stroke-ink-soft [stroke-linecap:round] [stroke-width:1.5]"
        />
        {/* The door posts, so that the opening reads as a door. */}
        <path
          d={`M${doorFrom} ${roomHeight - 4}v8M${doorTo} ${roomHeight - 4}v8`}
          className="fill-none stroke-ink-soft [stroke-linecap:round] [stroke-width:2.5]"
        />
        {/* The stage, curved, which tells the front of the room from the back. */}
        {stage && (
          <path
            data-part="stage"
            d={`M${roomWidth * 0.24} 11Q${roomWidth / 2} 2 ${roomWidth * 0.76} 11`}
            className="fill-none stroke-ink-soft [stroke-linecap:round] [stroke-width:2.5]"
          />
        )}

        {Array.from({ length: marks }, (_, i) => {
          const isMine = i === myMark
          return (
            <path
              key={i}
              d={seatShape(i)}
              data-mark={isMine ? 'you' : i < filled ? 'taken' : 'free'}
              className={`${isMine ? you : i < filled ? taken : free}${isMine && arriving ? ' seat-arrive' : ''}`}
            />
          )
        })}
        {myMark !== null && arriving && (
          <path
            d={seatShape(myMark)}
            className="seat-ring fill-none stroke-you [stroke-width:1.5]"
          />
        )}

        {Array.from({ length: drawn }, (_, i) => {
          const x = doorFrom + 6 + (i % perRow) * PITCH
          const y = queueTop + Math.floor(i / perRow) * PITCH
          // Past the end of the drawing: a gap, then the person, or three small dots.
          if (cut && i >= drawn - 2) {
            const lastOne = i === drawn - 1
            if (position !== null && myPlace === -1) {
              if (!lastOne) return <Gap key={i} x={x} y={y} />
              return (
                <circle
                  key={i}
                  cx={x}
                  cy={y}
                  r={5}
                  data-mark="you-waiting"
                  className={`${you}${arriving ? ' line-join' : ''}`}
                />
              )
            }
            if (lastOne) return <Gap key={i} x={x} y={y} />
          }
          const isMine = i === myPlace
          return (
            <circle
              key={i}
              cx={x}
              cy={y}
              r={isMine ? 5 : 4.5}
              data-mark={isMine ? 'you-waiting' : 'waiting'}
              className={`${isMine ? you : taken}${isMine && arriving ? ' line-join' : ''}`}
            />
          )
        })}
      </svg>
      <figcaption className="mt-2 text-sm text-ink-soft">
        {seatsSentence(capacity, takenSeats, waiting)}
        {perMark > 1 && <span className="block">Each mark is {count(perMark)} seats.</span>}
      </figcaption>
    </figure>
  )
}

function Gap({ x, y }: { x: number; y: number }) {
  return (
    <g className="fill-ink-soft">
      {[-4, 0, 4].map((dx) => (
        <circle key={dx} cx={x + dx} cy={y} r={1.2} />
      ))}
    </g>
  )
}

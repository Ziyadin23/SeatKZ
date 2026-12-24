import { render } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { filledMarks, ordinal, seatsPerMark, seatsPerRow, seatsSentence } from '../lib/room'
import { Room, type Mine } from './Room'

function draw(capacity: number, taken: number, waiting = 0, mine: Mine = null) {
  const { container } = render(
    <Room capacity={capacity} taken={taken} waiting={waiting} mine={mine} />,
  )
  const marks = (kind: string) => container.querySelectorAll(`[data-mark="${kind}"]`).length
  return {
    taken: marks('taken'),
    free: marks('free'),
    you: marks('you'),
    waiting: marks('waiting'),
    youWaiting: marks('you-waiting'),
    caption: container.querySelector('figcaption')!.textContent,
  }
}

describe('the room', () => {
  it.each([
    // capacity, taken, marks filled, marks free, caption
    [1, 0, 0, 1, '0 of 1 seat taken, 1 left'],
    [1, 1, 1, 0, '1 of 1 seat taken, none left'],
    [100, 88, 88, 12, '88 of 100 seats taken, 12 left'],
    [400, 399, 399, 1, '399 of 400 seats taken, 1 left'],
    [401, 400, 200, 1, '400 of 401 seats taken, 1 leftEach mark is 2 seats.'],
    [401, 1, 1, 200, '1 of 401 seats taken, 400 leftEach mark is 2 seats.'],
    [10_000, 5000, 200, 200, '5,000 of 10,000 seats taken, 5,000 leftEach mark is 25 seats.'],
    [10_000, 9999, 399, 1, '9,999 of 10,000 seats taken, 1 leftEach mark is 25 seats.'],
    [10_000, 10_000, 400, 0, '10,000 of 10,000 seats taken, none leftEach mark is 25 seats.'],
  ])('%i seats with %i taken', (capacity, taken, filled, free, caption) => {
    expect(draw(capacity, taken)).toMatchObject({ taken: filled, free, you: 0, caption })
  })

  it.each([
    [1, false],
    [3, false],
    [5, true],
    [100, true],
  ])('draws a stage for %i seats only with two rows to face it: %s', (capacity, stage) => {
    const { container } = render(<Room capacity={capacity} taken={0} waiting={0} mine={null} />)
    expect(container.querySelector('[data-part="stage"]') !== null).toBe(stage)
  })

  it('never draws more than 400 marks', () => {
    for (const capacity of [1, 100, 400, 401, 799, 801, 2001, 4001, 10_000]) {
      expect(Math.ceil(capacity / seatsPerMark(capacity))).toBeLessThanOrEqual(400)
    }
    expect(seatsPerMark(400)).toBe(1)
  })

  it('splits rows evenly around the aisle', () => {
    expect(seatsPerRow(1)).toBe(1)
    expect(seatsPerRow(100) % 2).toBe(0)
    expect(seatsPerRow(400)).toBe(24)
  })

  it('lights one of the taken seats for a person with a seat', () => {
    const mine = { status: 'confirmed', waitlistPosition: null } as const
    expect(draw(100, 88, 0, mine)).toMatchObject({ you: 1, taken: 87, free: 12 })
  })

  it('lets other seats change colour softly, and leaves your own mark to its arrival', () => {
    const mine = { status: 'confirmed', waitlistPosition: null } as const
    const { container } = render(<Room capacity={3} taken={2} waiting={0} mine={mine} arriving />)
    for (const mark of container.querySelectorAll('[data-mark="taken"], [data-mark="free"]')) {
      expect(mark).toHaveClass('duration-400')
    }
    expect(container.querySelector('[data-mark="you"]')).not.toHaveClass('duration-400')
  })

  it('stands the waitlist outside, with the person in their place', () => {
    const mine = { status: 'waitlisted', waitlistPosition: 3 } as const
    expect(draw(30, 30, 7, mine)).toMatchObject({
      free: 0,
      waiting: 6,
      youWaiting: 1,
      caption: '30 of 30 seats taken, none left, 7 in line',
    })
  })

  it('still shows a person far back in a long line', () => {
    const mine = { status: 'waitlisted', waitlistPosition: 380 } as const
    const drawn = draw(100, 100, 400, mine)
    expect(drawn.youWaiting).toBe(1)
    expect(drawn.waiting).toBeLessThan(80)
    expect(drawn.caption).toBe('100 of 100 seats taken, none left, 400 in line')
  })

  it("does not contradict the person's own answer when the counts are older", () => {
    // Told "5th in line" while the last refresh still showed free seats.
    const mine = { status: 'waitlisted', waitlistPosition: 5 } as const
    expect(draw(40, 39, 0, mine)).toMatchObject({
      free: 0,
      youWaiting: 1,
      caption: '40 of 40 seats taken, none left, 5 in line',
    })
  })
})

it('fills marks without lying about an empty or a full room', () => {
  expect(filledMarks(1, 1000, 200)).toBe(1)
  expect(filledMarks(999, 1000, 200)).toBe(199)
  expect(filledMarks(0, 1000, 200)).toBe(0)
})

it('writes the room in words', () => {
  expect(seatsSentence(100, 100, 7)).toBe('100 of 100 seats taken, none left, 7 in line')
  expect([1, 2, 3, 4, 11, 12, 13, 21, 102, 111].map(ordinal)).toEqual([
    '1st',
    '2nd',
    '3rd',
    '4th',
    '11th',
    '12th',
    '13th',
    '21st',
    '102nd',
    '111th',
  ])
})

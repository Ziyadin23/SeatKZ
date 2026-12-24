import type { Verdict } from './door'

export type Tone = 'go' | 'stop' | 'already' | 'none'

type Words = {
  tone: Tone
  /** Read at arm's length: the person's name when we have it. */
  headline: string
  /** What to do now. */
  line: string
}

export function describe(verdict: Verdict, time: (iso: string) => string): Words {
  switch (verdict.kind) {
    case 'in':
      return { tone: 'go', headline: verdict.name, line: 'Seat confirmed. Let them in.' }
    case 'already':
      return {
        tone: 'already',
        headline: verdict.name,
        line: verdict.at
          ? `Already checked in at ${time(verdict.at)}. Check it’s the same person.`
          : 'Already checked in. Check it’s the same person.',
      }
    case 'waitlist':
      return {
        tone: 'stop',
        headline: verdict.name ?? 'On the waitlist',
        line: verdict.name
          ? 'On the waitlist, no seat yet. Ask them to wait.'
          : 'They have no seat yet. Ask them to wait.',
      }
    case 'gave_up':
      return {
        tone: 'stop',
        headline: verdict.name ?? 'Seat was given up',
        line: verdict.name
          ? 'They gave this seat up. Don’t let them in on it.'
          : 'This ticket was cancelled. Don’t let them in on it.',
      }
    case 'other_event':
      return {
        tone: 'stop',
        headline: 'Another event',
        line: 'Ask them to open the ticket for this event.',
      }
    case 'unknown':
      return {
        tone: 'stop',
        headline: 'Not a SeatKZ ticket',
        line: 'Ask for the QR code from My tickets or from the bot.',
      }
    case 'called_off':
      return { tone: 'stop', headline: 'Event called off', line: 'Nobody can be checked in.' }
    case 'offline':
      return {
        tone: 'none',
        headline: 'No connection',
        // The server may have checked them in, with only its answer lost.
        line: 'We don’t know if the check-in got through. Check your internet and try again.',
      }
    case 'logged_out':
      return {
        tone: 'none',
        headline: 'You’re logged out',
        line: 'Log in again to check people in.',
      }
    case 'forbidden':
      return {
        tone: 'none',
        headline: 'Not allowed',
        line: 'Only this club’s organizers can check people in.',
      }
    case 'failed':
      return { tone: 'none', headline: verdict.name ?? 'Not checked', line: verdict.message }
  }
}

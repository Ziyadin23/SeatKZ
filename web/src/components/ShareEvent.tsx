import { useState } from 'react'
import type { EventInfo } from '../api/client'
import { button } from './ui'

/** Passes an event on: a phone or tablet opens its own share sheet, anything else copies the
 * address. Put it where its parts can wrap. */
export function ShareEvent({ event }: { event: EventInfo }) {
  const [copied, setCopied] = useState(false)
  const [refused, setRefused] = useState(false)
  // The event's own address, without whatever is behind the one this page was opened with.
  const url = `${window.location.origin}/events/${event.id}`
  // Not every browser on a phone can share; those copy too.
  const sheet = window.matchMedia?.('(pointer: coarse)').matches && 'share' in navigator

  async function pass() {
    if (sheet) {
      // Closing the sheet without sharing also rejects, and that is no error.
      await navigator.share({ title: event.title, url }).catch(() => {})
      return
    }
    try {
      await navigator.clipboard.writeText(url)
      // Pressed again, it goes back to saying what it does.
      setCopied((was) => !was)
      setRefused(false)
    } catch {
      setRefused(true)
    }
  }

  return (
    <>
      <button
        type="button"
        className={button.quiet}
        onClick={() => void pass()}
        onBlur={() => setCopied(false)}
      >
        {sheet ? 'Share this event' : copied ? 'Link copied' : 'Copy the link'}
      </button>
      {/* Always on the page, so that screen readers notice what appears in it. */}
      <p role="status" className={refused ? 'basis-full break-words' : 'sr-only'}>
        {copied && 'Link copied'}
        {refused && (
          <>
            Your browser didn’t let us copy it. The address is{' '}
            <span className="select-all">{url}</span>
          </>
        )}
      </p>
    </>
  )
}

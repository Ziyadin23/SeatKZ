import { useContext, useEffect } from 'react'
import { Link } from 'react-router'
import { ScannerContext } from './camera'

/** The way to the door of an event, for its organizers. */
export function ScanLink({ eventId, className }: { eventId: string; className: string }) {
  const scanner = useContext(ScannerContext)
  // It is tapped in a hurry, often on a bad network, so the door gets ready while it is there.
  useEffect(() => scanner.prepare(), [scanner])
  return (
    <Link className={className} to={`/organize/events/${eventId}/scan`}>
      Scan at the door
    </Link>
  )
}

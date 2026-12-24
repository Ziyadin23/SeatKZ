import { useContext, useEffect } from 'react'
import { Link } from 'react-router'
import type { EventInfo } from '../../api/client'
import { ScannerContext } from './camera'

/** The way to the door of an event. */
export function ScanLink({ event, className }: { event: EventInfo; className: string }) {
  const scanner = useContext(ScannerContext)
  // It is tapped in a hurry, often on a bad network, so the door gets ready while the link is
  // there. Only for an organizer: the attendance page shows the link to anybody who is logged
  // in, until the list of people is refused.
  useEffect(() => {
    if (event.canManage) scanner.prepare?.()
  }, [scanner, event.canManage])
  return (
    <Link className={className} to={`/organize/events/${event.id}/scan`}>
      Scan at the door
    </Link>
  )
}

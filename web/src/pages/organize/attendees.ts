import type { QueryClient } from '@tanstack/react-query'
import type { Attendee } from '../../api/client'
import { keys } from '../../api/queries'

/** Puts the server's newest word about one person into the list on screen. */
export async function putAttendee(client: QueryClient, eventId: string, attendee: Attendee) {
  // A refresh that left before the check-in would undo it on screen.
  await client.cancelQueries({ queryKey: keys.attendees(eventId) })
  client.setQueryData<Attendee[]>(keys.attendees(eventId), (list) =>
    list?.map((other) => (other.registrationId === attendee.registrationId ? attendee : other)),
  )
  void client.invalidateQueries({ queryKey: keys.attendees(eventId) })
}

export function matching(list: Attendee[], search: string): Attendee[] {
  const wanted = search.trim().toLocaleLowerCase().replace(/^@/, '')
  if (!wanted) return list
  return list.filter(
    (person) =>
      person.name.toLocaleLowerCase().includes(wanted) ||
      person.telegramUsername?.toLocaleLowerCase().includes(wanted),
  )
}

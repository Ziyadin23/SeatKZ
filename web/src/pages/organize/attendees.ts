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

// ё is often typed as е, and a Russian keyboard has no Kazakh letters.
const TYPED_AS: Record<string, string> = {
  ё: 'е',
  ә: 'а',
  ғ: 'г',
  қ: 'к',
  ң: 'н',
  ө: 'о',
  ұ: 'у',
  ү: 'у',
  һ: 'х',
  і: 'и',
}
const TYPED_DIFFERENTLY = new RegExp(`[${Object.keys(TYPED_AS).join('')}]`, 'g')

/** The form in which names and typed words are compared. */
function plain(text: string) {
  return text.toLocaleLowerCase().replace(TYPED_DIFFERENTLY, (letter) => TYPED_AS[letter]!)
}

export function matching(list: Attendee[], search: string): Attendee[] {
  // In any order: a door list may be read out surname first.
  const words = plain(search)
    .split(/\s+/)
    .map((word) => word.replace(/^@/, ''))
    .filter(Boolean)
  if (words.length === 0) return list
  return list.filter((person) => {
    const text = plain(`${person.name} ${person.telegramUsername ?? ''}`)
    return words.every((word) => text.includes(word))
  })
}

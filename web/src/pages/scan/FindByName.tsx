import { useLayoutEffect, useRef, useState } from 'react'
import type { Attendee } from '../../api/client'
import { useConfig } from '../../app/config'
import { button, inputClass } from '../../components/ui'
import { ordinal } from '../../lib/room'
import { formatTime } from '../../lib/time'
import { matching } from '../organize/attendees'

type FindByNameProps = {
  people: Attendee[] | undefined
  onPick: (person: Attendee) => void
  onClose: () => void
}

/** For the person whose phone is dead. */
export function FindByName({ people, onPick, onClose }: FindByNameProps) {
  const { timezone } = useConfig()
  const [search, setSearch] = useState('')
  const ref = useRef<HTMLDialogElement>(null)

  useLayoutEffect(() => {
    const dialog = ref.current!
    dialog.showModal()
    return () => dialog.close()
  }, [])

  const found = matching(people ?? [], search)

  return (
    <dialog
      ref={ref}
      aria-label="Find by name"
      onCancel={(event) => {
        event.preventDefault()
        onClose()
      }}
      className="m-0 h-dvh max-h-none w-full max-w-none bg-ground p-0 text-ink"
    >
      <div className="mx-auto flex h-full max-w-xl flex-col px-4">
        <div className="flex items-center justify-between pt-2">
          <h2 className="text-xl font-bold">Find by name</h2>
          <button type="button" className={button.quiet} onClick={onClose}>
            Back to the camera
          </button>
        </div>
        <input
          type="search"
          aria-label="Name or username"
          className={`${inputClass} my-2 shrink-0`}
          value={search}
          // oxlint-disable-next-line jsx-a11y/no-autofocus -- opened in order to type
          autoFocus
          // Typing the next name then replaces the last one.
          onFocus={(event) => event.target.select()}
          onChange={(event) => setSearch(event.target.value)}
        />
        {!people && <p className="py-3">The list hasn’t loaded. Check your connection.</p>}
        {people && found.length === 0 && (
          <p className="py-3">
            Nobody with that name. Check the spelling, or type only part of the name.
          </p>
        )}
        <ul className="min-h-0 flex-1 divide-y divide-ink/15 overflow-y-auto">
          {found.map((person) => (
            <li key={person.registrationId} className="flex items-center gap-3 py-2">
              <div className="min-w-0 flex-1">
                <p className="text-lg font-semibold break-words">{person.name}</p>
                {person.telegramUsername && (
                  <p className="text-sm break-words text-ink-soft">@{person.telegramUsername}</p>
                )}
              </div>
              {person.status === 'waitlisted' ? (
                <p className="text-sm font-semibold">
                  Waiting, {ordinal(person.waitlistPosition ?? 1)}
                </p>
              ) : person.checkedInAt ? (
                <p className="text-sm font-semibold">
                  Came at {formatTime(person.checkedInAt, timezone)}
                </p>
              ) : (
                <button
                  type="button"
                  className={button.primary}
                  aria-label={`Check in ${person.name}`}
                  onClick={() => onPick(person)}
                >
                  Check in
                </button>
              )}
            </li>
          ))}
        </ul>
      </div>
    </dialog>
  )
}

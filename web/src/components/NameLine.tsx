import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useState, type FormEvent } from 'react'
import * as api from '../api/api'
import type { Me } from '../api/client'
import { keys } from '../api/queries'
import { button, Field, inputClass } from './ui'

/** The name on the organizer's list, which Telegram may have as a nickname. */
export function NameLine({ me }: { me: Me }) {
  // Undefined until "Change name" is first pressed.
  const [editing, setEditing] = useState<boolean>()
  const [name, setName] = useState(me.name)
  const client = useQueryClient()
  const save = useMutation({
    mutationFn: api.updateName,
    onSuccess: (updated) => {
      client.setQueryData(keys.me, updated)
      setEditing(false)
    },
  })

  if (!editing) {
    return (
      <p className="flex flex-wrap items-center gap-x-3">
        <span className="min-w-0 break-words">
          Organizers see you as <strong>{me.name}</strong>
        </span>
        <button
          type="button"
          className={button.quiet}
          // Back from the form, keyboard users carry on from where they were.
          // oxlint-disable-next-line jsx-a11y/no-autofocus
          autoFocus={editing === false}
          onClick={() => {
            setName(me.name)
            save.reset()
            setEditing(true)
          }}
        >
          Change name
        </button>
      </p>
    )
  }

  const submit = (event: FormEvent) => {
    event.preventDefault()
    save.mutate(name.trim())
  }
  const error =
    save.error instanceof api.ApiError
      ? (save.error.fields.name ?? save.error.message)
      : save.error
        ? 'The name was not saved. Try again.'
        : undefined

  return (
    <form onSubmit={submit} noValidate className="max-w-md space-y-3">
      <Field label="Name organizers see" error={error}>
        {(attributes) => (
          <input
            {...attributes}
            className={inputClass}
            value={name}
            maxLength={100}
            autoComplete="name"
            // oxlint-disable-next-line jsx-a11y/no-autofocus -- the person just asked to edit it
            autoFocus
            onChange={(event) => setName(event.target.value)}
          />
        )}
      </Field>
      <div className="flex gap-3">
        <button type="submit" className={button.primary} aria-disabled={save.isPending}>
          Save name
        </button>
        <button type="button" className={button.secondary} onClick={() => setEditing(false)}>
          Cancel
        </button>
      </div>
    </form>
  )
}

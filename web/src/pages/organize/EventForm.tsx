import { useEffect, useRef, useState, type FormEvent } from 'react'
import { ApiError } from '../../api/api'
import { useConfig } from '../../app/config'
import { button, ErrorText, Field, inputClass } from '../../components/ui'
import { STILL_BUSY } from '../../lib/busy'
import { inTabStorage } from '../../lib/drafts'
import { plural } from '../../lib/room'
import { fromWallTime, zoneName } from '../../lib/time'

export type EventDraft = {
  title: string
  description: string
  location: string
  /** As typed: a wall-clock time in the event's zone. */
  startsAt: string
  capacity: string
}

export type EventValues = {
  title: string
  description: string
  location: string
  startsAt: string
  capacity: number
}

const FIELDS = ['title', 'startsAt', 'location', 'capacity', 'description']

type EventFormProps = {
  initial: EventDraft
  submitLabel: string
  pending: boolean
  error: unknown
  /** Seats already given, when editing: the limit can't go below them. */
  given?: number
  /** What to say when no answer came, if just pressing again could do harm. */
  lostAnswer?: string
  /** Where to keep what is typed. Not for an edit: an old draft of one could undo what
   * somebody else has changed since. */
  keptAs?: string
  onSubmit: (values: EventValues) => void
}

export function EventForm(props: EventFormProps) {
  const { timezone } = useConfig()
  const { keptAs } = props
  const [draft, setDraft] = useState<EventDraft>(() => {
    const kept = keptAs && inTabStorage((tab) => JSON.parse(tab.getItem(keptAs) ?? 'null'))
    return kept || props.initial
  })
  useEffect(() => {
    if (keptAs) inTabStorage((tab) => tab.setItem(keptAs, JSON.stringify(draft)))
  }, [keptAs, draft])
  const [incomplete, setIncomplete] = useState<Record<string, string>>({})
  const form = useRef<HTMLFormElement>(null)
  // The fields changed since something was last said about them.
  const [edited, setEdited] = useState(new Set<string>())
  // A new answer from the server is about what was just sent.
  const [answer, setAnswer] = useState(props.error)
  if (props.error !== answer) {
    setAnswer(props.error)
    setEdited(new Set())
  }

  const failure = props.error instanceof ApiError ? props.error : null
  const refused: Record<string, string> = { ...failure?.fields }
  if (failure?.code === 'capacity_below_confirmed') {
    refused.capacity = `${plural(props.given ?? 0, 'seat is', 'seats are')} already given. The limit can’t be lower than that.`
  }
  const complaints: Record<string, string> = { ...refused, ...incomplete }
  // A complaint about what stood in a field before says nothing about what stands there now.
  const errors = Object.fromEntries(
    Object.entries(complaints).filter(([field]) => !edited.has(field)),
  )
  const general =
    failure && Object.keys(complaints).every((field) => !FIELDS.includes(field))
      ? failure.code === 'busy'
        ? STILL_BUSY
        : (failure.code === 'offline' && props.lostAnswer) || failure.message
      : null

  useEffect(() => {
    if (!props.error && Object.keys(incomplete).length === 0) return
    form.current?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus()
  }, [props.error, incomplete])

  const submit = (event: FormEvent) => {
    event.preventDefault()
    if (props.pending) return
    const startsAt = fromWallTime(draft.startsAt, timezone)
    const capacity = Number(draft.capacity)
    const missing: Record<string, string> = {}
    if (!startsAt) missing.startsAt = 'Choose the date and time.'
    if (!draft.capacity.trim() || !Number.isInteger(capacity)) {
      missing.capacity = 'Enter the number of seats as a whole number.'
    }
    // Nothing will be sent, so the server can't say what else is empty.
    if (Object.keys(missing).length > 0) {
      if (!draft.title.trim()) missing.title = 'Enter a title.'
      if (!draft.location.trim()) missing.location = 'Enter the place.'
    }
    setIncomplete(missing)
    setEdited((before) => new Set([...before].filter((field) => !(field in missing))))
    if (!startsAt || Object.keys(missing).length > 0) return
    props.onSubmit({
      title: draft.title.trim(),
      description: draft.description.trim(),
      location: draft.location.trim(),
      startsAt,
      capacity,
    })
  }

  const bind = (name: keyof EventDraft) => ({
    name,
    className: inputClass,
    value: draft[name],
    onChange: (event: { target: { value: string } }) => {
      setDraft((current) => ({ ...current, [name]: event.target.value }))
      setEdited((before) => new Set(before).add(name))
    },
  })

  return (
    <form ref={form} onSubmit={submit} noValidate className="space-y-5">
      <Field label="Title" error={errors.title}>
        {(attributes) => <input {...attributes} {...bind('title')} />}
      </Field>
      <Field
        label="Date and time"
        hint={`${zoneName(timezone, useConfig().cityZone)}, wherever you are now.`}
        error={errors.startsAt}
      >
        {(attributes) => <input {...attributes} {...bind('startsAt')} type="datetime-local" />}
      </Field>
      <Field label="Place" error={errors.location}>
        {(attributes) => <input {...attributes} {...bind('location')} />}
      </Field>
      <Field
        label="Seats"
        hint={
          props.given === undefined
            ? 'When they are all taken, people join a waitlist.'
            : `${plural(props.given, 'seat is', 'seats are')} given. A higher limit lets in the people waiting.`
        }
        error={errors.capacity}
      >
        {(attributes) => (
          <input
            {...attributes}
            {...bind('capacity')}
            type="number"
            inputMode="numeric"
            min={1}
            max={10000}
          />
        )}
      </Field>
      <Field label="Description" hint="Optional. Line breaks are kept." error={errors.description}>
        {(attributes) => (
          <textarea
            {...attributes}
            {...bind('description')}
            className={`${inputClass} grows-with-text`}
            rows={6}
          />
        )}
      </Field>
      {general && <ErrorText>{general}</ErrorText>}
      <button type="submit" className={button.primary} aria-disabled={props.pending}>
        {props.submitLabel}
      </button>
    </form>
  )
}

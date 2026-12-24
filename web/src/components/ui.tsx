import type { ReactNode } from 'react'
import { useId } from 'react'
import { ApiError } from '../api/client'
import { chair } from '../lib/chair'

/* Gives way under the finger at once, before the server has said anything. With reduced motion
 * it fades instead. Tailwind has already turned off the browser's own tap highlight. */
export const pressable =
  'transition-[scale,color,background-color,border-color] duration-150 ease-out motion-safe:active:not-aria-disabled:scale-97 motion-reduce:active:not-aria-disabled:opacity-75'

const base = `${pressable} button-waiting inline-flex min-h-11 items-center justify-center gap-2 rounded-md px-4 text-base font-semibold`

export const button = {
  primary: `${base} on-dark bg-sky text-white hover:bg-ink aria-disabled:opacity-70`,
  secondary: `${base} border border-ink/30 bg-surface text-ink hover:border-ink aria-disabled:opacity-60`,
  danger: `${base} on-dark bg-stop text-white hover:bg-ink aria-disabled:opacity-70`,
  /* Looks like a link, but is as easy to hit as a button. */
  quiet:
    'inline-flex min-h-11 min-w-11 items-center text-sky underline underline-offset-4 hover:text-ink',
}

export const link = 'text-sky underline underline-offset-4 hover:text-ink'

/* For a link or button between lines of text: a tap close to its words counts too. With padding
 * instead, the focus ring would go around that as well, right through the lines beside it. */
export const easyTap = 'relative before:absolute before:-inset-x-1.5 before:-inset-y-3'

export const inputClass =
  'block min-h-11 w-full rounded-md border border-ink/55 bg-surface px-3 py-2 aria-invalid:border-2 aria-invalid:border-stop'

type FieldProps = {
  label: string
  hint?: ReactNode
  error?: string
  children: (attributes: {
    id: string
    'aria-describedby': string | undefined
    'aria-invalid': true | undefined
  }) => ReactNode
}

/** A labelled control with its hint and the server's complaint about it. */
export function Field({ label, hint, error, children }: FieldProps) {
  const id = useId()
  const describedBy = [error && `${id}-error`, hint && `${id}-hint`].filter(Boolean).join(' ')
  return (
    <div>
      <label htmlFor={id} className="mb-1 block font-semibold">
        {label}
      </label>
      {children({
        id,
        'aria-describedby': describedBy || undefined,
        'aria-invalid': error ? true : undefined,
      })}
      {error && (
        <p id={`${id}-error`} className="mt-1 font-semibold text-stop">
          {error}
        </p>
      )}
      {hint && (
        <p id={`${id}-hint`} className="mt-1 text-sm text-ink-soft">
          {hint}
        </p>
      )}
    </div>
  )
}

export function ErrorText({ children }: { children: ReactNode }) {
  return (
    <p role="alert" className="border-l-4 border-stop py-1 pl-3 font-semibold text-stop">
      {children}
    </p>
  )
}

/** Five chairs that are taken one after another. Unseen at first, see `.loading` in index.css. */
export function Loading({ what }: { what: string }) {
  return (
    <p role="status" className="loading flex items-center gap-3 py-10 text-ink-soft">
      <svg
        viewBox="-1 -1 62 12"
        className="h-3.5 shrink-0 fill-surface stroke-seat-line [stroke-width:1.3]"
        aria-hidden="true"
      >
        {[0, 1, 2, 3, 4].map((i) => (
          <path key={i} d={chair(i * 12.5, 0)} />
        ))}
      </svg>
      Loading {what}
    </p>
  )
}

/** A page that couldn't get its data. */
export function LoadFailed({ error, onRetry }: { error: unknown; onRetry: () => void }) {
  const message =
    error instanceof ApiError ? error.message : 'Something went wrong. Try loading it again.'
  return (
    <div className="space-y-3 py-10">
      <ErrorText>{message}</ErrorText>
      <button type="button" className={button.secondary} onClick={onRetry}>
        Try again
      </button>
    </div>
  )
}

import { useId, useLayoutEffect, useRef, type ReactNode } from 'react'
import { button } from './ui'

type ConfirmDialogProps = {
  title: string
  children: ReactNode
  keepLabel: string
  confirmLabel: string
  onKeep: () => void
  onConfirm: () => void
}

/** Asks before something that can't be taken back. Mount it to open it. */
export function ConfirmDialog(props: ConfirmDialogProps) {
  const ref = useRef<HTMLDialogElement>(null)
  const titleId = useId()

  // Closing before it leaves the page is what returns focus to where it was.
  useLayoutEffect(() => {
    const dialog = ref.current!
    dialog.showModal()
    return () => dialog.close()
  }, [])

  return (
    <dialog
      ref={ref}
      aria-labelledby={titleId}
      onCancel={(event) => {
        event.preventDefault()
        props.onKeep()
      }}
      className="m-auto w-[min(26rem,calc(100%-2rem))] rounded-xl bg-surface p-5 text-ink"
    >
      <h2 id={titleId} className="text-xl font-bold break-words">
        {props.title}
      </h2>
      <div className="mt-2 space-y-2">{props.children}</div>
      <div className="mt-5 flex flex-wrap justify-end gap-3">
        <button type="button" className={button.secondary} onClick={props.onKeep}>
          {props.keepLabel}
        </button>
        <button type="button" className={button.danger} onClick={props.onConfirm}>
          {props.confirmLabel}
        </button>
      </div>
    </dialog>
  )
}

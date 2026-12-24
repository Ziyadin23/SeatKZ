import { useId, useLayoutEffect, useRef, type ReactNode } from 'react'
import { button } from './ui'

type ConfirmDialogProps = {
  title: string
  children: ReactNode
  keepLabel: string
  confirmLabel: string
  onConfirm: () => void
  /** The question is over and has gone from sight: take it away. */
  onClose: () => void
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

  // The closing is animated, so the caller hears of it only once that is over.
  function close() {
    const dialog = ref.current!
    dialog.close()
    const leaving = dialog.getAnimations?.() ?? []
    if (leaving.length === 0) return props.onClose()
    void Promise.allSettled(leaving.map((animation) => animation.finished)).then(props.onClose)
  }

  // A button doesn't count while the question moves. Coming up, it can pass under the finger
  // that asked, and closing, it has had its answer.
  const still = () => ref.current!.open && !ref.current!.getAnimations?.().length

  return (
    <dialog
      ref={ref}
      aria-labelledby={titleId}
      // Escape and the phone's Back gesture.
      onCancel={(event) => {
        event.preventDefault()
        close()
      }}
      className="question fixed inset-0 m-auto h-fit max-h-[calc(100%-2rem)] w-[min(26rem,calc(100%-2rem))] overflow-y-auto rounded-xl bg-surface p-5 text-ink max-sm:top-auto max-sm:m-0 max-sm:w-full max-sm:max-w-full max-sm:rounded-b-none max-sm:pb-[max(1.25rem,env(safe-area-inset-bottom))]"
    >
      <h2 id={titleId} className="text-xl font-bold break-words">
        {props.title}
      </h2>
      <div className="mt-2 space-y-2">{props.children}</div>
      {/* On a phone "keep" is at the bottom, where a second tap on what asked would land. */}
      <div className="mt-5 flex flex-wrap justify-end gap-3 max-sm:flex-col-reverse">
        <button
          type="button"
          className={button.secondary}
          onClick={() => {
            if (still()) close()
          }}
        >
          {props.keepLabel}
        </button>
        <button
          type="button"
          className={button.danger}
          onClick={() => {
            if (!still()) return
            props.onConfirm()
            close()
          }}
        >
          {props.confirmLabel}
        </button>
      </div>
    </dialog>
  )
}

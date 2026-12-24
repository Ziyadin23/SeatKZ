import { Link } from 'react-router'
import { pressable } from '../../components/ui'
import type { Verdict } from './door'
import type { Tone } from './words'

const BACKGROUND: Record<Tone, string> = {
  go: 'bg-go',
  stop: 'bg-stop',
  already: 'bg-already',
  none: 'bg-ink',
}

/* A different shape for each answer, so that colour is never the only difference. */
const ICON: Record<Tone, string> = {
  go: 'M12 2a10 10 0 1 0 0 20 10 10 0 0 0 0-20zM7 12.5l3.5 3.5L17 9',
  stop: 'M8 2h8l6 6v8l-6 6H8l-6-6V8zM8.5 8.5l7 7m0-7-7 7',
  already: 'M12 2 1.5 21h21zM12 9v5.5M12 17.5v.5',
  none: 'M2 9a15 15 0 0 1 20 0M5.5 12.5a10 10 0 0 1 13 0M9 16a5 5 0 0 1 6 0M12 19.5v.5M3 3l18 18',
}

/**
 * Sized by length, so a short name is huge and a long one still fits, and by the screen's
 * height, so that a phone held sideways still shows what to do without scrolling. The lower
 * limits and the padding around it are in pixels: in rem they would double at 200% text and
 * break names apart.
 */
function size(headline: string) {
  const longest = Math.max(...headline.split(/\s+/).map((word) => word.length))
  if (headline.length <= 20 && longest <= 8) return 'text-[clamp(64px,min(20vw,22dvh),9rem)]'
  if (headline.length <= 32 && longest <= 12) return 'text-[clamp(48px,min(14vw,20dvh),7rem)]'
  return 'text-[clamp(36px,min(11.5vw,17dvh),5rem)]'
}

type AnswerProps = {
  words: { tone: Tone; headline: string; line: string }
  kind: Verdict['kind']
  onDone: () => void
  onRetry?: () => void
  loginTo?: string
}

export function Answer({ words, kind, onDone, onRetry, loginTo }: AnswerProps) {
  const action = `${pressable} flex min-h-14 flex-1 basis-32 items-center justify-center rounded-md border-2 border-white text-xl font-semibold`
  return (
    <div
      data-verdict={kind}
      className={`on-dark fixed inset-0 z-20 flex flex-col overflow-y-auto p-[20px] pb-[max(20px,env(safe-area-inset-bottom))] text-white ${BACKGROUND[words.tone]}`}
    >
      <div className="m-auto flex w-full max-w-4xl flex-col items-center gap-[min(1.25rem,2dvh)] py-2 text-center">
        <svg viewBox="0 0 24 24" className="size-[min(6rem,13dvh)] shrink-0" aria-hidden="true">
          <path
            d={ICON[words.tone]}
            className="fill-none stroke-white [stroke-linecap:round] [stroke-linejoin:round] [stroke-width:2]"
          />
        </svg>
        <p
          className={`w-full font-display leading-[1.02] font-semibold break-words ${size(words.headline)}`}
        >
          {words.headline}
        </p>
        <p className="text-2xl leading-snug font-semibold text-balance">{words.line}</p>
      </div>
      {/* Side by side where there is room: stacked, they take the name's place. */}
      <div className="mx-auto flex w-full max-w-md flex-wrap gap-3">
        {onRetry && (
          <button type="button" className={`${action} bg-surface text-ink`} onClick={onRetry}>
            Try again
          </button>
        )}
        {loginTo && (
          <Link className={`${action} bg-surface text-ink`} to={loginTo}>
            Log in
          </Link>
        )}
        <button type="button" className={action} onClick={onDone}>
          Scan next
        </button>
      </div>
    </div>
  )
}

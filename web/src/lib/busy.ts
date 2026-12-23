import { ApiError } from '../api/client'

export const STILL_BUSY = 'The server is too busy, so nothing changed. Try again.'

const sleep = (ms: number) => new Promise<void>((resolve) => setTimeout(resolve, ms))

/**
 * Repeats a request the server turned away with `busy`. Only for requests that are
 * safe to repeat. The random part spreads out a crowd that was turned away together.
 */
export async function retryWhileBusy<T>(
  attempt: () => Promise<T>,
  { retries = 4, onBusy }: { retries?: number; onBusy?: () => void } = {},
): Promise<T> {
  for (let failures = 0; ; failures++) {
    try {
      return await attempt()
    } catch (error) {
      if (!(error instanceof ApiError) || error.code !== 'busy' || failures >= retries) throw error
      onBusy?.()
      await sleep(((error.retryAfter ?? 1) + Math.random()) * 1000)
    }
  }
}

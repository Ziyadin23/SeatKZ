import { expect, it, vi } from 'vitest'
import { ApiError } from '../api/client'
import { retryWhileBusy } from './busy'
import { safeReturnTo } from './returnTo'

const busy = () => new ApiError({ code: 'busy', status: 503, message: 'busy', retryAfter: 2 })

it('waits as long as the server asks, plus a random part, then repeats', async () => {
  vi.useFakeTimers()
  vi.spyOn(Math, 'random').mockReturnValue(0.5)
  const attempt = vi.fn().mockRejectedValueOnce(busy()).mockResolvedValue('seat')
  const onBusy = vi.fn()
  const result = retryWhileBusy(attempt, { onBusy })

  await vi.advanceTimersByTimeAsync(2499)
  expect(attempt).toHaveBeenCalledTimes(1)
  await vi.advanceTimersByTimeAsync(1)
  await expect(result).resolves.toBe('seat')
  expect(onBusy).toHaveBeenCalledTimes(1)
})

it('gives up after a few tries, and does not repeat other failures', async () => {
  vi.useFakeTimers()
  const attempt = vi.fn().mockRejectedValue(busy())
  const result = retryWhileBusy(attempt, { retries: 3 })
  const failed = expect(result).rejects.toMatchObject({ code: 'busy' })
  await vi.advanceTimersByTimeAsync(20_000)
  await failed
  expect(attempt).toHaveBeenCalledTimes(4)

  const other = vi
    .fn()
    .mockRejectedValue(new ApiError({ code: 'event_started', status: 409, message: 'no' }))
  await expect(retryWhileBusy(other)).rejects.toMatchObject({ code: 'event_started' })
  expect(other).toHaveBeenCalledTimes(1)
})

it('only comes back to a path on this website', () => {
  expect(safeReturnTo('/events/abc?x=1')).toBe('/events/abc?x=1')
  for (const bad of [
    null,
    '',
    'https://evil.example',
    '//evil.example',
    '/\\evil.example',
    '/\t/evil.example',
    'javascript:alert(1)',
    '/login?returnTo=/login',
  ]) {
    expect(safeReturnTo(bad)).toBe('/')
  }
})

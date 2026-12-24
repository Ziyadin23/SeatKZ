import createClient from 'openapi-fetch'
import type { components, paths } from './schema'

type Schema = components['schemas']
export type Config = Schema['Config']
export type Me = Schema['Me']
export type EventInfo = Schema['Event']
export type Registration = Schema['Registration']
export type Ticket = Schema['Ticket']
export type Attendee = Schema['Attendee']
export type ClubWithOrganizers = Schema['ClubWithOrganizers']
export type NewEvent = Schema['NewEvent']
export type EventChanges = Schema['EventChanges']
export type CheckInRequest = Schema['CheckInRequest']

export const API_BASE = '/api/v1'

/* Longer than the server allows itself, so only a lost answer runs into it. */
const TIMEOUT_MS = 20_000

export const http = createClient<paths>({
  baseUrl: `${window.location.origin}${API_BASE}`,
  fetch: (request) => {
    // Without a limit a button can go on saying "Registering" for minutes.
    const late = new AbortController()
    setTimeout(() => late.abort(), TIMEOUT_MS)
    // The caller's own signal still counts: the door waits less than this.
    request.signal.addEventListener('abort', () => late.abort())
    // Looked up on every call so that the tests' request interception is seen.
    return globalThis.fetch(request, { signal: late.signal })
  },
})

/** Every failure a request can have, told apart by `code`. */
export class ApiError extends Error {
  readonly code: string
  readonly status: number
  readonly fields: Record<string, string>
  /** Seconds, from Retry-After. */
  readonly retryAfter: number | undefined

  constructor(options: {
    code: string
    status: number
    message: string
    fields?: Record<string, string>
    retryAfter?: number
  }) {
    super(options.message)
    this.name = 'ApiError'
    this.code = options.code
    this.status = options.status
    this.fields = options.fields ?? {}
    this.retryAfter = options.retryAfter
  }
}

export function errorCode(error: unknown): string | undefined {
  return error instanceof ApiError ? error.code : undefined
}

type Result<T> = { data?: T; error?: unknown; response: Response }

function toApiError(response: Response, body: unknown): ApiError {
  // A proxy in front of the API can answer with something that isn't ours.
  const error = (body as Partial<Schema['Error']> | undefined)?.error
  const retryAfter = Number(response.headers.get('Retry-After') ?? NaN)
  return new ApiError({
    code: error?.code ?? 'unknown',
    status: response.status,
    message: error?.message ?? 'Something went wrong on the server. Try again.',
    fields: error?.fields,
    retryAfter: Number.isFinite(retryAfter) ? retryAfter : undefined,
  })
}

/** Turns openapi-fetch's two-sided result into a value or a thrown ApiError. */
export async function send<T>(request: Promise<Result<T>>): Promise<{ data: T; status: number }> {
  let result: Result<T>
  try {
    result = await request
  } catch {
    // fetch only rejects when no answer arrived: no network, or we gave up waiting.
    throw new ApiError({
      code: 'offline',
      status: 0,
      message: 'No connection. Check your internet and try again.',
    })
  }
  if (!result.response.ok) throw toApiError(result.response, result.error)
  return { data: result.data as T, status: result.response.status }
}

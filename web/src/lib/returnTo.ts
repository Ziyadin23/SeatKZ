/** A path on this website to come back to after logging in. Anything else is "/". */
export function safeReturnTo(value: string | null): string {
  // "//host" and "/\host" leave the website; control characters can be stripped into them.
  // oxlint-disable-next-line no-control-regex
  if (!value || !/^\/(?![/\\])[^\\\u0000-\u001f]*$/.test(value)) return '/'
  return value.startsWith('/login') ? '/' : value
}

export const loginPath = (returnTo: string) => `/login?returnTo=${encodeURIComponent(returnTo)}`

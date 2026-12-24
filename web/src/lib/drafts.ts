/* A new event as typed is kept for the tab, because publishing can find the session over,
 * and logging in leaves the site. */

const PREFIX = 'new-event:'

export const draftKey = (clubId: string) => PREFIX + clubId

/** A browser can refuse storage, in a private window for one. Then nothing is kept. */
export function inTabStorage<T>(job: (tab: Storage) => T): T | undefined {
  try {
    return job(window.sessionStorage)
  } catch {
    return undefined
  }
}

export function forgetDrafts(): void {
  inTabStorage((tab) => {
    for (const key of Object.keys(tab)) if (key.startsWith(PREFIX)) tab.removeItem(key)
  })
}

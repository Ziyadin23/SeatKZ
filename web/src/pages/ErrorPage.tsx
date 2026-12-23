import { button } from '../components/ui'
import { usePageTitle } from '../lib/usePageTitle'

/** A bug, or a page whose code couldn't be downloaded. A reload fixes the second. */
export function ErrorPage() {
  usePageTitle('Something broke')
  return (
    <div role="alert" className="mx-auto max-w-xl space-y-4 px-4 py-10">
      <h1 className="text-2xl font-bold">This page stopped working</h1>
      <p>Reload it. If it happens again, check your connection.</p>
      <button type="button" className={button.primary} onClick={() => window.location.reload()}>
        Reload
      </button>
    </div>
  )
}

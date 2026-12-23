import { Link } from 'react-router'
import { button } from '../components/ui'
import { usePageTitle } from '../lib/usePageTitle'

export function NotFound({ what = 'There’s nothing at this address' }: { what?: string }) {
  usePageTitle('Not found')
  return (
    <div className="space-y-4 py-10">
      <h1 className="text-2xl font-bold text-balance">{what}</h1>
      <p>Check the link, or start from the list of events.</p>
      <Link className={button.primary} to="/">
        See upcoming events
      </Link>
    </div>
  )
}

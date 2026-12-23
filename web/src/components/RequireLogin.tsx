import type { ReactNode } from 'react'
import { Link, useLocation } from 'react-router'
import type { Me } from '../api/client'
import { useMe } from '../api/queries'
import { loginPath } from '../lib/returnTo'
import { usePageTitle } from '../lib/usePageTitle'
import { button, LoadFailed, Loading } from './ui'

type RequireLoginProps = {
  /** What logging in gives, shown to someone who isn't. */
  reason: string
  children: (me: Me) => ReactNode
}

export function RequireLogin({ reason, children }: RequireLoginProps) {
  const me = useMe()
  const location = useLocation()

  if (me.data) return children(me.data)
  if (me.data === null)
    return <LoginPrompt reason={reason} returnTo={location.pathname + location.hash} />
  if (me.isError) return <LoadFailed error={me.error} onRetry={() => void me.refetch()} />
  return <Loading what="your account" />
}

function LoginPrompt({ reason, returnTo }: { reason: string; returnTo: string }) {
  usePageTitle('Log in')
  return (
    <div className="space-y-4 py-8">
      <h1 className="text-2xl font-bold text-balance">{reason}</h1>
      <Link className={button.primary} to={loginPath(returnTo)}>
        Log in
      </Link>
    </div>
  )
}

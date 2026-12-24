import { useQuery } from '@tanstack/react-query'
import { Outlet, ScrollRestoration } from 'react-router'
import { configQuery } from '../api/queries'
import { LoadFailed, Loading } from '../components/ui'
import { ConfigContext, forThisBrowser } from './config'

/** Nothing renders without the config: it holds the time zone every page needs. */
export function Root() {
  const config = useQuery(configQuery)

  if (!config.data) {
    return (
      <main className="mx-auto max-w-xl px-4">
        {config.isError ? (
          <LoadFailed error={config.error} onRetry={() => void config.refetch()} />
        ) : (
          <Loading what="SeatKZ" />
        )}
      </main>
    )
  }

  return (
    <ConfigContext value={forThisBrowser(config.data, config.dataUpdatedAt)}>
      <Outlet />
      <ScrollRestoration />
    </ConfigContext>
  )
}

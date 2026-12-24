import { useQuery } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import { Outlet, ScrollRestoration } from 'react-router'
import { configQuery } from '../api/queries'
import { LoadFailed, Loading } from '../components/ui'
import { ConfigContext, forThisBrowser } from './config'
import { Header } from './Layout'

/** Stands in for the page until there is one, under the header that index.html showed first. */
export function Starting({ children }: { children?: ReactNode }) {
  return (
    <>
      <Header />
      <main className="mx-auto w-full max-w-5xl px-4">{children || <Loading what="SeatKZ" />}</main>
    </>
  )
}

/** Nothing renders without the config: it holds the time zone every page needs. */
export function Root() {
  const config = useQuery(configQuery)

  if (!config.data) {
    return (
      <Starting>
        {config.isError && (
          <LoadFailed error={config.error} onRetry={() => void config.refetch()} />
        )}
      </Starting>
    )
  }

  return (
    <ConfigContext value={forThisBrowser(config.data, config.dataUpdatedAt)}>
      <Outlet />
      <ScrollRestoration />
    </ConfigContext>
  )
}

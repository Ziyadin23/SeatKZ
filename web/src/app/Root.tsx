import { useQuery } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import { Outlet, ScrollRestoration, useNavigation } from 'react-router'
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
  const navigation = useNavigation()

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
      {/* Out of sight unless the next page takes long, see `.page-wait` in index.css. */}
      {navigation.state === 'loading' && (
        <div className="page-wait fixed inset-x-0 top-0 z-50 h-0.75 bg-sky" aria-hidden="true" />
      )}
      <Outlet />
      <ScrollRestoration />
    </ConfigContext>
  )
}

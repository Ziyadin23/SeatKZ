import { useEffect, useRef, useState, ViewTransition, type ReactNode } from 'react'
import { Link, NavLink, Outlet, useLocation, useNavigationType } from 'react-router'
import { useMe } from '../api/queries'
import { loginPath } from '../lib/returnTo'
import { fetchOrganizerPages } from './organizerPages'

const nav = ({ isActive }: { isActive: boolean }) =>
  `inline-flex min-h-11 items-center px-1.5 font-semibold underline-offset-8 hover:underline ${
    isActive ? 'underline decoration-2' : ''
  }`

/* index.html has a copy of this header, without the navigation, to show before the script has run.
 * The two belong together: change both. */
export function Header({ children }: { children?: ReactNode }) {
  return (
    <header className="mx-auto flex w-full max-w-5xl flex-wrap items-center justify-between gap-x-3 px-4 pt-1">
      <Link to="/" className="inline-flex min-h-11 items-center gap-1.5">
        <svg viewBox="5 5 22 22" className="size-4 fill-sky" aria-hidden="true">
          <path d="M5 13a8 8 0 0 1 8-8h6a8 8 0 0 1 8 8v11a3 3 0 0 1-3 3H8a3 3 0 0 1-3-3z" />
        </svg>
        <span className="font-display text-2xl font-semibold">SeatKZ</span>
      </Link>
      {children}
    </header>
  )
}

function Page() {
  // The first page, and one reached with Back or Forward, is simply there. Settled when the page
  // comes: a later change of the address, on the same page, must not fade it in again.
  const [fadesIn] = useState(useNavigationType() !== 'POP')
  return (
    <div className={`flex flex-1 flex-col ${fadesIn ? 'page-in' : ''}`}>
      <Outlet />
    </div>
  )
}

export function Layout() {
  const me = useMe()
  const { pathname, search, hash } = useLocation()
  const main = useRef<HTMLElement>(null)
  const shownPath = useRef(pathname)

  // In the background: someone who runs a club gets the organizers’ other pages, ahead of a tap.
  const runsAClub = Boolean(me.data?.clubs.length)
  useEffect(() => {
    if (runsAClub) fetchOrganizerPages()
  }, [runsAClub])

  // A new page starts from its top for keyboard and screen reader users too.
  useEffect(() => {
    if (shownPath.current === pathname) return
    shownPath.current = pathname
    // A link to one part of a page moves the focus there itself.
    if (!hash) main.current?.focus({ preventScroll: true })
  }, [pathname, hash])

  return (
    <div className="flex min-h-dvh flex-col">
      <a
        href="#main"
        className="sr-only focus:not-sr-only focus:absolute focus:z-50 focus:bg-surface focus:p-3"
      >
        Skip to content
      </a>
      <Header>
        {/* Wraps for very large text on a narrow screen, where one line would be too wide. */}
        <nav aria-label="Main" className="flex flex-wrap gap-x-2">
          {me.data && (
            <>
              <NavLink className={nav} to="/tickets">
                My tickets
              </NavLink>
              <NavLink className={nav} to="/organize">
                Organize
              </NavLink>
            </>
          )}
          {me.data === null && pathname !== '/login' && (
            <Link className={nav({ isActive: false })} to={loginPath(pathname + search + hash)}>
              Log in
            </Link>
          )}
        </nav>
      </Header>
      <main
        id="main"
        ref={main}
        tabIndex={-1}
        className="mx-auto flex w-full max-w-5xl flex-1 flex-col px-4 outline-none"
      >
        {/* The page that goes fades out where it is, and the one that comes fades in. Keyed by the
            path, so that to React they are two pages and not one that changed. See index.css. */}
        <ViewTransition key={pathname} exit="page-out" default="none">
          <Page />
        </ViewTransition>
      </main>
    </div>
  )
}

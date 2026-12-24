import type { QueryClient } from '@tanstack/react-query'
import type { ComponentType } from 'react'
import { Outlet, type LoaderFunctionArgs, type RouteObject } from 'react-router'
import {
  attendeesQuery,
  configQuery,
  eventQuery,
  eventsQuery,
  meQuery,
  ticketsQuery,
} from '../api/queries'
import { ErrorPage } from '../pages/ErrorPage'
// Two of the pages below share this file. It goes with the main one, so that each of them is a
// single file: one fetched ahead can fail, and Safari won't ask again for what another file needs.
import '../pages/organize/attendees'
import { EventPage } from '../pages/Event'
import { Home } from '../pages/Home'
import { Login } from '../pages/Login'
import { NotFound } from '../pages/NotFound'
import { Tickets } from '../pages/Tickets'
import { Layout } from './Layout'
import { Root, Starting } from './Root'

/** The organizers' pages are downloaded when they are first needed. The students' pages aren't,
 * so that they open without a connection too, and say so themselves. */
const later =
  <M,>(load: () => Promise<M>, pick: (module: M) => ComponentType) =>
  async () => ({ Component: pick(await load()) })

const organize = () => import('../pages/organize/Organize')
const eventForm = () => import('../pages/organize/EventFormPages')
const attendancePage = () => import('../pages/organize/Attendance')
const scan = () => import('../pages/scan/ScanPage')

/* A loader doesn't wait for what it asked for, so no page is held back. The page finds the answers
 * in the cache, and says itself what didn't arrive. */
function ask(...requests: Promise<unknown>[]) {
  for (const request of requests) void request.catch(() => {})
  return null
}

/* A page's data is asked for when its address is opened: together with the config and who this
 * is, and together with the code of a page that is downloaded then. */
export function createRoutes(client: QueryClient): RouteObject[] {
  const attendance = ({ params }: LoaderFunctionArgs) =>
    ask(client.query(eventQuery(params.eventId!)), client.query(attendeesQuery(params.eventId!)))

  return [
    {
      Component: Root,
      loader: () => ask(client.query(configQuery), client.query(meQuery)),
      errorElement: <ErrorPage />,
      // While the code of a page is on its way, on a first visit to one that is downloaded later.
      HydrateFallback: Starting,
      children: [
        {
          Component: Layout,
          children: [
            {
              // Inside the layout, so a broken page keeps the header and a way out.
              element: <Outlet />,
              errorElement: <ErrorPage />,
              children: [
                {
                  index: true,
                  Component: Home,
                  loader: () => ask(client.infiniteQuery(eventsQuery)),
                },
                {
                  path: 'events/:eventId',
                  Component: EventPage,
                  loader: ({ params }) => ask(client.query(eventQuery(params.eventId!))),
                },
                { path: 'login', Component: Login },
                {
                  path: 'tickets',
                  Component: Tickets,
                  loader: () => ask(client.query(ticketsQuery)),
                },
                { path: 'organize', lazy: later(organize, (m) => m.Organize) },
                {
                  path: 'organize/clubs/:clubId/new-event',
                  lazy: later(eventForm, (m) => m.NewEventPage),
                },
                {
                  path: 'organize/events/:eventId',
                  lazy: later(attendancePage, (m) => m.Attendance),
                  loader: attendance,
                },
                {
                  path: 'organize/events/:eventId/edit',
                  lazy: later(eventForm, (m) => m.EditEventPage),
                },
                { path: '*', Component: () => <NotFound /> },
              ],
            },
          ],
        },
        // The door has the whole screen to itself.
        {
          path: 'organize/events/:eventId/scan',
          lazy: later(scan, (m) => m.ScanPage),
          loader: attendance,
        },
      ],
    },
  ]
}

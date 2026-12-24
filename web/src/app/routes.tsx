import type { ComponentType } from 'react'
import { Outlet, type RouteObject } from 'react-router'
import { ErrorPage } from '../pages/ErrorPage'
import { EventPage } from '../pages/Event'
import { Home } from '../pages/Home'
import { Login } from '../pages/Login'
import { NotFound } from '../pages/NotFound'
import { Tickets } from '../pages/Tickets'
import { Layout } from './Layout'
import { Root } from './Root'

/** The organizers' pages are downloaded when they are first needed. The students' pages aren't,
 * so that they open without a connection too, and say so themselves. */
const later =
  <M,>(load: () => Promise<M>, pick: (module: M) => ComponentType) =>
  async () => ({ Component: pick(await load()) })

const organize = () => import('../pages/organize/Organize')
const eventForm = () => import('../pages/organize/EventFormPages')
const attendance = () => import('../pages/organize/Attendance')
const scan = () => import('../pages/scan/ScanPage')

export const routes: RouteObject[] = [
  {
    Component: Root,
    errorElement: <ErrorPage />,
    HydrateFallback: () => null,
    children: [
      {
        Component: Layout,
        children: [
          {
            // Inside the layout, so a broken page keeps the header and a way out.
            element: <Outlet />,
            errorElement: <ErrorPage />,
            children: [
              { index: true, Component: Home },
              { path: 'events/:eventId', Component: EventPage },
              { path: 'login', Component: Login },
              { path: 'tickets', Component: Tickets },
              { path: 'organize', lazy: later(organize, (m) => m.Organize) },
              {
                path: 'organize/clubs/:clubId/new-event',
                lazy: later(eventForm, (m) => m.NewEventPage),
              },
              { path: 'organize/events/:eventId', lazy: later(attendance, (m) => m.Attendance) },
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
      { path: 'organize/events/:eventId/scan', lazy: later(scan, (m) => m.ScanPage) },
    ],
  },
]

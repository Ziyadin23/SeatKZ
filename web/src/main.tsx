import './index.css'
import { QueryClientProvider } from '@tanstack/react-query'
import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { createBrowserRouter } from 'react-router'
import { RouterProvider } from 'react-router/dom'
import { configQuery, createQueryClient } from './api/queries'
import { createRoutes } from './app/routes'

async function start() {
  // The script is here, so the fonts may come: see index.css.
  document.body.classList.remove('before-script')

  // Replaced by `false` in a production build, which drops the mock with it.
  if (import.meta.env.MODE === 'mock') {
    const { startMockApi } = await import('./mocks/browser')
    await startMockApi()
  }

  const client = createQueryClient()
  // Creating the router opens the address, and the loaders in routes.tsx ask for everything the
  // page needs at once. Nothing can be drawn without the config, so wait for that one. If it
  // doesn't come, Root says so.
  const router = createBrowserRouter(createRoutes(client))
  await client.query(configQuery).catch(() => {})

  createRoot(document.getElementById('root')!).render(
    <StrictMode>
      <QueryClientProvider client={client}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    </StrictMode>,
  )
}

void start()

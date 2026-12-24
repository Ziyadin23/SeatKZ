import { render, screen, waitFor } from '@testing-library/react'
import { MemoryRouter } from 'react-router'
import { expect, it, vi } from 'vitest'
import indexHtml from '../../index.html?raw'
import { openApp } from '../test/app'
import { Starting } from './Root'

// The code of this page arrives when the test lets it.
const code = vi.hoisted(() => {
  let arrive!: () => void
  const arrived = new Promise<void>((resolve) => (arrive = resolve))
  return { arrived, arrive }
})
vi.mock('../pages/organize/Organize', async (original) => {
  await code.arrived
  return original()
})

it('shows a sign while the next page is on its way, and takes it away again', async () => {
  const { user } = openApp('/', { as: 'Aidana Serik' })
  await user.click(await screen.findByRole('link', { name: 'Organize' }))
  await waitFor(() => expect(document.querySelector('.page-wait')).toBeInTheDocument())

  code.arrive()
  expect(await screen.findByRole('link', { name: 'Moot court rehearsal' })).toBeInTheDocument()
  expect(document.querySelector('.page-wait')).not.toBeInTheDocument()
})

it('has in index.html what stands in for a page, to show before the script has arrived', () => {
  const { container } = render(
    <MemoryRouter>
      <Starting />
    </MemoryRouter>,
  )
  // The router marks its links for itself.
  container.querySelector('a')!.removeAttribute('data-discover')
  container.normalize()

  const bare = indexHtml
    .replace(/<!--.*?-->/gs, '')
    .replace(/\s+/g, ' ')
    .replace(/> | </g, (gap) => gap.trim())
  const written = new DOMParser().parseFromString(bare, 'text/html').getElementById('root')!
  expect([...written.children]).toEqual([...container.children])
})

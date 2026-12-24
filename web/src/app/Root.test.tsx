import { screen, waitFor } from '@testing-library/react'
import { expect, it, vi } from 'vitest'
import { openApp } from '../test/app'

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

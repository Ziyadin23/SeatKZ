import { screen, waitFor } from '@testing-library/react'
import { beforeEach, expect, it, vi } from 'vitest'
import { openApp } from '../test/app'
import { fetchOrganizerPages } from './organizerPages'

// Watched, and still doing what it does.
vi.mock('./organizerPages', { spy: true })
beforeEach(() => void vi.mocked(fetchOrganizerPages).mockClear())

it('fetches the organizers’ pages ahead for someone who runs a club', async () => {
  openApp('/', { as: 'Aidana Serik' })
  await waitFor(() => expect(fetchOrganizerPages).toHaveBeenCalledOnce())
})

it.each([
  ['a student without a club', 'Some Student'],
  ['someone who isn’t logged in', undefined],
])('fetches none of them for %s', async (_, as) => {
  openApp('/', { as })
  // The list is drawn once it is known who is looking.
  await screen.findAllByRole('listitem')
  expect(fetchOrganizerPages).not.toHaveBeenCalled()
})

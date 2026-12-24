import { act, screen } from '@testing-library/react'
import { http, HttpResponse } from 'msw'
import { expect, it } from 'vitest'
import { mockConfig } from '../mocks/handlers'
import { ids } from '../mocks/seed'
import { openApp } from '../test/app'
import { server } from '../test/setup'

/*
 * A phone with zone data from before March 2024 has Almaty at UTC+6 while the server says +5.
 * The data here is new, so the server names Omsk, which is at UTC+6, to stand in for that.
 */
it('goes by the server’s offset where the browser’s zone data disagrees', async () => {
  const { user, router, backend } = openApp('/', {
    as: 'Aidana Serik',
    prepare: (mock) =>
      void (mock.state.events = [{ ...mock.state.events[0]!, startsAt: '2031-03-15T13:00:00Z' }]),
  })
  server.use(
    http.get('*/api/v1/config', () =>
      HttpResponse.json({ ...mockConfig, timezone: 'Asia/Omsk', utcOffsetMinutes: 300 }),
    ),
  )
  expect(await screen.findByRole('link', { name: /seats taken/ })).toHaveTextContent('18:00')

  await act(() => router.navigate(`/organize/clubs/${ids.club(1)}/new-event`))
  const when = await screen.findByLabelText('Date and time')
  expect(when).toHaveAccessibleDescription('Omsk time (GMT+5), wherever you are now.')
  await user.type(screen.getByLabelText('Title'), 'Spring debate')
  await user.type(when, '2031-03-15T18:00')
  await user.type(screen.getByLabelText('Place'), 'Room 305')
  await user.type(screen.getByLabelText('Seats'), '40')
  await user.click(screen.getByRole('button', { name: 'Publish event' }))

  expect(await screen.findByText(/Published\./)).toBeInTheDocument()
  expect(backend.state.events.at(-1)!.startsAt).toBe('2031-03-15T13:00:00.000Z')
})

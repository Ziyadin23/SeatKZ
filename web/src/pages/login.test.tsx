import { screen, waitFor, within } from '@testing-library/react'
import { expect, it } from 'vitest'
import { ids } from '../mocks/seed'
import { openApp, recordRequests } from '../test/app'

const debate = ids.event(1)
const back = encodeURIComponent(`/events/${debate}`)

it('logs in and comes back to the event, without registering by itself', async () => {
  const { user, router } = openApp(`/events/${debate}`)
  const requests = recordRequests()
  await user.click(await screen.findByRole('link', { name: 'Register' }))

  expect(router.state.location.pathname).toBe('/login')
  expect(await screen.findByRole('link', { name: 'Log in with Telegram' })).toHaveAttribute(
    'href',
    `/api/v1/auth/telegram/login?returnTo=${back}`,
  )
  await user.type(screen.getByRole('textbox', { name: 'Name' }), 'New Student')
  await user.click(screen.getByRole('button', { name: 'Log in by name' }))

  await waitFor(() => expect(router.state.location.pathname).toBe(`/events/${debate}`))
  expect(await screen.findByRole('button', { name: 'Register' })).toBeInTheDocument()
  expect(requests.map((r) => r.line)).not.toContain(`POST /events/${debate}/registration`)
})

it('ignores a return address that leaves the website', async () => {
  openApp('/login?returnTo=https://evil.example/')
  expect(await screen.findByRole('link', { name: 'Log in with Telegram' })).toHaveAttribute(
    'href',
    '/api/v1/auth/telegram/login?returnTo=%2F',
  )
})

it.each([
  ['denied', 'You didn’t allow the login'],
  ['expired', 'took too long'],
  ['failed', 'didn’t confirm'],
  ['unavailable', 'isn’t available'],
])('explains ?error=%s', async (error, text) => {
  openApp(`/login?error=${error}`)
  expect(await screen.findByRole('alert')).toHaveTextContent(text)
})

it('still ends at the event on a second try after a failed Telegram login', async () => {
  const { user, router } = openApp(`/login?error=denied&returnTo=${back}`)
  expect(await screen.findByRole('alert')).toHaveTextContent('didn’t allow')
  expect(screen.getByRole('link', { name: 'Log in with Telegram' })).toHaveAttribute(
    'href',
    `/api/v1/auth/telegram/login?returnTo=${back}`,
  )
  await user.type(screen.getByRole('textbox', { name: 'Name' }), 'New Student')
  await user.click(screen.getByRole('button', { name: 'Log in by name' }))
  await waitFor(() => expect(router.state.location.pathname).toBe(`/events/${debate}`))
})

it('asks for a login before showing tickets, and keeps the way back', async () => {
  const { user, router } = openApp('/tickets')
  await screen.findByRole('heading', { name: 'Log in to see your tickets' })
  await user.click(within(screen.getByRole('main')).getByRole('link', { name: 'Log in' }))
  expect(router.state.location.search).toBe('?returnTo=%2Ftickets')
})

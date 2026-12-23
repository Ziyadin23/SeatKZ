import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useState, type FormEvent } from 'react'
import { Navigate, useNavigate, useSearchParams } from 'react-router'
import * as api from '../api/api'
import { API_BASE } from '../api/client'
import { forgetPrivateData, keys, useMe } from '../api/queries'
import { useConfig } from '../app/config'
import { button, ErrorText, Field, inputClass } from '../components/ui'
import { safeReturnTo } from '../lib/returnTo'
import { usePageTitle } from '../lib/usePageTitle'

const FAILURES: Record<string, string> = {
  denied: 'You didn’t allow the login in Telegram. Press the button to try again.',
  expired: 'That login took too long, or was started in another browser. Start again here.',
  failed: 'Telegram didn’t confirm the login. Try again in a moment.',
  unavailable: 'Telegram login isn’t available right now. Try again later.',
}

export function Login() {
  usePageTitle('Log in')
  const [params] = useSearchParams()
  const { telegramLogin, devLogin } = useConfig()
  const me = useMe()
  const returnTo = safeReturnTo(params.get('returnTo'))
  const failure = FAILURES[params.get('error') ?? '']

  if (me.data) return <Navigate to={returnTo} replace />

  return (
    <div className="mx-auto w-full max-w-sm space-y-5 pt-8 pb-12">
      <h1 className="text-3xl font-bold">Log in</h1>
      {failure && <ErrorText>{failure}</ErrorText>}
      <p>SeatKZ uses Telegram because your reminder and your QR ticket arrive there.</p>
      {telegramLogin ? (
        // A real navigation: the server answers it with a redirect to Telegram.
        <a
          className={`${button.primary} w-full`}
          href={`${API_BASE}/auth/telegram/login?returnTo=${encodeURIComponent(returnTo)}`}
        >
          Log in with Telegram
        </a>
      ) : (
        <p className="font-semibold">Telegram login isn’t set up here yet.</p>
      )}
      {devLogin && <DevLogin returnTo={returnTo} />}
    </div>
  )
}

function DevLogin({ returnTo }: { returnTo: string }) {
  const [name, setName] = useState('')
  const client = useQueryClient()
  const navigate = useNavigate()
  const login = useMutation({
    mutationFn: api.devLogin,
    onSuccess: async (me) => {
      // Events were fetched as a stranger and don't say which seat is ours.
      await forgetPrivateData(client)
      client.setQueryData(keys.me, me)
      await navigate(returnTo, { replace: true })
    },
  })

  const submit = (event: FormEvent) => {
    event.preventDefault()
    login.mutate(name.trim())
  }
  const error =
    login.error instanceof api.ApiError
      ? (login.error.fields.name ?? login.error.message)
      : undefined

  return (
    <form onSubmit={submit} noValidate className="space-y-3 border-t border-ink/20 pt-5">
      <h2 className="text-lg font-bold">Development login</h2>
      <Field label="Name" hint="Only for testing. The same name is the same person." error={error}>
        {(attributes) => (
          <input
            {...attributes}
            className={inputClass}
            value={name}
            maxLength={100}
            autoComplete="name"
            onChange={(event) => setName(event.target.value)}
          />
        )}
      </Field>
      <button type="submit" className={button.secondary} aria-disabled={login.isPending}>
        Log in by name
      </button>
    </form>
  )
}

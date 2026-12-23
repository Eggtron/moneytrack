import { useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { api, type State } from './api'
import { TextField } from './ui'

export function Login({ state }: { state: State }) {
  const qc = useQueryClient()
  const [f, set] = useState({ name: '', username: '', password: '' })
  const [error, setError] = useState(() => new URLSearchParams(location.search).get('sso_error') ?? '')
  const [busy, setBusy] = useState(false)
  const submit = async (e: React.FormEvent) => {
    e.preventDefault()
    setBusy(true)
    setError('')
    try {
      await api('POST', state.setup ? '/setup' : '/login', f)
      history.replaceState(null, '', location.pathname)
      await qc.invalidateQueries()
    } catch (err) {
      setError((err as Error).message)
      setBusy(false)
    }
  }
  return (
    <main className="login">
      <div className="login-box">
        <img src="/icon.svg" alt="" width={56} height={56} />
        <h1>{state.setup ? 'Willkommen bei MoneyTrack' : 'MoneyTrack'}</h1>
        {state.setup && <p className="muted">Lege dein Konto an. Du verwaltest damit die App und kannst später weitere Personen hinzufügen.</p>}
        {error && <p className="notice notice-warn" role="alert">{error}</p>}
        {(state.password_login || state.setup) && (
          <form onSubmit={submit} noValidate>
            {state.setup && <TextField label="Dein Name" value={f.name} onChange={(name) => set({ ...f, name })} autoComplete="name" />}
            <TextField label="Benutzername" value={f.username} onChange={(username) => set({ ...f, username })} autoComplete="username" autoCapitalize="none" spellCheck={false} />
            <TextField
              label="Passwort"
              type="password"
              value={f.password}
              onChange={(password) => set({ ...f, password })}
              autoComplete={state.setup ? 'new-password' : 'current-password'}
              hint={state.setup ? 'Mindestens 10 Zeichen' : undefined}
            />
            <button className="btn btn-primary" disabled={busy}>{state.setup ? 'Konto anlegen' : 'Anmelden'}</button>
          </form>
        )}
        {state.sso && !state.setup && (
          <a className={'btn' + (state.password_login ? '' : ' btn-primary')} href="/api/sso/start">Mit {state.sso_label} anmelden</a>
        )}
      </div>
    </main>
  )
}

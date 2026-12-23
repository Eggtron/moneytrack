import {
  Bell, ChevronLeft, ChevronRight, CloudUpload, Download, EllipsisVertical, KeyRound, LogOut, Pencil, Plus, RefreshCw, RotateCcw, Smartphone, Tags, Trash2, User as UserIcon, Users,
} from 'lucide-react'
import { useRef, useState, useSyncExternalStore, type ReactNode } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { NavLink, useParams } from 'react-router'
import { api, useAction, useAdmin, type Category, type Role, type User } from './api'
import { useApp } from './context'
import { fileSize, stamp } from './format'
import { categoryIcons, CategoryIcon } from './icons'
import { dropSubscription, installStore, isInstalled, needsManualInstall, usePush } from './push'
import { Confirm, Empty, LoadError, Menu, Segmented, SelectField, Sheet, Switch, TextField, useReport, useToast } from './ui'
import type { Kind } from './api'

const sections = [
  { path: 'konto', title: 'Konto', icon: UserIcon, page: Account },
  { path: 'benachrichtigungen', title: 'Benachrichtigungen', icon: Bell, page: Notifications },
  { path: 'kategorien', title: 'Kategorien', icon: Tags, page: Categories },
  { path: 'familie', title: 'Familie', icon: Users, page: Family, admin: true },
  { path: 'sso', title: 'Anmeldung und SSO', icon: KeyRound, page: SSO, admin: true },
  { path: 'backup', title: 'Backup', icon: CloudUpload, page: Backup, admin: true },
  { path: 'app', title: 'App und Updates', icon: Smartphone, page: AppSection },
]

export function SettingsPage() {
  const { me } = useApp()
  const { section } = useParams()
  const list = sections.filter((s) => !s.admin || me.role === 'admin')
  const current = list.find((s) => s.path === section)
  return (
    <div className={'page page-settings' + (current ? ' has-section' : '')}>
      <nav className="settings-nav" aria-label="Einstellungen">
        <header className="page-head"><h1>Einstellungen</h1></header>
        <ul className="rows">
          {list.map(({ path, title, icon: Icon }) => (
            <li key={path}>
              <NavLink to={`/einstellungen/${path}`} className="row">
                <Icon size={20} />
                <span className="row-main"><span className="row-title">{title}</span></span>
                <ChevronRight size={18} className="mark" />
              </NavLink>
            </li>
          ))}
        </ul>
      </nav>
      {current && (
        <section className="settings-body" key={current.path}>
          <header className="page-head">
            <NavLink to="/einstellungen" end className="icon-btn back" aria-label="Zurück zu den Einstellungen"><ChevronLeft size={22} /></NavLink>
            <h1>{current.title}</h1>
          </header>
          <current.page />
        </section>
      )}
    </div>
  )
}

/** A form section with its own save button. */
function Card({ title, text, children, onSave, busy, action = 'Speichern' }: {
  title?: string
  text?: ReactNode
  children?: ReactNode
  onSave?: () => void
  busy?: boolean
  action?: string
}) {
  return (
    <form className="panel card" noValidate onSubmit={(e) => { e.preventDefault(); onSave?.() }}>
      {title && <h2>{title}</h2>}
      {text && <p className="muted">{text}</p>}
      {children}
      {onSave && <button className="btn btn-primary" disabled={busy}>{busy ? 'Einen Moment …' : action}</button>}
    </form>
  )
}

// ---- account ----

function Account() {
  const { me, sso, sso_label } = useApp()
  const report = useReport()
  const qc = useQueryClient()
  const [name, setName] = useState(me.name)
  const [current, setCurrent] = useState('')
  const [password, setPassword] = useState('')
  const saveMe = useAction((body: object) => api('PUT', '/me', body))
  const savePw = useAction((body: object) => api('PUT', '/me/password', body))
  const unlink = useAction(() => api('DELETE', '/me/sso'))
  const logout = async () => {
    await dropSubscription().catch(() => {})
    if (await report(api('POST', '/logout'))) {
      qc.clear()
      location.href = '/'
    }
  }
  return (
    <>
      <Card onSave={() => void report(saveMe.mutateAsync({ name }), 'Gespeichert')} busy={saveMe.isPending}>
        <TextField label="Name" value={name} onChange={setName} autoComplete="name" hint={`Benutzername: ${me.username}`} />
      </Card>
      {(sso || me.has_sso) && (
        <Card title={sso_label} text={me.has_sso ? 'Dein Konto ist verbunden. Du kannst dich ohne Passwort anmelden.' : 'Verbinde dein Konto, um dich ohne eigenes Passwort anzumelden.'}>
          {me.has_sso
            ? <button type="button" className="btn" onClick={() => void report(unlink.mutateAsync(), 'Verbindung getrennt')}>Verbindung trennen</button>
            : <a className="btn btn-primary" href="/api/sso/start?link=1">Mit {sso_label} verbinden</a>}
        </Card>
      )}
      <Card
        title={me.has_password ? 'Passwort ändern' : 'Passwort festlegen'}
        text="Danach wirst du auf allen anderen Geräten abgemeldet."
        busy={savePw.isPending}
        onSave={async () => {
          if (await report(savePw.mutateAsync({ current, password }), 'Passwort geändert')) {
            setCurrent('')
            setPassword('')
          }
        }}
      >
        <input type="text" autoComplete="username" value={me.username} readOnly hidden />
        {me.has_password && <TextField label="Aktuelles Passwort" type="password" autoComplete="current-password" value={current} onChange={setCurrent} />}
        <TextField label="Neues Passwort" type="password" autoComplete="new-password" value={password} onChange={setPassword} hint="Mindestens 10 Zeichen" />
      </Card>
      <button type="button" className="btn" onClick={logout}><LogOut size={18} /> Abmelden</button>
    </>
  )
}

// ---- notifications ----

function Notifications() {
  const { me, vapid_key } = useApp()
  const push = usePush(vapid_key)
  const report = useReport()
  const save = useAction((body: object) => api('PUT', '/me', body))
  const text = {
    loading: '', on: '', off: '',
    unsupported: 'Dieser Browser unterstützt keine Push-Benachrichtigungen, oder die Seite wird nicht über HTTPS geöffnet.',
    'needs-install': 'Auf iPhone und iPad funktioniert das nur in der installierten App: Tippe in Safari auf Teilen, dann auf „Zum Home-Bildschirm“, und öffne MoneyTrack von dort.',
    denied: 'Benachrichtigungen sind für diese Seite blockiert. Du kannst sie in den Einstellungen deines Browsers wieder erlauben.',
  }[push.state]
  const pref = (key: 'notify_todos' | 'notify_contracts' | 'notify_month', label: string, hint: string) => (
    <Switch label={label} hint={hint} checked={me[key]} disabled={save.isPending} onChange={(v) => void report(save.mutateAsync({ [key]: v }))} />
  )
  return (
    <>
      <Card title="Dieses Gerät" text={text || undefined}>
        {(push.state === 'on' || push.state === 'off') && (
          <Switch label="Benachrichtigungen erhalten" checked={push.state === 'on'} onChange={(v) => void report(v ? push.enable() : push.disable())} />
        )}
        {push.state === 'on' && <button type="button" className="btn" onClick={() => void report(api('POST', '/push/test'))}>Testnachricht senden</button>}
      </Card>
      <Card title="Worüber möchtest du informiert werden?" text="Gilt für alle deine Geräte.">
        {pref('notify_todos', 'Aufgaben', 'Am Erinnerungstag und wenn sie fällig sind')}
        {pref('notify_contracts', 'Kündigungsfristen', '30 und 7 Tage vor Ablauf der Frist')}
        {pref('notify_month', 'Monatsbeginn', 'Erinnert daran, die Eingänge einzutragen')}
      </Card>
    </>
  )
}

// ---- categories ----

function Categories() {
  const { categories, canEdit } = useApp()
  const report = useReport()
  const [kind, setKind] = useState<Kind>('expense')
  const [edit, setEdit] = useState<Partial<Category> | null>(null)
  const [del, setDel] = useState<Category | null>(null)
  const save = useAction((c: Partial<Category>) => api(c.id ? 'PUT' : 'POST', '/categories' + (c.id ? '/' + c.id : ''), c))
  const remove = useAction((id: number) => api('DELETE', '/categories/' + id))
  return (
    <>
      <div className="list-head">
        <Segmented label="Art" value={kind} onChange={setKind} options={[['expense', 'Ausgänge'], ['income', 'Eingänge']]} />
        {canEdit && <button type="button" className="btn btn-small" onClick={() => setEdit({ kind, name: '', icon: 'tag' })}><Plus size={16} /> Neu</button>}
      </div>
      <ul className="rows">
        {categories.filter((c) => c.kind === kind).map((c) => (
          <li key={c.id} className="row">
            <CategoryIcon icon={c.icon} />
            <span className="row-main"><span className="row-title">{c.name}</span></span>
            {canEdit && (
              <Menu
                label={`Aktionen für ${c.name}`}
                trigger={<EllipsisVertical size={18} />}
                items={[
                  { label: 'Bearbeiten', icon: <Pencil size={18} />, run: () => setEdit(c) },
                  { label: 'Löschen', icon: <Trash2 size={18} />, danger: true, run: () => setDel(c) },
                ]}
              />
            )}
          </li>
        ))}
      </ul>
      {edit && (
        <Sheet
          title={edit.id ? 'Kategorie' : 'Neue Kategorie'}
          onClose={() => setEdit(null)}
          onSubmit={async () => (await report(save.mutateAsync(edit), 'Gespeichert')) && setEdit(null)}
          footer={<button className="btn btn-primary" disabled={save.isPending}>Speichern</button>}
        >
          <TextField label="Name" value={edit.name!} onChange={(name) => setEdit({ ...edit, name })} autoFocus maxLength={60} />
          <fieldset className="icon-grid">
            <legend>Symbol</legend>
            {Object.entries(categoryIcons).map(([key, [Icon, name]]) => (
              <label key={key} title={name}>
                <input type="radio" name="icon" checked={edit.icon === key} onChange={() => setEdit({ ...edit, icon: key })} aria-label={name} />
                <Icon size={20} />
              </label>
            ))}
          </fieldset>
        </Sheet>
      )}
      {del && (
        <Confirm
          title={`${del.name} löschen?`}
          text="Einträge und Verträge in dieser Kategorie bleiben erhalten, stehen dann aber ohne Kategorie da."
          action="Kategorie löschen"
          danger
          onClose={() => setDel(null)}
          onConfirm={async () => (await report(remove.mutateAsync(del.id), 'Kategorie gelöscht')) && setDel(null)}
        />
      )}
    </>
  )
}

// ---- family ----

const roles: [Role, string, string][] = [
  ['admin', 'Verwaltung', 'Darf alles, auch Einstellungen und Personen'],
  ['member', 'Mitglied', 'Darf Einträge, Verträge und Aufgaben bearbeiten'],
  ['viewer', 'Nur ansehen', 'Sieht alles Gemeinsame, kann nichts ändern'],
]

function Family() {
  const { me } = useApp()
  const q = useAdmin<User[]>('/users')
  const report = useReport()
  const [edit, setEdit] = useState<(Partial<User> & { password: string }) | null>(null)
  const save = useAction((u: Partial<User>) => api(u.id ? 'PUT' : 'POST', '/admin/users' + (u.id ? '/' + u.id : ''), u))
  if (q.isError) return <LoadError error={q.error} retry={q.refetch} />
  const role = roles.find((r) => r[0] === edit?.role)
  return (
    <>
      <p className="muted">Alle teilen sich ein Haushaltsbuch. Was jemand als „Nur für mich sichtbar“ markiert, sehen die anderen nicht.</p>
      <ul className="rows">
        {q.data?.map((u) => (
          <li key={u.id}>
            <button type="button" className="row" onClick={() => setEdit({ ...u, password: '' })}>
              <span className="avatar" aria-hidden>{u.name.slice(0, 1).toUpperCase()}</span>
              <span className="row-main">
                <span className="row-title">{u.name}</span>
                <span className="row-sub">{[u.username, roles.find((r) => r[0] === u.role)![1], u.disabled && 'deaktiviert'].filter(Boolean).join(', ')}</span>
              </span>
              <ChevronRight size={18} className="mark" />
            </button>
          </li>
        ))}
      </ul>
      <button type="button" className="btn btn-primary" onClick={() => setEdit({ role: 'member', username: '', name: '', password: '', disabled: false })}>
        <Plus size={18} /> Person hinzufügen
      </button>
      {edit && (
        <Sheet
          title={edit.id ? edit.name! : 'Person hinzufügen'}
          onClose={() => setEdit(null)}
          onSubmit={async () => (await report(save.mutateAsync(edit), 'Gespeichert')) && setEdit(null)}
          footer={<button className="btn btn-primary" disabled={save.isPending}>Speichern</button>}
        >
          <TextField label="Name" value={edit.name!} onChange={(name) => setEdit({ ...edit, name })} autoComplete="off" />
          <TextField label="Benutzername" value={edit.username!} onChange={(username) => setEdit({ ...edit, username })} autoCapitalize="none" autoComplete="off" spellCheck={false} />
          <SelectField label="Rolle" hint={role?.[2]} value={edit.role!} onChange={(r) => setEdit({ ...edit, role: r as Role })} options={roles.map((r) => [r[0], r[1]])} />
          <TextField
            label={edit.id ? 'Neues Passwort' : 'Startpasswort'}
            type="password"
            autoComplete="new-password"
            value={edit.password}
            onChange={(password) => setEdit({ ...edit, password })}
            hint={edit.id ? 'Leer lassen, um es nicht zu ändern' : 'Mindestens 10 Zeichen'}
          />
          {!!edit.id && edit.id !== me.id && (
            <Switch label="Konto deaktivieren" hint="Meldet die Person ab. Ihre Einträge bleiben erhalten." checked={edit.disabled!} onChange={(disabled) => setEdit({ ...edit, disabled })} />
          )}
        </Sheet>
      )}
    </>
  )
}

// ---- admin settings ----

interface General { currency: string; notify_hour: number; auto_update: boolean }
interface SSOConf { enabled: boolean; only: boolean; label: string; issuer: string; client_id: string; client_secret: string; auto_create: boolean; match_username: boolean }
interface BackupConf {
  schedule: string; keep: number; s3: boolean; endpoint: string; region: string; bucket: string; prefix: string; access_key: string; secret_key: string; path_style: boolean
}
interface AdminSettings { general: General; sso: SSOConf; backup: BackupConf; has_client_secret: boolean; has_secret_key: boolean; callback_url: string }
interface BackupFile { name: string; size: number; time: string; local: boolean; s3: boolean }

/** Edits one block of settings; the draft is dropped after saving. */
function useSettings<K extends 'general' | 'sso' | 'backup'>(key: K) {
  const q = useAdmin<AdminSettings>('/settings')
  const [draft, setDraft] = useState<Partial<AdminSettings[K]>>({})
  const report = useReport()
  const put = useAction((body: AdminSettings[K]) => api('PUT', '/admin/settings/' + key, body))
  const value = q.data && ({ ...q.data[key], ...draft } as AdminSettings[K])
  return {
    q,
    value,
    busy: put.isPending,
    up: (p: Partial<AdminSettings[K]>) => setDraft({ ...draft, ...p }),
    save: async () => {
      if (await report(put.mutateAsync(value!), 'Gespeichert')) setDraft({})
    },
  }
}

function SSO() {
  const { me } = useApp()
  const { q, value: v, up, save, busy } = useSettings('sso')
  if (q.isError) return <LoadError error={q.error} retry={q.refetch} />
  if (!v) return null
  return (
    <Card onSave={save} busy={busy} text="Funktioniert mit jedem Anbieter, der OpenID Connect spricht, zum Beispiel Authentik, Keycloak, Pocket ID, Zitadel oder Google.">
      <Switch label="Anmeldung über SSO" checked={v.enabled} onChange={(enabled) => up({ enabled })} />
      {v.enabled && (
        <>
          <TextField label="Weiterleitungs-URL" value={q.data!.callback_url} onChange={() => {}} readOnly onFocus={(e) => e.target.select()} hint="Trage diese Adresse bei deinem Anbieter als Redirect-URI ein." />
          <TextField label="Issuer-URL" type="url" value={v.issuer} onChange={(issuer) => up({ issuer })} placeholder="https://auth.example.com" />
          <TextField label="Client-ID" value={v.client_id} onChange={(client_id) => up({ client_id })} autoComplete="off" />
          <TextField label="Client-Secret" type="password" value={v.client_secret} onChange={(client_secret) => up({ client_secret })} autoComplete="off" placeholder={q.data!.has_client_secret ? 'Gespeichert' : ''} />
          <TextField label="Name auf dem Anmeldeknopf" value={v.label} onChange={(label) => up({ label })} />
          <Switch label="Vorhandene Konten per Benutzername zuordnen" hint="Nur einschalten, wenn man seinen Benutzernamen beim Anbieter nicht selbst ändern kann." checked={v.match_username} onChange={(match_username) => up({ match_username })} />
          <Switch label="Neue Personen automatisch anlegen" hint="Jeder mit Zugang beim Anbieter wird Mitglied." checked={v.auto_create} onChange={(auto_create) => up({ auto_create })} />
          <Switch
            label="Nur noch SSO erlauben"
            hint={me.has_sso ? 'Schaltet die Anmeldung mit Passwort für alle ab.' : 'Speichere zuerst und verbinde dann unter „Konto“ dein eigenes Konto mit SSO.'}
            checked={v.only}
            disabled={!me.has_sso && !v.only}
            onChange={(only) => up({ only })}
          />
        </>
      )}
    </Card>
  )
}

/** Waits until the server is back after a restart, then loads the new version. */
async function reloadAfterRestart() {
  await new Promise((r) => setTimeout(r, 2500))
  for (let i = 0; i < 60; i++) {
    if (await fetch('/api/health').then((r) => r.ok, () => false)) break
    await new Promise((r) => setTimeout(r, 1000))
  }
  location.reload()
}

function Backup() {
  const { q, value: v, up, save, busy } = useSettings('backup')
  const list = useAdmin<{ files: BackupFile[]; status: { last_success: string; error: string }; s3_error: string }>('/backups')
  const run = useAction(() => api('POST', '/admin/backups'))
  const report = useReport()
  const toast = useToast()
  const upload = useRef<HTMLInputElement>(null)
  const [restore, setRestore] = useState<{ name: string; file?: File } | null>(null)
  if (q.isError) return <LoadError error={q.error} retry={q.refetch} />
  if (!v) return null
  const doRestore = async () => {
    const r = restore!
    if (!(await report(r.file ? api('POST', '/admin/restore', r.file) : api('POST', `/admin/backups/${r.name}/restore`)))) return
    setRestore(null)
    toast({ text: 'Backup wird eingespielt, gleich geht es weiter …' })
    void reloadAfterRestart()
  }
  const status = list.data?.status
  return (
    <>
      <Card
        title="Backups"
        text={status?.last_success ? `Letztes Backup: ${stamp(status.last_success)}` : 'Es gibt noch kein Backup.'}
        onSave={() => void report(run.mutateAsync(), 'Backup erstellt')}
        busy={run.isPending}
        action="Jetzt sichern"
      >
        {(status?.error || list.data?.s3_error) && <p className="notice notice-warn">{status?.error || list.data?.s3_error}</p>}
      </Card>
      {!!list.data?.files.length && (
        <ul className="rows">
          {list.data.files.map((f) => (
            <li key={f.name} className="row">
              <span className="row-main">
                <span className="row-title">{stamp(f.time)}</span>
                <span className="row-sub">{[fileSize(f.size), f.s3 && 'S3', f.local && 'Server', f.name.includes('-update') && 'vor Update'].filter(Boolean).join(', ')}</span>
              </span>
              <Menu
                label="Aktionen"
                trigger={<EllipsisVertical size={18} />}
                items={[
                  { label: 'Herunterladen', icon: <Download size={18} />, run: () => { location.href = `/api/admin/backups/${f.name}` } },
                  { label: 'Wiederherstellen', icon: <RotateCcw size={18} />, danger: true, run: () => setRestore({ name: f.name }) },
                ]}
              />
            </li>
          ))}
        </ul>
      )}
      <button type="button" className="link" onClick={() => upload.current!.click()}>Backup-Datei hochladen und wiederherstellen</button>
      <input ref={upload} type="file" accept=".gz,.db" hidden onChange={(e) => {
        const file = e.target.files?.[0]
        if (file) setRestore({ name: file.name, file })
        e.target.value = ''
      }} />

      <Card title="Zeitplan und Ziel" onSave={save} busy={busy}>
        <div className="pair">
          <SelectField label="Automatisch sichern" value={v.schedule} onChange={(schedule) => up({ schedule })} options={[['daily', 'Jede Nacht'], ['weekly', 'Einmal pro Woche'], ['off', 'Nicht automatisch']]} />
          <TextField label="Aufbewahren (Anzahl)" type="number" min={1} max={365} value={String(v.keep)} onChange={(k) => up({ keep: +k })} />
        </div>
        <Switch label="Auf S3 hochladen" hint="AWS, Cloudflare R2, Hetzner, Backblaze, MinIO und andere" checked={v.s3} onChange={(s3) => up({ s3 })} />
        {v.s3 && (
          <>
            <TextField label="Endpunkt" value={v.endpoint} onChange={(endpoint) => up({ endpoint })} placeholder="s3.eu-central-1.amazonaws.com" autoCapitalize="none" />
            <div className="pair">
              <TextField label="Bucket" value={v.bucket} onChange={(bucket) => up({ bucket })} autoCapitalize="none" />
              <TextField label="Region" value={v.region} onChange={(region) => up({ region })} placeholder="eu-central-1" autoCapitalize="none" />
            </div>
            <TextField label="Ordner im Bucket" value={v.prefix} onChange={(prefix) => up({ prefix })} autoCapitalize="none" />
            <TextField label="Access Key" value={v.access_key} onChange={(access_key) => up({ access_key })} autoComplete="off" autoCapitalize="none" />
            <TextField label="Secret Key" type="password" value={v.secret_key} onChange={(secret_key) => up({ secret_key })} autoComplete="off" placeholder={q.data!.has_secret_key ? 'Gespeichert' : ''} />
            <Switch label="Bucket im Pfad ansprechen" hint="Für MinIO und manche andere Anbieter nötig" checked={v.path_style} onChange={(path_style) => up({ path_style })} />
          </>
        )}
      </Card>
      {restore && (
        <Confirm
          title="Backup wiederherstellen?"
          text={<>Alle aktuellen Daten werden durch den Stand aus <strong>{restore.name}</strong> ersetzt. Der jetzige Stand bleibt auf dem Server liegen. Danach müssen sich alle neu anmelden.</>}
          action="Wiederherstellen"
          danger
          onClose={() => setRestore(null)}
          onConfirm={doRestore}
        />
      )}
    </>
  )
}

// ---- app and updates ----

function AppSection() {
  const { me, version } = useApp()
  const install = useSyncExternalStore(installStore.subscribe, installStore.get)
  return (
    <>
      <Card title="Als App installieren" text={
        isInstalled() ? 'MoneyTrack läuft bereits als App.'
        : needsManualInstall() ? 'Tippe in Safari auf Teilen und dann auf „Zum Home-Bildschirm“.'
        : install ? 'Legt MoneyTrack auf deinen Startbildschirm.'
        : 'Öffne das Menü deines Browsers und wähle „App installieren“ oder „Zum Startbildschirm hinzufügen“.'
      }>
        {install && <button type="button" className="btn btn-primary" onClick={() => void install.prompt()}>Installieren</button>}
      </Card>
      {me.role === 'admin' ? <Updates /> : <Empty title={`Version ${version}`} />}
    </>
  )
}

function Updates() {
  const { version } = useApp()
  const { q, value: v, up, save, busy } = useSettings('general')
  const report = useReport()
  const toast = useToast()
  const [info, setInfo] = useState<{ available: boolean; latest?: string; notes?: string; page?: string } | null>(null)
  const [working, setWorking] = useState(false)
  const check = async () => {
    setWorking(true)
    await report(api<NonNullable<typeof info>>('GET', '/admin/update').then(setInfo))
    setWorking(false)
  }
  const installUpdate = async () => {
    setWorking(true)
    if (await report(api('POST', '/admin/update'))) {
      toast({ text: 'Update installiert, MoneyTrack startet neu …' })
      void reloadAfterRestart()
    } else setWorking(false)
  }
  if (q.isError) return <LoadError error={q.error} retry={q.refetch} />
  if (!v) return null
  return (
    <>
      <Card
        title={info?.available ? `Version ${info.latest} ist verfügbar` : `Version ${version}`}
        text={info?.available ? `Installiert ist ${version}. Vor dem Update wird ein Backup erstellt.` : info ? 'MoneyTrack ist aktuell.' : undefined}
        onSave={info?.available ? installUpdate : check}
        busy={working}
        action={info?.available ? 'Jetzt aktualisieren' : 'Nach Updates suchen'}
      >
        {info?.available && info.notes && <p className="pre release-notes">{info.notes}</p>}
        {info?.available && info.page && <a href={info.page} target="_blank" rel="noreferrer">Alle Änderungen auf GitHub</a>}
      </Card>
      <Card title="Allgemein" onSave={save} busy={busy}>
        <Switch label="Updates automatisch installieren" hint="Nachts ab 4 Uhr, mit Backup vorher" checked={v.auto_update} onChange={(auto_update) => up({ auto_update })} />
        <div className="pair">
          <SelectField label="Währung" value={v.currency} onChange={(currency) => up({ currency })} options={[['EUR', 'Euro'], ['CHF', 'Schweizer Franken'], ['USD', 'US-Dollar'], ['GBP', 'Britisches Pfund'], ['PLN', 'Złoty'], ['SEK', 'Schwedische Krone']]} />
          <SelectField label="Erinnerungen ab" value={v.notify_hour} onChange={(h) => up({ notify_hour: +h })} options={Array.from({ length: 24 }, (_, h): [number, string] => [h, `${h} Uhr`])} />
        </div>
      </Card>
      <p className="muted small"><RefreshCw size={13} /> Updates kommen aus den GitHub-Releases und werden per Prüfsumme kontrolliert.</p>
    </>
  )
}

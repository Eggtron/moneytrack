import { Check, ChevronRight, EllipsisVertical, Lock, Minus, Pencil, Plus, RotateCcw, Trash2 } from 'lucide-react'
import { useState } from 'react'
import { api, useAction, usePotEntries, usePots, type Pot } from './api'
import { useApp } from './context'
import { centsToInput, dayFull, dayShort, daysUntil, localToday, money, monthName, parseMoney } from './format'
import { CategoryField, MoneyField, useSave } from './forms'
import { CategoryIcon } from './icons'
import { Confirm, Empty, Field, LoadError, Menu, Sheet, Switch, TextField, useReport, useToast } from './ui'

const missing = (p: Pot) => Math.max(0, p.target - p.saved)

/**
 * What to put aside per month to get there in time, rounded up to whole units.
 * Counts what already went in this month, so paying in does not change the rate.
 */
function monthlyRate(p: Pot): number | null {
  if (!p.due_date || !missing(p) || daysUntil(p.due_date) < 0) return null
  const [y, m] = localToday().split('-').map(Number)
  const [dy, dm] = p.due_date.split('-').map(Number)
  const months = Math.max(1, (dy - y) * 12 + dm - m)
  const open = missing(p) + Math.max(0, p.this_month)
  return Math.min(missing(p), Math.ceil(open / months / 100) * 100)
}

/** The part of the monthly rate that was not paid in yet. */
const dueNow = (p: Pot) => Math.max(0, (monthlyRate(p) ?? 0) - Math.max(0, p.this_month))

function hint(p: Pot): [string, boolean] {
  if (p.done) return ['Abgeschlossen', false]
  if (!missing(p)) return ['Ziel erreicht', false]
  if (p.due_date && daysUntil(p.due_date) < 0) return [`Seit ${dayShort(p.due_date)} fehlen ${money(missing(p))}`, true]
  const rate = monthlyRate(p)
  return [`Noch ${money(missing(p))}` + (rate ? `, ${money(rate, true)} im Monat bis ${monthName(p.due_date.slice(0, 7))}` : ''), false]
}

function Progress({ pot }: { pot: Pot }) {
  const percent = Math.min(100, Math.max(0, Math.floor((pot.saved / pot.target) * 100)))
  return (
    <span className="bar-track" style={{ display: 'block' }} role="progressbar" aria-valuenow={percent} aria-valuemin={0} aria-valuemax={100} aria-label={`${pot.name}: ${percent} Prozent`}>
      <i style={{ width: `${percent}%` }} />
    </span>
  )
}

function PotRow({ pot: p }: { pot: Pot }) {
  const app = useApp()
  const [text, warn] = hint(p)
  return (
    <li>
      <button type="button" className="row pot" onClick={() => app.open({ type: 'pot-detail', id: p.id })}>
        <CategoryIcon icon={app.categories.find((c) => c.id === p.category_id)?.icon ?? 'piggy'} />
        <span className="row-main">
          <span className="pot-line">
            <span className="row-title">{p.name}</span>
            <span className="num">{p.private && <Lock size={14} className="mark" aria-label="Privat" />} {money(p.saved, true)} von {money(p.target, true)}</span>
          </span>
          <Progress pot={p} />
          <span className={'row-sub' + (warn ? ' warn' : '')}>{text}</span>
        </span>
      </button>
    </li>
  )
}

export function PotsPage() {
  const app = useApp()
  const q = usePots()
  if (q.isError) return <div className="page"><LoadError error={q.error} retry={q.refetch} /></div>
  const open = (q.data ?? []).filter((p) => !p.done)
  const done = (q.data ?? []).filter((p) => p.done)
  const rate = open.reduce((n, p) => n + (monthlyRate(p) ?? 0), 0)
  const list = (pots: Pot[]) => <ul className="rows cards">{pots.map((p) => <PotRow key={p.id} pot={p} />)}</ul>
  return (
    <div className="page page-narrow">
      <header className="page-head"><h1>Töpfe</h1></header>
      {q.isPending ? <div className="loading" aria-busy="true" /> : (
        <div className={rate > 0 ? 'split' : 'scroll'}>
          {rate > 0 && (
            <div className="side">
            <div className="panel balance">
              <span className="balance-label">Zurücklegen im Monat</span>
              <strong>{money(rate, true)}</strong>
              <span className="balance-sub">damit alle Töpfe rechtzeitig voll sind</span>
            </div>
            </div>
          )}
          <div className={rate > 0 ? 'scroll' : undefined}>
          {open.length ? list(open) : (
            <Empty title={done.length ? 'Kein offener Topf' : 'Noch keine Töpfe'}>
              Spare auf ein Ziel hin, zum Beispiel eine Klassenfahrt oder den Urlaub. Du siehst, was noch fehlt und wie viel du im Monat zurücklegen solltest.
              {app.canEdit && (
                <>
                  <br />
                  <button type="button" className="link" onClick={() => app.open({ type: 'pot' })}>Topf anlegen</button>
                </>
              )}
            </Empty>
          )}
          {!!done.length && (
            <details className="group">
              <summary>Abgeschlossen ({done.length})</summary>
              {list(done)}
            </details>
          )}
          </div>
        </div>
      )}
    </div>
  )
}

export function PotDetail({ id, onClose }: { id: number; onClose: () => void }) {
  const app = useApp()
  const p = usePots().data?.find((x) => x.id === id)
  const entries = usePotEntries(id).data ?? []
  const report = useReport()
  const [confirm, setConfirm] = useState(false)
  const save = useAction((pot: Pot) => api('PUT', `/pots/${id}`, pot))
  const remove = useAction(() => api('DELETE', `/pots/${id}`))
  if (!p) return null
  if (confirm) {
    return (
      <Confirm
        title={`${p.name} löschen?`}
        text="Der Topf verschwindet. Die Einzahlungen bleiben als normale Ausgänge in ihren Monaten stehen."
        action="Topf löschen"
        danger
        onClose={() => setConfirm(false)}
        onConfirm={async () => (await report(remove.mutateAsync(), 'Topf gelöscht')) && onClose()}
      />
    )
  }
  const full = !missing(p)
  const rate = monthlyRate(p)
  const finish = async () => (await report(save.mutateAsync({ ...p, done: true }), 'Topf abgeschlossen')) && onClose()
  const payIn = () => app.open({ type: 'entry', kind: 'expense', pot: p, amount: dueNow(p) || rate || undefined })
  return (
    <Sheet
      title={p.name}
      onClose={onClose}
      onSubmit={() => (full ? void finish() : payIn())}
      menu={app.canEdit && (
        <Menu
          label="Aktionen"
          trigger={<EllipsisVertical size={20} />}
          items={[
            { label: 'Bearbeiten', icon: <Pencil size={18} />, run: () => app.open({ type: 'pot', pot: p }) },
            !p.done && full && { label: 'Einzahlen', icon: <Plus size={18} />, run: payIn },
            !p.done && p.saved > 0 && { label: 'Geld herausnehmen', icon: <Minus size={18} />, run: () => app.open({ type: 'entry', kind: 'income', pot: p }) },
            p.done
              ? { label: 'Wieder öffnen', icon: <RotateCcw size={18} />, run: () => void report(save.mutateAsync({ ...p, done: false }), 'Topf ist wieder offen') }
              : !full && { label: 'Abschließen', icon: <Check size={18} />, run: () => void finish() },
            'line',
            { label: 'Löschen', icon: <Trash2 size={18} />, danger: true, run: () => setConfirm(true) },
          ]}
        />
      )}
      footer={app.canEdit && !p.done && (
        <button className="btn btn-primary" disabled={save.isPending}>{full ? <><Check size={18} /> Abschließen</> : <><Plus size={18} /> Einzahlen</>}</button>
      )}
    >
      <div className="pot-sum">
        <strong>{money(p.saved)}</strong> <span className="muted">von {money(p.target)}</span>
        <Progress pot={p} />
        <span className="muted">{p.done ? 'Abgeschlossen' : full ? 'Ziel erreicht' : `Es fehlen noch ${money(missing(p))}`}</span>
      </div>
      {full && !p.done && <p className="notice">Alles beisammen. Wenn du das Ziel bezahlst, trage keinen weiteren Ausgang ein: Die Einzahlungen sind schon gebucht. Schließe den Topf einfach ab.</p>}
      {!p.done && rate && <p className="notice">Mit <strong>{money(rate, true)} im Monat</strong> bist du bis {dayFull(p.due_date)} am Ziel.{p.this_month > 0 && ` Diesen Monat hast du schon ${money(p.this_month)} eingezahlt.`}</p>}
      {!p.done && !full && p.due_date && !rate && <p className="notice notice-warn">Der Termin am {dayFull(p.due_date)} ist vorbei.</p>}
      {p.note && <p className="pre muted">{p.note}</p>}
      {(entries.length > 0 || p.start_amount > 0) && (
        <section className="prices">
          <h3>Verlauf</h3>
          <ul>
            {entries.map((e) => (
              <li key={e.id}>
                <button type="button" className="row" onClick={() => app.open({ type: 'entry', entry: e })}>
                  <span className="row-main">
                    <span className="row-title">{dayFull(e.date)}</span>
                    <span className="row-sub">{[e.title !== p.name && e.title, app.people.length > 1 && app.personName(e.user_id)].filter(Boolean).join(', ')}</span>
                  </span>
                  <span className="num">{e.kind === 'income' ? '−' : '+'}{money(e.amount)}</span>
                  <ChevronRight size={18} className="mark" />
                </button>
              </li>
            ))}
            {p.start_amount > 0 && (
              <li className="row">
                <span className="row-main"><span className="row-title">Zu Beginn vorhanden</span></span>
                <span className="num">+{money(p.start_amount)}</span>
              </li>
            )}
          </ul>
        </section>
      )}
    </Sheet>
  )
}

export function PotForm({ pot, onClose }: { pot?: Pot; onClose: () => void }) {
  const app = useApp()
  const toast = useToast()
  const [p, set] = useState({
    name: pot?.name ?? '',
    due_date: pot?.due_date ?? '',
    category_id: pot ? pot.category_id : (app.categories.find((c) => c.kind === 'expense' && c.icon === 'piggy')?.id ?? null),
    private: pot?.private ?? false,
    note: pot?.note ?? '',
    done: pot?.done ?? false,
  })
  const [target, setTarget] = useState(pot ? centsToInput(pot.target) : '')
  const [start, setStart] = useState(pot?.start_amount ? centsToInput(pot.start_amount) : '')
  const { save, busy } = useSave(pot ? 'PUT' : 'POST', pot ? `/pots/${pot.id}` : '/pots')
  const up = (x: Partial<typeof p>) => set({ ...p, ...x })
  const submit = async () => {
    const goal = parseMoney(target)
    const already = start.trim() ? parseMoney(start) : 0
    if (!goal) return toast({ text: 'Bitte einen Zielbetrag eingeben, zum Beispiel 400', error: true })
    if (already === null) return toast({ text: 'Bitte den schon angezahlten Betrag prüfen', error: true })
    if (await save({ ...p, target: goal, start_amount: already }, pot ? 'Gespeichert' : 'Topf angelegt')) onClose()
  }
  return (
    <Sheet title={pot ? pot.name : 'Neuer Topf'} onClose={onClose} onSubmit={submit} footer={<button className="btn btn-primary" disabled={busy}>Speichern</button>}>
      <TextField label="Worauf sparst du?" value={p.name} onChange={(name) => up({ name })} placeholder="Zum Beispiel Klassenfahrt" autoFocus={!pot} maxLength={200} />
      <MoneyField label="Zielbetrag" value={target} onChange={setTarget} />
      <MoneyField label="Schon angezahlt oder gespart" hint="Zählt zum Ziel, wird aber in keinem Monat als Ausgang gebucht." value={start} onChange={setStart} />
      <TextField label="Bis wann? (optional)" type="date" value={p.due_date} onChange={(due_date) => up({ due_date })} hint="Damit rechnet MoneyTrack aus, wie viel du im Monat zurücklegen solltest." />
      <CategoryField kind="expense" value={p.category_id} onChange={(category_id) => up({ category_id })} />
      {app.people.length > 1 && (!pot || pot.user_id === app.me.id) && (
        <Switch label="Nur für mich sichtbar" hint="Gilt auch für alle Einzahlungen in diesen Topf." checked={p.private} onChange={(v) => up({ private: v })} />
      )}
      <Field label="Notiz">{(id) => <textarea id={id} rows={3} value={p.note} onChange={(e) => up({ note: e.target.value })} />}</Field>
    </Sheet>
  )
}

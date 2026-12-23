import { Copy, EllipsisVertical, FileText, Trash2 } from 'lucide-react'
import { useState } from 'react'
import { api, useAction, useContracts, type Contract, type Entry, type Kind, type Todo } from './api'
import { useApp } from './context'
import { addDays, centsToInput, currencySymbol, dayFull, intervals, localToday, parseMoney } from './format'
import { useViewedMonth } from './month'
import { Field, Menu, Segmented, SelectField, Sheet, Switch, TextField, useReport, useToast } from './ui'

const kinds: [Kind, string][] = [['expense', 'Ausgang'], ['income', 'Eingang']]

function MoneyField({ value, onChange, autoFocus }: { value: string; onChange: (v: string) => void; autoFocus?: boolean }) {
  return (
    <Field label="Betrag">
      {(id) => (
        <div className="money-input">
          <input id={id} inputMode="decimal" autoComplete="off" placeholder="0,00" value={value} autoFocus={autoFocus} onChange={(e) => onChange(e.target.value)} />
          <span aria-hidden>{currencySymbol()}</span>
        </div>
      )}
    </Field>
  )
}

function CategoryField({ kind, value, onChange }: { kind: Kind; value: number | null; onChange: (v: number | null) => void }) {
  const { categories } = useApp()
  return (
    <SelectField
      label="Kategorie"
      value={value ?? ''}
      onChange={(v) => onChange(v ? +v : null)}
      options={[['', 'Ohne Kategorie'], ...categories.filter((c) => c.kind === kind).map((c): [number, string] => [c.id, c.name])]}
    />
  )
}

/** Person and privacy: only relevant once more than one person uses the app. */
function OwnerFields({ user, priv, onChange, foreign }: {
  user: number
  priv: boolean
  onChange: (p: { user_id: number; private: boolean }) => void
  foreign?: boolean // belongs to someone else and so cannot be made private
}) {
  const { people, me } = useApp()
  const active = people.filter((p) => !p.disabled || p.id === user)
  if (people.length < 2) return null
  return (
    <>
      <SelectField label="Person" value={user} onChange={(v) => onChange({ user_id: +v, private: priv && +v === me.id })} options={active.map((p) => [p.id, p.name])} />
      {!foreign && <Switch label="Nur für mich sichtbar" checked={priv} onChange={(p) => onChange({ user_id: p ? me.id : user, private: p })} />}
    </>
  )
}

function useSave<T>(method: string, path: string) {
  const action = useAction((body: T) => api(method, path, body))
  const report = useReport()
  return { busy: action.isPending, save: (body: T, done?: string) => report(action.mutateAsync(body), done) }
}

export function EntryForm({ entry, kind = 'expense', copy, onClose }: { entry?: Entry; kind?: Kind; copy?: boolean; onClose: () => void }) {
  const app = useApp()
  const toast = useToast()
  const report = useReport()
  const month = useViewedMonth()
  const today = localToday()
  const existing = entry && !copy
  const [e, set] = useState({
    kind: entry?.kind ?? kind,
    title: entry?.title ?? '',
    note: entry?.note ?? '',
    date: existing ? entry.date : month === today.slice(0, 7) ? today : month + '-01',
    category_id: entry?.category_id ?? null,
    user_id: entry?.user_id ?? app.me.id,
    private: entry?.private ?? false,
  })
  const [amount, setAmount] = useState(entry ? centsToInput(entry.amount) : '')
  const { save, busy } = useSave(existing ? 'PUT' : 'POST', existing ? `/entries/${entry.id}` : '/entries')
  const remove = useAction((id: number) => api('DELETE', `/entries/${id}`))
  const restore = useAction((old: Entry) => api('POST', '/entries', old))
  const up = (p: Partial<typeof e>) => set({ ...e, ...p })

  const submit = async () => {
    const cents = parseMoney(amount)
    if (!cents) return toast({ text: 'Bitte einen Betrag eingeben, zum Beispiel 12,50', error: true })
    const title = e.title.trim() || app.categories.find((c) => c.id === e.category_id)?.name || ''
    if (await save({ ...e, title, amount: cents }, 'Gespeichert')) onClose()
  }
  const del = async () => {
    if (!entry || !(await report(remove.mutateAsync(entry.id)))) return
    onClose()
    toast({ text: 'Gelöscht', action: entry.contract_id ? undefined : { label: 'Rückgängig', run: () => void report(restore.mutateAsync(entry)) } })
  }
  return (
    <Sheet
      title={existing ? (e.kind === 'income' ? 'Eingang' : 'Ausgang') : 'Neuer Eintrag'}
      onClose={onClose}
      onSubmit={submit}
      menu={existing && app.canEdit && (
        <Menu
          label="Aktionen"
          trigger={<EllipsisVertical size={20} />}
          items={[
            entry.contract_id
              ? { label: 'Vertrag ansehen', icon: <FileText size={18} />, run: () => app.open({ type: 'contract-detail', id: entry.contract_id! }) }
              : { label: 'Als Vertrag markieren', icon: <FileText size={18} />, run: () => app.open({ type: 'contract', from: entry }) },
            { label: 'Duplizieren', icon: <Copy size={18} />, run: () => app.open({ type: 'entry', entry, copy: true }) },
            'line',
            { label: 'Löschen', icon: <Trash2 size={18} />, danger: true, run: () => void del() },
          ]}
        />
      )}
      footer={app.canEdit && <button className="btn btn-primary" disabled={busy}>Speichern</button>}
    >
      <fieldset className="plain" disabled={!app.canEdit}>
        <Segmented label="Art" value={e.kind} options={kinds} onChange={(k) => up({ kind: k, category_id: null })} />
        <MoneyField value={amount} onChange={setAmount} autoFocus={!existing} />
        <CategoryField kind={e.kind} value={e.category_id} onChange={(category_id) => up({ category_id })} />
        <TextField label="Bezeichnung" value={e.title} onChange={(title) => up({ title })} placeholder={app.categories.find((c) => c.id === e.category_id)?.name ?? 'Wofür?'} maxLength={200} />
        <TextField label="Datum" type="date" value={e.date} onChange={(date) => up({ date })} />
        <details className="more" open={!!e.note || e.private || (existing && e.user_id !== app.me.id)}>
          <summary>{app.people.length > 1 ? 'Person und Notiz' : 'Notiz'}</summary>
          <OwnerFields user={e.user_id} priv={e.private} foreign={existing && entry.user_id !== app.me.id} onChange={up} />
          <Field label="Notiz">{(id) => <textarea id={id} rows={3} value={e.note} onChange={(ev) => up({ note: ev.target.value })} />}</Field>
        </details>
      </fieldset>
    </Sheet>
  )
}

export function ContractForm({ contract, from, kind = 'expense', onClose }: { contract?: Contract; from?: Entry; kind?: Kind; onClose: () => void }) {
  const app = useApp()
  const toast = useToast()
  const [c, set] = useState(() => contract ?? {
    kind: from?.kind ?? kind,
    name: from?.title ?? '',
    provider: '',
    customer_no: '',
    url: '',
    note: '',
    interval_months: 1,
    due_date: from?.date ?? localToday(),
    category_id: from?.category_id ?? null,
    user_id: from?.user_id ?? app.me.id,
    private: from?.private ?? false,
    auto_book: true,
    start_date: '',
    term_months: 0,
    renewal_months: 1,
    notice_value: 1,
    notice_unit: 'month' as const,
  })
  const source = contract ?? from
  const [amount, setAmount] = useState(source ? centsToInput(source.amount) : '')
  const [term, setTerm] = useState(c.term_months ? String(c.term_months) : '')
  const [notice, setNotice] = useState(String(c.notice_value))
  const { save, busy } = useSave(contract ? 'PUT' : 'POST', contract ? `/contracts/${contract.id}` : '/contracts')
  const up = (p: Partial<Contract>) => set({ ...c, ...p } as typeof c)
  const income = c.kind === 'income'

  const submit = async () => {
    const cents = parseMoney(amount)
    if (!cents) return toast({ text: 'Bitte einen Betrag eingeben, zum Beispiel 12,50', error: true })
    const body = { ...c, amount: cents, term_months: income ? 0 : +term || 0, notice_value: +notice || 0, from_entry: from?.id }
    if (await save(body, contract ? 'Gespeichert' : income ? 'Regelmäßiger Eingang angelegt' : 'Vertrag angelegt')) onClose()
  }
  const options = intervals.some((i) => i[0] === c.interval_months) ? intervals : [...intervals, [c.interval_months, `Alle ${c.interval_months} Monate`, ''] as const]
  return (
    <Sheet
      title={contract ? contract.name : income ? 'Regelmäßiger Eingang' : 'Neuer Vertrag'}
      onClose={onClose}
      onSubmit={submit}
      footer={<button className="btn btn-primary" disabled={busy}>Speichern</button>}
    >
      <Segmented label="Art" value={c.kind} options={kinds} onChange={(k) => up({ kind: k, category_id: null })} />
      <TextField label="Name" value={c.name} onChange={(name) => up({ name })} placeholder={income ? 'Zum Beispiel Gehalt' : 'Zum Beispiel Strom'} maxLength={200} />
      <MoneyField value={amount} onChange={setAmount} />
      <div className="pair">
        <SelectField label="Zahlung" value={c.interval_months} onChange={(v) => up({ interval_months: +v })} options={options.map((i) => [i[0], i[1]])} />
        <TextField label="Eine Zahlung am" type="date" value={c.due_date} onChange={(due_date) => up({ due_date })} />
      </div>
      <CategoryField kind={c.kind} value={c.category_id} onChange={(category_id) => up({ category_id })} />
      <Switch
        label="Automatisch buchen"
        hint={contract ? 'Änderungen gelten ab der nächsten Buchung.' : 'Trägt jede Zahlung im passenden Monat ein.'}
        checked={c.auto_book}
        onChange={(auto_book) => up({ auto_book })}
      />
      {!income && (
        <details className="more" open={!!c.term_months}>
          <summary>Laufzeit und Kündigungsfrist</summary>
          <div className="pair">
            <TextField label="Vertragsbeginn" type="date" value={c.start_date} onChange={(start_date) => up({ start_date })} />
            <TextField label="Mindestlaufzeit (Monate)" inputMode="numeric" value={term} placeholder="Keine" onChange={(v) => setTerm(v.replace(/\D/g, ''))} />
          </div>
          <div className="pair">
            <TextField label="Kündigungsfrist" inputMode="numeric" value={notice} onChange={(v) => setNotice(v.replace(/\D/g, ''))} />
            <SelectField label="Einheit" value={c.notice_unit} onChange={(v) => up({ notice_unit: v as Contract['notice_unit'] })} options={[['day', 'Tage'], ['week', 'Wochen'], ['month', 'Monate']]} />
          </div>
          <SelectField
            label="Verlängert sich danach um"
            value={c.renewal_months}
            onChange={(v) => up({ renewal_months: +v })}
            options={[[0, 'Unbefristet, jederzeit kündbar'], ...[1, 3, 6, 12, 24].map((n): [number, string] => [n, n === 1 ? '1 Monat' : `${n} Monate`]), ...([0, 1, 3, 6, 12, 24].includes(c.renewal_months) ? [] : [[c.renewal_months, `${c.renewal_months} Monate`] as [number, string]])]}
          />
        </details>
      )}
      <details className="more" open={!!(c.provider || c.customer_no || c.url || c.note)}>
        <summary>Weitere Angaben</summary>
        <OwnerFields user={c.user_id} priv={c.private} foreign={!!source && source.user_id !== app.me.id} onChange={up} />
        <TextField label={income ? 'Von' : 'Anbieter'} value={c.provider} onChange={(provider) => up({ provider })} />
        <TextField label="Kundennummer" value={c.customer_no} onChange={(customer_no) => up({ customer_no })} />
        <TextField label="Link zum Kundenkonto" type="url" inputMode="url" value={c.url} onChange={(url) => up({ url })} placeholder="https://" />
        <Field label="Notiz">{(id) => <textarea id={id} rows={3} value={c.note} onChange={(e) => up({ note: e.target.value })} />}</Field>
      </details>
    </Sheet>
  )
}

export function EndContractForm({ contract, onClose }: { contract: Contract; onClose: () => void }) {
  const [date, setDate] = useState(contract.last_day || localToday())
  const { save, busy } = useSave('PUT', `/contracts/${contract.id}/end`)
  return (
    <Sheet
      title={`${contract.name} ist gekündigt`}
      onClose={onClose}
      onSubmit={async () => (await save({ end_date: date }, 'Kündigung eingetragen')) && onClose()}
      footer={<button className="btn btn-primary" disabled={busy || !date}>Speichern</button>}
    >
      <TextField label="Letzter Tag des Vertrags" type="date" value={date} onChange={setDate} hint="Danach wird nichts mehr gebucht." />
    </Sheet>
  )
}

export function TodoForm({ todo, contract, onClose }: { todo?: Todo; contract?: Contract; onClose: () => void }) {
  const app = useApp()
  const report = useReport()
  const contracts = useContracts().data ?? []
  const [t, set] = useState(() => {
    if (todo) return todo
    const due = contract?.cancel_by ?? ''
    // Remind two weeks ahead, or right away if there is less time left.
    const remind = due && [addDays(due, -14), localToday()].sort()[1]
    return {
      title: contract ? `${contract.name} kündigen` : '',
      note: '',
      due_date: due,
      remind_date: remind,
      contract_id: contract?.id ?? null,
      assigned_to: null as number | null,
      private: contract?.private ?? false,
      created_by: app.me.id,
      done: false,
    }
  })
  const { save, busy } = useSave(todo ? 'PUT' : 'POST', todo ? `/todos/${todo.id}` : '/todos')
  const remove = useAction((id: number) => api('DELETE', `/todos/${id}`))
  const up = (p: Partial<Todo>) => set({ ...t, ...p } as typeof t)
  const linked = contracts.filter((c) => !c.end_date || c.id === t.contract_id)
  return (
    <Sheet
      title={todo ? 'Aufgabe' : 'Neue Aufgabe'}
      onClose={onClose}
      onSubmit={async () => (await save(t, 'Gespeichert')) && onClose()}
      menu={todo && app.canEdit && (
        <Menu
          label="Aktionen"
          trigger={<EllipsisVertical size={20} />}
          items={[
            !!t.contract_id && linked.some((c) => c.id === t.contract_id) && { label: 'Vertrag ansehen', icon: <FileText size={18} />, run: () => app.open({ type: 'contract-detail', id: t.contract_id! }) },
            { label: 'Löschen', icon: <Trash2 size={18} />, danger: true, run: async () => (await report(remove.mutateAsync(todo.id), 'Aufgabe gelöscht')) && onClose() },
          ]}
        />
      )}
      footer={app.canEdit && <button className="btn btn-primary" disabled={busy}>Speichern</button>}
    >
      <fieldset className="plain" disabled={!app.canEdit}>
        <TextField label="Was ist zu tun?" value={t.title} onChange={(title) => up({ title })} autoFocus={!todo && !contract} maxLength={200} />
        <div className="pair">
          <TextField label="Fällig am" type="date" value={t.due_date} onChange={(due_date) => up({ due_date })} />
          <TextField label="Erinnern am" type="date" value={t.remind_date} onChange={(remind_date) => up({ remind_date })} />
        </div>
        {contract?.cancel_by && <p className="notice">Die Kündigung muss spätestens am {dayFull(contract.cancel_by)} beim Anbieter sein.</p>}
        {!!linked.length && (
          <SelectField label="Vertrag" value={t.contract_id ?? ''} onChange={(v) => up({ contract_id: v ? +v : null })} options={[['', 'Keiner'], ...linked.map((c): [number, string] => [c.id, c.name])]} />
        )}
        {app.people.length > 1 && (
          <>
            {!t.private && (
              <SelectField
                label="Wer kümmert sich?"
                value={t.assigned_to ?? ''}
                onChange={(v) => up({ assigned_to: v ? +v : null })}
                options={[['', 'Egal, alle werden erinnert'], ...app.people.filter((p) => !p.disabled || p.id === t.assigned_to).map((p): [number, string] => [p.id, p.name])]}
              />
            )}
            {t.created_by === app.me.id && <Switch label="Nur für mich sichtbar" checked={t.private} onChange={(p) => up({ private: p })} />}
          </>
        )}
        <Field label="Notiz">{(id) => <textarea id={id} rows={3} value={t.note} onChange={(e) => up({ note: e.target.value })} />}</Field>
      </fieldset>
    </Sheet>
  )
}

import { Bell, CalendarX2, ChevronRight, TrendingUp, EllipsisVertical, ExternalLink, Lock, Pencil, RotateCcw, Trash2, X } from 'lucide-react'
import { useState } from 'react'
import { api, useAction, useContracts, useTodos, type Contract, type Todo } from './api'
import { useApp } from './context'
import { dayFull, dayShort, daysUntil, localToday, money, per, relativeDay } from './format'
import { CategoryIcon } from './icons'
import { Confirm, Empty, LoadError, Menu, Picker, Sheet, useReport } from './ui'

const monthly = (c: Contract) => c.amount / c.interval_months
const ended = (c: Contract) => !!c.end_date && daysUntil(c.end_date) < 0
export const plannedCancel = (c: Contract, todos: Todo[]) => todos.find((t) => t.contract_id === c.id && !t.done)

const upcoming = (c: Contract) => c.prices.find((p) => p.valid_from > localToday())
const priceAt = (c: Contract, day: string) => c.prices.findLast((p) => p.valid_from <= day)!

function status(c: Contract, todos: Todo[]): [string, 'warn' | 'muted' | ''] {
  if (c.end_date) return [`${ended(c) ? 'Beendet' : 'Gekündigt'} zum ${dayShort(c.end_date)}`, 'muted']
  const todo = plannedCancel(c, todos)
  if (todo) return [`Vorgemerkt: ${todo.title}${todo.due_date ? `, ${relativeDay(todo.due_date)}` : ''}`, 'warn']
  const next = upcoming(c)
  if (next && (!c.cancel_by || daysUntil(c.cancel_by) > 30)) return [`Ab ${dayShort(next.valid_from)}: ${money(next.amount)}`, '']
  if (c.cancel_by) return [`Kündbar bis ${dayShort(c.cancel_by)}`, daysUntil(c.cancel_by) <= 30 ? 'warn' : '']
  return ['', '']
}

type Sort = 'category' | 'deadline' | 'amount' | 'name'
interface Slice { id: number; name: string; amount: number }

const percent = (part: number, whole: number) => {
  const p = whole ? (part / whole) * 100 : 0
  return p > 0 && p < 1 ? '< 1 %' : `${Math.round(p)} %`
}

const SHOWN = 6

/** Where the fixed costs go: one bar per category, as a share of all of them. */
function Shares({ slices, total, selected, onSelect }: { slices: Slice[]; total: number; selected: number | null; onSelect: (id: number | null) => void }) {
  const [all, setAll] = useState(false)
  const hidden = slices.length > SHOWN + 1 && !all ? slices.length - SHOWN : 0
  return (
    <div className="shares">
      <ul>
        {slices.slice(0, slices.length - hidden).map((s) => (
          <li key={s.id}>
            <button type="button" className={selected !== null && selected !== s.id ? 'dim' : ''} aria-pressed={selected === s.id} onClick={() => onSelect(selected === s.id ? null : s.id)}>
              <span className="share-line">
                <span className="share-name">{s.name}</span>
                <span className="num muted">{money(s.amount)}</span>
                <strong className="num">{percent(s.amount, total)}</strong>
              </span>
              <span className="bar-track" aria-hidden><i style={{ width: `${(s.amount / total) * 100}%` }} /></span>
            </button>
          </li>
        ))}
      </ul>
      {(hidden > 0 || all) && (
        <button type="button" className="link small" onClick={() => setAll(!all)}>{all ? 'Weniger anzeigen' : `${hidden} weitere anzeigen`}</button>
      )}
    </div>
  )
}

export function ContractsPage() {
  const app = useApp()
  const q = useContracts()
  const todos = useTodos().data ?? []
  const [sort, setSort] = useState<Sort>('category')
  const [filter, setFilter] = useState<number | null>(null)
  if (q.isError) return <div className="page"><LoadError error={q.error} retry={q.refetch} /></div>
  const all = (q.data ?? []).toSorted((a, b) =>
    sort === 'amount' ? monthly(b) - monthly(a)
    : sort === 'deadline' ? (a.cancel_by || '9').localeCompare(b.cancel_by || '9')
    : a.name.localeCompare(b.name, 'de'),
  )
  const active = all.filter((c) => !ended(c))
  const sum = (list: Contract[]) => list.reduce((n, c) => n + monthly(c), 0)
  const costs = active.filter((c) => c.kind === 'expense')
  const incomes = active.filter((c) => c.kind === 'income')
  const cost = sum(costs)
  const income = sum(incomes)
  const catName = (id: number | null) => app.categories.find((x) => x.id === id)?.name ?? 'Ohne Kategorie'
  const byCategory = [...Map.groupBy(costs, (c) => c.category_id ?? 0)]
    .map(([id, list]) => ({ id, name: catName(id), amount: sum(list), list }))
    .sort((a, b) => b.amount - a.amount)
  // The category may be gone after an edit; then there is nothing to filter by.
  const chosen = byCategory.find((s) => s.id === filter)
  const groups: { name: string; list: Contract[]; total?: number }[] = chosen
    ? [{ name: chosen.name, list: chosen.list, total: chosen.amount }]
    : [
        ...(sort === 'category' ? byCategory.map((s) => ({ name: s.name, list: s.list, total: s.amount })) : [{ name: 'Verträge', list: costs }]),
        { name: 'Regelmäßige Eingänge', list: incomes, total: income },
        { name: 'Beendet', list: all.filter(ended) },
      ]
  return (
    <div className="page page-narrow">
      <header className="page-head">
        <h1>Verträge</h1>
        {all.length > 1 && (
          <Picker label="Sortieren nach" value={sort} onChange={setSort} options={[['category', 'Kategorie'], ['name', 'Name'], ['amount', 'Monatliche Kosten'], ['deadline', 'Kündigungsfrist']]} />
        )}
      </header>
      {q.isPending ? <div className="loading" aria-busy="true" /> : !all.length ? (
        <Empty title="Noch keine Verträge">
          Miete, Strom, Handy oder Streaming: Einmal angelegt, werden Verträge jeden Monat automatisch gebucht und du wirst vor Ablauf der Kündigungsfrist erinnert.
          {app.canEdit && (
            <>
              <br />
              <button type="button" className="link" onClick={() => app.open({ type: 'contract' })}>Ersten Vertrag anlegen</button>
            </>
          )}
        </Empty>
      ) : (
        <div className="split">
          <div className="side">
          <section className="panel balance">
            <span className="balance-label">Feste Kosten im Monat</span>
            <strong>{money(cost)}</strong>
            <span className="balance-sub">
              {money(cost * 12)} im Jahr{income > 0 && cost > 0 && `, ${percent(cost, income)} der regelmäßigen Eingänge`}
            </span>
            {byCategory.length > 0 && <Shares slices={byCategory} total={cost} selected={chosen?.id ?? null} onSelect={setFilter} />}
          </section>
          </div>
          <div className="scroll" key={`${sort} ${filter}`}>
          {chosen && (
            <button type="button" className="filter-chip" onClick={() => setFilter(null)}>
              Nur {chosen.name} <X size={14} aria-label="Filter entfernen" />
            </button>
          )}
          {groups.filter((g) => g.list.length).map(({ name, list, total }, i) => (
            <div className="group" key={`${name}-${i}`}>
              <h2>
                <span>{name}</span>
                {total !== undefined && <span className="num">{money(total)} im Monat</span>}
              </h2>
              <ul className="rows">
                {list.map((c) => {
                  const [text, tone] = status(c, todos)
                  const about = [name !== catName(c.category_id) && catName(c.category_id), c.provider, app.people.length > 1 && app.personName(c.user_id)].filter(Boolean).join(', ')
                  return (
                    <li key={c.id}>
                      <button type="button" className="row contract" onClick={() => app.open({ type: 'contract-detail', id: c.id })}>
                        <CategoryIcon icon={app.categories.find((x) => x.id === c.category_id)?.icon} />
                        <span className="row-main">
                          <span className="row-title">{c.name}</span>
                          {about && <span className="row-sub">{about}</span>}
                          {text && <span className={'row-sub row-status ' + tone}>{text}</span>}
                        </span>
                        {c.private && <Lock size={15} className="mark" aria-label="Privat" />}
                        <span className="num">
                          {money(c.amount)}
                          <small>{per(c.interval_months)}</small>
                          {c.interval_months > 1 && <small>{money(monthly(c))} im Monat</small>}
                        </span>
                      </button>
                    </li>
                  )
                })}
              </ul>
            </div>
          ))}
          </div>
        </div>
      )}
    </div>
  )
}

const units = { day: ['Tag', 'Tage'], week: ['Woche', 'Wochen'], month: ['Monat', 'Monate'] } as const
const count = (n: number, unit: keyof typeof units) => `${n} ${units[unit][n === 1 ? 0 : 1]}`

export function ContractDetail({ id, onClose }: { id: number; onClose: () => void }) {
  const app = useApp()
  const c = useContracts().data?.find((x) => x.id === id)
  const todos = useTodos().data ?? []
  const report = useReport()
  const [confirm, setConfirm] = useState(false)
  const end = useAction((end_date: string) => api('PUT', `/contracts/${id}/end`, { end_date }))
  const remove = useAction(() => api('DELETE', `/contracts/${id}`))
  if (!c) return null
  const openTodo = plannedCancel(c, todos)

  if (confirm) {
    return (
      <Confirm
        title={`${c.name} löschen?`}
        text="Der Vertrag wird entfernt und nicht mehr gebucht. Bereits gebuchte Zahlungen bleiben erhalten."
        action="Vertrag löschen"
        danger
        onClose={() => setConfirm(false)}
        onConfirm={async () => (await report(remove.mutateAsync(), 'Vertrag gelöscht')) && onClose()}
      />
    )
  }

  const rows: [string, React.ReactNode][] = [
    ['Betrag', (
      <>
        {money(c.amount)} {per(c.interval_months)}
        {c.parts.map((p, i) => <small key={i} className="part"><span>{p.label}</span><span className="num">{money(p.amount)}</span></small>)}
      </>
    )],
    ['Nächste Zahlung', c.next_due && `${dayFull(c.next_due)}, ${money(priceAt(c, c.next_due).amount)}`],
    ['Kategorie', app.categories.find((x) => x.id === c.category_id)?.name],
    ['Anbieter', c.provider],
    ['Kundennummer', c.customer_no],
    ['Person', app.people.length > 1 && app.personName(c.user_id)],
    ['Beginn', c.start_date && dayFull(c.start_date)],
    ['Laufzeit', !!c.term_months && count(c.term_months, 'month') + (c.renewal_months ? `, dann jeweils ${count(c.renewal_months, 'month')}` : ', dann unbefristet')],
    ['Kündigungsfrist', !!c.notice_value && count(c.notice_value, c.notice_unit)],
    ['Buchung', !c.auto_book && 'Wird nicht automatisch gebucht'],
    ['Notiz', c.note && <span className="pre">{c.note}</span>],
    ['Link', c.url && <a href={c.url} target="_blank" rel="noreferrer">Kundenkonto öffnen <ExternalLink size={14} /></a>],
  ]
  return (
    <Sheet
      title={c.name}
      onClose={onClose}
      menu={app.canEdit && (
        <Menu
          label="Aktionen"
          trigger={<EllipsisVertical size={20} />}
          items={[
            { label: 'Bearbeiten', icon: <Pencil size={18} />, run: () => app.open({ type: 'contract', contract: c }) },
            { label: 'Preis ändert sich', icon: <TrendingUp size={18} />, run: () => app.open({ type: 'price', contract: c }) },
            c.end_date
              ? { label: 'Kündigung zurücknehmen', icon: <RotateCcw size={18} />, run: () => void report(end.mutateAsync(''), 'Vertrag läuft weiter') }
              : { label: 'Ist gekündigt', icon: <CalendarX2 size={18} />, run: () => app.open({ type: 'end-contract', contract: c }) },
            'line',
            { label: 'Löschen', icon: <Trash2 size={18} />, danger: true, run: () => setConfirm(true) },
          ]}
        />
      )}
      onSubmit={() => app.open(openTodo ? { type: 'todo', todo: openTodo } : { type: 'todo', contract: c })}
      footer={app.canEdit && c.kind === 'expense' && !c.end_date && (
        <button className="btn btn-primary"><Bell size={18} /> {openTodo ? 'Erinnerung ansehen' : 'Kündigung vormerken'}</button>
      )}
    >
      {c.end_date ? (
        <p className="notice">{ended(c) ? 'Beendet' : 'Gekündigt'} zum {dayFull(c.end_date)}.</p>
      ) : c.cancel_by ? (
        <p className={'notice' + (daysUntil(c.cancel_by) <= 30 ? ' notice-warn' : '')}>
          Kündbar bis <strong>{dayFull(c.cancel_by)}</strong>, der Vertrag endet dann am {dayFull(c.last_day)}.
        </p>
      ) : null}
      <dl className="facts">
        {rows.map(([k, v]) => v && <div key={k}><dt>{k}</dt><dd>{v}</dd></div>)}
      </dl>
      {c.prices.length > 1 && <PriceHistory contract={c} />}
    </Sheet>
  )
}

/** All prices, newest first. Changes can be opened; the original price cannot. */
function PriceHistory({ contract: c }: { contract: Contract }) {
  const app = useApp()
  const now = priceAt(c, localToday())
  return (
    <section className="prices">
      <h3>Preisverlauf</h3>
      <ul>
        {c.prices.map((p, i) => {
          const diff = i ? p.amount - c.prices[i - 1].amount : 0
          const body = (
            <>
              <span className="row-main">
                <span className="row-title">{p.valid_from ? `Ab ${dayFull(p.valid_from)}` : 'Zu Beginn'}</span>
                {p === now && <span className="row-sub">Aktueller Preis</span>}
              </span>
              <span className="num">
                {money(p.amount)}
                {!!diff && <small>{diff > 0 ? '+' : '−'}{money(Math.abs(diff))}</small>}
              </span>
            </>
          )
          return (
            <li key={p.valid_from}>
              {p.valid_from && app.canEdit
                ? <button type="button" className="row" onClick={() => app.open({ type: 'price', contract: c, price: p })}>{body}<ChevronRight size={18} className="mark" /></button>
                : <div className="row">{body}</div>}
            </li>
          )
        }).reverse()}
      </ul>
    </section>
  )
}

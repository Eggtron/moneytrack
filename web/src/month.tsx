import { ChevronDown, ChevronLeft, ChevronRight, Copy, EllipsisVertical, FileText, Lock, PiggyBank, X } from 'lucide-react'
import { Popover } from 'radix-ui'
import { useMemo, useState } from 'react'
import { useNavigate, useParams } from 'react-router'
import { api, useAction, useMonth, type Entry, type Kind } from './api'
import { useApp } from './context'
import { dayLong, localToday, money, monthName, monthShort, shiftMonth } from './format'
import { CategoryIcon } from './icons'
import { Overview } from './overview'
import { groupKey, Sankey, type GroupBy } from './sankey'
import { Empty, LoadError, Menu, Picker, Segmented, useReport, useToast } from './ui'

const thisMonth = () => localToday().slice(0, 7)
export const useViewedMonth = () => {
  const { ym } = useParams()
  return ym && /^\d{4}-(0[1-9]|1[0-2])$/.test(ym) ? ym : thisMonth()
}

function MonthPicker({ month, go }: { month: string; go: (m: string) => void }) {
  const [open, setOpen] = useState(false)
  const [year, setYear] = useState(+month.slice(0, 4))
  return (
    <div className="month-nav">
      <button type="button" className="icon-btn" aria-label="Vorheriger Monat" onClick={() => go(shiftMonth(month, -1))}>
        <ChevronLeft size={22} />
      </button>
      <Popover.Root open={open} onOpenChange={(o) => { setOpen(o); setYear(+month.slice(0, 4)) }}>
        <Popover.Trigger className="month-title">
          <h1>{monthName(month)}</h1>
          <ChevronDown size={20} />
        </Popover.Trigger>
        <Popover.Portal>
          <Popover.Content className="menu month-pop" sideOffset={6} collisionPadding={12} aria-label="Monat wählen">
            <div className="year-row">
              <button type="button" className="icon-btn" aria-label="Vorheriges Jahr" onClick={() => setYear(year - 1)}><ChevronLeft size={18} /></button>
              <strong>{year}</strong>
              <button type="button" className="icon-btn" aria-label="Nächstes Jahr" onClick={() => setYear(year + 1)}><ChevronRight size={18} /></button>
            </div>
            <div className="month-grid">
              {Array.from({ length: 12 }, (_, i) => {
                const ym = `${year}-${String(i + 1).padStart(2, '0')}`
                return (
                  <button
                    type="button"
                    key={ym}
                    aria-current={ym === month ? 'date' : undefined}
                    className={ym === thisMonth() ? 'now' : undefined}
                    onClick={() => { go(ym); setOpen(false) }}
                  >
                    {monthShort(i)}
                  </button>
                )
              })}
            </div>
          </Popover.Content>
        </Popover.Portal>
      </Popover.Root>
      <button type="button" className="icon-btn" aria-label="Nächster Monat" onClick={() => go(shiftMonth(month, 1))}>
        <ChevronRight size={22} />
      </button>
    </div>
  )
}

type Sort = 'date' | 'amount' | 'title' | 'category'
const sorts: [Sort, string][] = [['date', 'Datum'], ['amount', 'Betrag'], ['title', 'Name'], ['category', 'Kategorie']]

function stored<T extends string>(key: string, allowed: readonly T[], fallback: T): T {
  const v = localStorage.getItem(key) as T
  return allowed.includes(v) ? v : fallback
}

export function MonthPage() {
  const app = useApp()
  const nav = useNavigate()
  const month = useViewedMonth()
  const q = useMonth(month)
  const toast = useToast()
  const report = useReport()
  const [person, setPerson] = useState(0)
  const [kind, setKind] = useState<Kind>('expense')
  const [by, setBy] = useState<GroupBy>('category')
  const [sort, setSortState] = useState<Sort>(() => stored('sort', sorts.map((s) => s[0]), 'date'))
  const [filter, setFilter] = useState<{ key: string; name: string } | null>(null)
  const copyIncome = useAction(() => api<{ count: number }>('POST', `/months/${month}/copy-income`))

  const setSort = (s: Sort) => { localStorage.setItem('sort', s); setSortState(s) }
  const go = (m: string) => { setFilter(null); nav(m === thisMonth() ? '/' : '/monat/' + m) }

  const entries = useMemo(() => (q.data?.entries ?? []).filter((e) => !person || e.user_id === person), [q.data, person])
  const sum = (k: Kind) => entries.reduce((n, e) => n + (e.kind === k ? e.amount : 0), 0)
  const income = sum('income')
  const expense = sum('expense')
  const planned = entries.some((e) => e.planned)
  const people = app.people.filter((p) => !p.disabled || q.data?.entries.some((e) => e.user_id === p.id))

  const runCopy = () =>
    copyIncome.mutate(undefined, {
      onSuccess: ({ count }) =>
        toast({ text: count ? `${count} ${count === 1 ? 'Eingang' : 'Eingänge'} übernommen` : 'Im Vormonat gibt es keine weiteren Eingänge' }),
      onError: (e) => void report(Promise.reject(e)),
    })

  return (
    <div className="page page-month">
      <header className="page-head">
        <MonthPicker month={month} go={go} />
        <div className="head-tools">
          {people.length > 1 && (
            <Picker label="Person" value={person} onChange={(v) => { setPerson(v); setFilter(null) }} options={[[0, 'Alle'], ...people.map((p): [number, string] => [p.id, p.name])]} />
          )}
          <Menu
            label="Weitere Aktionen"
            trigger={<EllipsisVertical size={20} />}
            items={[
              app.canEdit && { label: 'Eingänge aus Vormonat übernehmen', icon: <Copy size={18} />, run: runCopy },
              app.canEdit && 'line',
              { heading: 'Diagramm gruppieren' },
              { label: 'Nach Kategorie', checked: by === 'category', run: () => { setBy('category'); setFilter(null) } },
              { label: 'Nach Person', checked: by === 'person', run: () => { setBy('person'); setFilter(null) } },
            ]}
          />
        </div>
      </header>

      {q.isError ? (
        <LoadError error={q.error} retry={q.refetch} />
      ) : q.isPending ? (
        <div className="loading" aria-busy="true" />
      ) : (
        <div className="month-cols">
          <div className="side">
          <section className="panel flow-panel">
            <div className="balance">
              <span className="balance-label">{planned ? 'Voraussichtlich ' : ''}{income >= expense ? 'übrig' : 'im Minus'}</span>
              <strong className={income < expense ? 'negative' : ''}>{money(income - expense)}</strong>
              <span className="balance-sub">
                {money(income)} Eingänge, {money(expense)} Ausgänge
              </span>
            </div>
            {entries.length ? (
              <Sankey entries={entries} by={by} selected={filter?.key ?? null} onSelect={(key, name) => {
                setFilter(key ? { key, name } : null)
                if (key) setKind(key.split(':')[0] as Kind)
              }} />
            ) : (
              <Empty title="Noch nichts eingetragen">
                {app.canEdit && (
                  <>
                    Beginne mit deinen Eingängen für {monthName(month)}.
                    <br />
                    <button type="button" className="link" onClick={() => app.open({ type: 'entry', kind: 'income' })}>Eingang eintragen</button>
                    {' oder '}
                    <button type="button" className="link" onClick={runCopy}>aus dem Vormonat übernehmen</button>
                  </>
                )}
              </Empty>
            )}
          </section>
          <Overview />
          </div>

          <section className="entries">
            <div className="list-head">
              <Segmented label="Art" value={kind} onChange={(k) => { setKind(k); setFilter(null) }} options={[['expense', 'Ausgänge'], ['income', 'Eingänge']]} />
              <Picker label="Sortieren nach" value={sort} onChange={setSort} options={sorts} align="end" />
            </div>
            {filter && (
              <button type="button" className="filter-chip" onClick={() => setFilter(null)}>
                Nur {filter.name} <X size={14} aria-label="Filter entfernen" />
              </button>
            )}
            {/* A new list starts at its top again */}
            <div className="scroll" key={`${month} ${kind} ${sort} ${filter?.key}`}>
              <EntryList entries={entries.filter((e) => e.kind === kind && (!filter || groupKey(e, by) === filter.key))} sort={sort} kind={kind} />
            </div>
          </section>
        </div>
      )}
    </div>
  )
}

function EntryList({ entries, sort, kind }: { entries: Entry[]; sort: Sort; kind: Kind }) {
  const app = useApp()
  const cat = (e: Entry) => app.categories.find((c) => c.id === e.category_id)
  const catName = (e: Entry) => cat(e)?.name ?? 'Ohne Kategorie'
  if (!entries.length) return <Empty title={kind === 'expense' ? 'Keine Ausgänge' : 'Keine Eingänge'}>Neue Einträge legst du über das Plus an.</Empty>

  const list = entries.toSorted((a, b) => {
    if (sort === 'amount') return b.amount - a.amount
    if (sort === 'title') return a.title.localeCompare(b.title, 'de')
    return b.date.localeCompare(a.date) || b.id - a.id
  })
  let groups: [string, Entry[]][] = [['', list]]
  if (sort === 'date') groups = [...Map.groupBy(list, (e) => dayLong(e.date))]
  if (sort === 'category') {
    const total = (l: Entry[]) => l.reduce((n, e) => n + e.amount, 0)
    groups = [...Map.groupBy(list, catName)].sort((a, b) => total(b[1]) - total(a[1]))
  }
  const several = app.people.length > 1
  return (
    <>
      {groups.map(([name, items]) => (
        <div className="group" key={name}>
          {name && (
            <h2>
              <span>{name}</span>
              {(sort === 'category' || items.length > 1) && <span className="num">{money(items.reduce((n, e) => n + e.amount, 0))}</span>}
            </h2>
          )}
          <ul className="rows">
            {items.map((e) => (
              <li key={`${e.id}-${e.contract_id}-${e.date}`}>
                <button
                  type="button"
                  className="row"
                  onClick={() => app.open(e.planned ? { type: 'contract-detail', id: e.contract_id! } : { type: 'entry', entry: e })}
                >
                  <CategoryIcon icon={cat(e)?.icon} />
                  <span className="row-main">
                    <span className="row-title">{e.title}</span>
                    <span className="row-sub">
                      {[sort === 'date' ? null : dayLong(e.date).replace(/^\S+ /, ''), sort === 'category' ? null : catName(e), several ? app.personName(e.user_id) : null, e.planned ? 'geplant' : null]
                        .filter(Boolean)
                        .join(', ')}
                    </span>
                  </span>
                  {e.contract_id && <FileText size={15} className="mark" aria-label="Vertrag" />}
                  {e.pot_id && <PiggyBank size={16} className="mark" aria-label="Topf" />}
                  {e.private && <Lock size={15} className="mark" aria-label="Privat" />}
                  <span className={'num' + (e.kind === 'income' ? ' plus' : '')}>{money(e.amount)}</span>
                </button>
              </li>
            ))}
          </ul>
        </div>
      ))}
    </>
  )
}

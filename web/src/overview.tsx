import { CalendarClock, ListChecks } from 'lucide-react'
import { Link } from 'react-router'
import { useContracts, usePots, useTodos } from './api'
import { useApp } from './context'
import { plannedCancel } from './contracts'
import { daysUntil, relativeDay } from './format'
import { PotRow } from './pots'

const MAX = 4

/** What is coming up and how the pots are doing, next to the month on large screens. */
export function Overview() {
  const app = useApp()
  const todos = useTodos().data ?? []
  const contracts = useContracts().data ?? []
  const pots = (usePots().data ?? []).filter((p) => !p.done)
  const upcoming = [
    ...todos
      .filter((t) => !t.done && t.due_date && daysUntil(t.due_date) <= 60)
      .map((t) => ({ key: `t${t.id}`, day: t.due_date, title: t.title, icon: ListChecks, open: () => app.open({ type: 'todo', todo: t }) })),
    ...contracts
      .filter((c) => c.cancel_by && daysUntil(c.cancel_by) <= 60 && !plannedCancel(c, todos))
      .map((c) => ({ key: `c${c.id}`, day: c.cancel_by, title: `${c.name}: Kündigungsfrist`, icon: CalendarClock, open: () => app.open({ type: 'contract-detail', id: c.id }) })),
  ].sort((a, b) => a.day.localeCompare(b.day))
  if (!upcoming.length && !pots.length) return null
  return (
    <div className="overview">
      {!!upcoming.length && (
        <section className="panel">
          <header><h2>Demnächst</h2><Link to="/todos">Alle Aufgaben</Link></header>
          <ul className="rows">
            {upcoming.slice(0, MAX).map(({ key, day, title, icon: Icon, open }) => (
              <li key={key}>
                <button type="button" className="row" onClick={open}>
                  <Icon size={20} />
                  <span className="row-main">
                    <span className="row-title">{title}</span>
                    <span className={'row-sub' + (daysUntil(day) <= 7 ? ' warn' : '')}>{relativeDay(day)}</span>
                  </span>
                </button>
              </li>
            ))}
          </ul>
        </section>
      )}
      {!!pots.length && (
        <section className="panel">
          <header><h2>Töpfe</h2><Link to="/toepfe">Alle Töpfe</Link></header>
          <ul className="rows">{pots.slice(0, MAX).map((p) => <PotRow key={p.id} pot={p} />)}</ul>
        </section>
      )}
    </div>
  )
}

import { CalendarClock, ListChecks } from 'lucide-react'
import { Link } from 'react-router'
import { useContracts, useTodos } from './api'
import { useApp } from './context'
import { plannedCancel } from './contracts'
import { daysUntil, relativeDay } from './format'

/** The next tasks and notice periods, as a strip below the month's chart on large screens. */
export function Overview() {
  const app = useApp()
  const todos = useTodos().data ?? []
  const contracts = useContracts().data ?? []
  const upcoming = [
    ...todos
      .filter((t) => !t.done && t.due_date && daysUntil(t.due_date) <= 60)
      .map((t) => ({ key: `t${t.id}`, day: t.due_date, title: t.title, icon: ListChecks, open: () => app.open({ type: 'todo', todo: t }) })),
    ...contracts
      .filter((c) => c.cancel_by && daysUntil(c.cancel_by) <= 60 && !plannedCancel(c, todos))
      .map((c) => ({ key: `c${c.id}`, day: c.cancel_by, title: `${c.name}: Kündigungsfrist`, icon: CalendarClock, open: () => app.open({ type: 'contract-detail', id: c.id }) })),
  ].sort((a, b) => a.day.localeCompare(b.day))
  if (!upcoming.length) return null
  return (
    <section className="panel overview">
      <div className="overview-row">
        <header><h2>Demnächst</h2><Link to="/todos">Aufgaben</Link></header>
        {upcoming.slice(0, 3).map(({ key, day, title, icon: Icon, open }) => (
          <button type="button" className="row" key={key} onClick={open} title={title}>
            <Icon size={20} />
            <span className="row-main">
              <span className="row-title">{title}</span>
              <span className={'row-sub' + (daysUntil(day) <= 7 ? ' warn' : '')}>{relativeDay(day)}</span>
            </span>
          </button>
        ))}
      </div>
    </section>
  )
}

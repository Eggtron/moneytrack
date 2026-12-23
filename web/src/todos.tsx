import { FileText, Lock } from 'lucide-react'
import { api, useAction, useContracts, useTodos, type Todo } from './api'
import { useApp } from './context'
import { daysUntil, relativeDay } from './format'
import { Empty, LoadError, useToast } from './ui'

export function TodosPage() {
  const app = useApp()
  const q = useTodos()
  const contracts = useContracts().data ?? []
  const toast = useToast()
  const save = useAction((t: Todo) => api('PUT', `/todos/${t.id}`, t))
  if (q.isError) return <div className="page"><LoadError error={q.error} retry={q.refetch} /></div>

  const toggle = (t: Todo) =>
    save.mutate({ ...t, done: !t.done }, {
      onError: (e) => toast({ text: e.message, error: true }),
      onSuccess: () => {
        if (t.done) return
        const c = contracts.find((c) => c.id === t.contract_id && !c.end_date)
        toast({
          text: 'Erledigt',
          action: c
            ? { label: `${c.name} als gekündigt eintragen`, run: () => app.open({ type: 'end-contract', contract: c }) }
            : { label: 'Rückgängig', run: () => save.mutate({ ...t, done: false }) },
        })
      },
    })

  const todos = q.data ?? []
  const open = todos.filter((t) => !t.done)
  const done = todos.filter((t) => t.done).reverse()
  const row = (t: Todo) => {
    const contract = contracts.find((c) => c.id === t.contract_id)
    const late = t.due_date && !t.done && daysUntil(t.due_date) <= 0
    return (
      <li key={t.id} className="todo">
        <input type="checkbox" className="tick" checked={t.done} disabled={!app.canEdit || save.isPending} onChange={() => toggle(t)} aria-label={`${t.title} erledigt`} />
        <button type="button" className="row" onClick={() => app.open({ type: 'todo', todo: t })}>
          <span className="row-main">
            <span className="row-title">{t.title}</span>
            <span className={'row-sub' + (late ? ' warn' : '')}>
              {[t.due_date && (t.done ? '' : relativeDay(t.due_date)), t.assigned_to && app.people.length > 1 && app.personName(t.assigned_to)].filter(Boolean).join(', ')}
            </span>
          </span>
          {contract && <span className="tag"><FileText size={13} /> {contract.name}</span>}
          {t.private && <Lock size={15} className="mark" aria-label="Privat" />}
        </button>
      </li>
    )
  }
  return (
    <div className="page page-narrow">
      <header className="page-head"><h1>Aufgaben</h1></header>
      {q.isPending ? <div className="loading" aria-busy="true" /> : (
        <div className={done.length ? 'split split-even' : 'scroll'}>
          <div className={done.length ? 'scroll' : undefined}>
          {open.length ? <ul className="rows">{open.map(row)}</ul> : (
            <Empty title="Nichts zu tun">Merke dir hier zum Beispiel vor, wann du einen Vertrag kündigen willst. Du bekommst rechtzeitig eine Erinnerung.</Empty>
          )}
          </div>
          {!!done.length && (
            <details className="group scroll" open={matchMedia('(min-width: 1160px)').matches}>
              <summary>Erledigt ({done.length})</summary>
              <ul className="rows">{done.map(row)}</ul>
            </details>
          )}
        </div>
      )}
    </div>
  )
}

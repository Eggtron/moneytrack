import '@fontsource-variable/hanken-grotesk'
import './styles.css'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { ArrowDownLeft, ArrowUpRight, ChartNoAxesGantt, FileText, ListChecks, PiggyBank, Plus, Settings } from 'lucide-react'
import { Component, StrictMode, useCallback, useEffect, useMemo, useState } from 'react'
import { createRoot } from 'react-dom/client'
import { BrowserRouter, Navigate, NavLink, Route, Routes, useLocation } from 'react-router'
import { ApiError, useAppState, useBootstrap, useTodos } from './api'
import { AppContext, type App as AppValue, type OpenSheet } from './context'
import { ContractDetail, ContractsPage } from './contracts'
import { ContractForm, EndContractForm, EntryForm, PriceForm, TodoForm } from './forms'
import { daysUntil, setCurrency } from './format'
import { Login } from './login'
import { MonthPage } from './month'
import { PotDetail, PotForm, PotsPage } from './pots'
import { SettingsPage } from './settings'
import { TodosPage } from './todos'
import { LoadError, Menu, ToastProvider } from './ui'

const client: QueryClient = new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: 5_000,
      retry: (n, e) => n < 2 && !(e instanceof ApiError && e.status >= 400 && e.status < 500),
    },
  },
})
// An expired session anywhere leads back to the sign-in page.
client.getQueryCache().subscribe((ev) => {
  if (ev.type === 'updated' && ev.action.type === 'error' && (ev.action.error as ApiError).status === 401) {
    void client.invalidateQueries({ queryKey: ['state'] })
  }
})

class ErrorBoundary extends Component<{ children: React.ReactNode }, { error: Error | null }> {
  state = { error: null }
  static getDerivedStateFromError = (error: Error) => ({ error })
  render() {
    return this.state.error ? <LoadError error={this.state.error} retry={() => location.reload()} /> : this.props.children
  }
}

function Root() {
  const state = useAppState()
  if (state.isError && !state.data) return <LoadError error={state.error} retry={state.refetch} />
  if (!state.data) return null
  return state.data.user ? <Main /> : <Login state={state.data} />
}

function Main() {
  const q = useBootstrap()
  const todos = useTodos().data ?? []
  const loc = useLocation()
  const [sheet, setSheet] = useState<OpenSheet | null>(() => {
    const kind = new URLSearchParams(location.search).get('neu') // shortcuts of the installed app
    if (!kind) return null
    history.replaceState(null, '', location.pathname)
    return { type: 'entry', kind: kind === 'eingang' ? 'income' : 'expense' }
  })
  const close = useCallback(() => setSheet(null), [])
  useEffect(() => {
    window.scrollTo(0, 0) // returns a promise in newer browsers
  }, [loc.pathname])

  const app = useMemo<AppValue | null>(() => {
    if (!q.data) return null
    setCurrency(q.data.currency)
    return {
      ...q.data,
      canEdit: q.data.me.role !== 'viewer',
      open: setSheet,
      personName: (id) => q.data.people.find((p) => p.id === id)?.name ?? 'Unbekannt',
    }
  }, [q.data])
  if (q.isError && !app) return <LoadError error={q.error} retry={q.refetch} />
  if (!app) return null

  const due = todos.filter((t) => !t.done && t.due_date && daysUntil(t.due_date) <= 0 && (!t.assigned_to || t.assigned_to === app.me.id)).length
  const add = app.canEdit && (
    <Menu
      className="fab"
      label="Neu anlegen"
      align="end"
      trigger={<><Plus size={24} /><span className="fab-text">Neu</span></>}
      items={[
        { label: 'Ausgang', icon: <ArrowUpRight size={18} />, run: () => setSheet({ type: 'entry', kind: 'expense' }) },
        { label: 'Eingang', icon: <ArrowDownLeft size={18} />, run: () => setSheet({ type: 'entry', kind: 'income' }) },
        'line',
        { label: 'Vertrag', icon: <FileText size={18} />, run: () => setSheet({ type: 'contract' }) },
        { label: 'Topf', icon: <PiggyBank size={18} />, run: () => setSheet({ type: 'pot' }) },
        { label: 'Aufgabe', icon: <ListChecks size={18} />, run: () => setSheet({ type: 'todo' }) },
      ]}
    />
  )
  return (
    <AppContext value={app}>
      <nav className="nav" aria-label="Hauptmenü">
        <NavLink to="/" className={({ isActive }) => (isActive || loc.pathname.startsWith('/monat') ? 'active' : '')} end>
          <ChartNoAxesGantt size={22} /><span>Monat</span>
        </NavLink>
        <NavLink to="/vertraege"><FileText size={22} /><span>Verträge</span></NavLink>
        <NavLink to="/toepfe"><PiggyBank size={22} /><span>Töpfe</span></NavLink>
        <NavLink to="/todos">
          <ListChecks size={22} /><span>Aufgaben</span>
          {due > 0 && <b className="badge" aria-label={`${due} fällig`}>{due}</b>}
        </NavLink>
        <NavLink to="/einstellungen"><Settings size={22} /><span>Mehr</span></NavLink>
        {add}
      </nav>
      <Routes>
        <Route element={<PageWithSheets sheet={sheet} close={close} page={<MonthPage />} />} path="/" />
        <Route element={<PageWithSheets sheet={sheet} close={close} page={<MonthPage />} />} path="/monat/:ym" />
        <Route element={<PageWithSheets sheet={sheet} close={close} page={<ContractsPage />} />} path="/vertraege" />
        <Route element={<PageWithSheets sheet={sheet} close={close} page={<TodosPage />} />} path="/todos" />
        <Route element={<PageWithSheets sheet={sheet} close={close} page={<PotsPage />} />} path="/toepfe" />
        <Route element={<PageWithSheets sheet={sheet} close={close} page={<SettingsPage />} />} path="/einstellungen/:section?" />
        <Route path="*" element={<Navigate to="/" replace />} />
      </Routes>
    </AppContext>
  )
}

/** Sheets render inside the route so that forms know the month on screen. */
function PageWithSheets({ page, sheet: s, close }: { page: React.ReactNode; sheet: OpenSheet | null; close: () => void }) {
  return (
    <>
      <main>{page}</main>
      {s?.type === 'entry' && <EntryForm key={`${s.entry?.id}-${s.copy}`} entry={s.entry} kind={s.kind} copy={s.copy} pot={s.pot} amount={s.amount} onClose={close} />}
      {s?.type === 'pot' && <PotForm pot={s.pot} onClose={close} />}
      {s?.type === 'pot-detail' && <PotDetail id={s.id} onClose={close} />}
      {s?.type === 'contract' && <ContractForm contract={s.contract} from={s.from} kind={s.kind} onClose={close} />}
      {s?.type === 'contract-detail' && <ContractDetail id={s.id} onClose={close} />}
      {s?.type === 'end-contract' && <EndContractForm contract={s.contract} onClose={close} />}
      {s?.type === 'price' && <PriceForm contract={s.contract} price={s.price} onClose={close} />}
      {s?.type === 'todo' && <TodoForm key={s.todo?.id} todo={s.todo} contract={s.contract} onClose={close} />}
    </>
  )
}

if (import.meta.env.PROD && 'serviceWorker' in navigator) void navigator.serviceWorker.register('/sw.js')

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <QueryClientProvider client={client}>
      <ToastProvider>
        <BrowserRouter>
          <ErrorBoundary>
            <Root />
          </ErrorBoundary>
        </BrowserRouter>
      </ToastProvider>
    </QueryClientProvider>
  </StrictMode>,
)

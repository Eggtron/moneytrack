import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'

export type Kind = 'income' | 'expense'
export type Role = 'admin' | 'member' | 'viewer'

export interface User {
  id: number
  username: string
  name: string
  role: Role
  disabled: boolean
  has_password: boolean
  has_sso: boolean
  notify_todos: boolean
  notify_contracts: boolean
  notify_month: boolean
}
export interface Category { id: number; kind: Kind; name: string; icon: string }
export interface Person { id: number; name: string; role: Role; disabled: boolean }
export interface Entry {
  id: number
  kind: Kind
  date: string
  amount: number
  title: string
  note: string
  category_id: number | null
  user_id: number
  private: boolean
  contract_id: number | null
  pot_id?: number | null
  planned?: boolean
}
export interface Part { label: string; amount: number }
export interface Price { valid_from: string; amount: number; parts: Part[] }
export interface Contract {
  id: number
  kind: Kind
  name: string
  provider: string
  customer_no: string
  url: string
  note: string
  amount: number
  interval_months: number
  due_date: string
  category_id: number | null
  user_id: number
  private: boolean
  auto_book: boolean
  start_date: string
  term_months: number
  renewal_months: number
  notice_value: number
  notice_unit: 'day' | 'week' | 'month'
  end_date: string
  /** Items that add up to `amount`; empty if the price is not split. */
  parts: Part[]
  /** Oldest first; the original price has no valid_from. `amount` is the one valid today. */
  prices: Price[]
  cancel_by: string
  last_day: string
  next_due: string
}
export interface Pot {
  id: number
  name: string
  target: number
  start_amount: number
  due_date: string
  category_id: number | null
  user_id: number
  private: boolean
  note: string
  done: boolean
  saved: number
  /** How much of `saved` was put in this month. */
  this_month: number
}
export interface Todo {
  id: number
  title: string
  note: string
  due_date: string
  remind_date: string
  contract_id: number | null
  assigned_to: number | null
  created_by: number
  private: boolean
  done: boolean
}
export interface State { setup: boolean; user: User | null; password_login: boolean; sso: boolean; sso_label: string }
export interface Bootstrap {
  me: User
  people: Person[]
  categories: Category[]
  currency: string
  vapid_key: string
  version: string
  sso: boolean
  sso_label: string
  today: string
}

export class ApiError extends Error {
  constructor(message: string, readonly status: number) {
    super(message)
  }
}

export async function api<T = unknown>(method: string, path: string, body?: unknown): Promise<T> {
  let res: Response
  try {
    res = await fetch('/api' + path, {
      method,
      body: body === undefined ? undefined : body instanceof Blob ? body : JSON.stringify(body),
    })
  } catch {
    throw new ApiError('Keine Verbindung zum Server', 0)
  }
  const data = await res.json().catch(() => null)
  if (!res.ok) throw new ApiError(data?.error ?? `Fehler ${res.status}`, res.status)
  return data
}

const get = <T>(path: string) => () => api<T>('GET', path)

export const useAppState = () => useQuery({ queryKey: ['state'], queryFn: get<State>('/state') })
export const useBootstrap = () => useQuery({ queryKey: ['bootstrap'], queryFn: get<Bootstrap>('/bootstrap') })
export const useMonth = (month: string) =>
  useQuery({ queryKey: ['month', month], queryFn: get<{ month: string; entries: Entry[] }>('/months/' + month) })
export const useContracts = () => useQuery({ queryKey: ['contracts'], queryFn: get<Contract[]>('/contracts') })
export const usePots = () => useQuery({ queryKey: ['pots'], queryFn: get<Pot[]>('/pots') })
export const usePotEntries = (id: number) => useQuery({ queryKey: ['pots', id], queryFn: get<Entry[]>(`/pots/${id}/entries`) })
export const useTodos = () => useQuery({ queryKey: ['todos'], queryFn: get<Todo[]>('/todos') })
export const useAdmin = <T>(path: string) => useQuery({ queryKey: ['admin', path], queryFn: get<T>('/admin' + path) })

/** Runs a change and refreshes everything on screen afterwards. */
export function useAction<A = void, R = unknown>(fn: (arg: A) => Promise<R>) {
  const qc = useQueryClient()
  return useMutation({ mutationFn: fn, onSuccess: () => qc.invalidateQueries() })
}

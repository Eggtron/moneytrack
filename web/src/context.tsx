import { createContext, useContext } from 'react'
import type { Bootstrap, Contract, Entry, Kind, Pot, Price, Todo } from './api'

/** The forms that can be opened from anywhere. */
export type OpenSheet =
  | { type: 'entry'; entry?: Entry; kind?: Kind; copy?: boolean; pot?: Pot; amount?: number }
  | { type: 'contract'; contract?: Contract; from?: Entry; kind?: Kind }
  | { type: 'contract-detail'; id: number }
  | { type: 'end-contract'; contract: Contract }
  | { type: 'price'; contract: Contract; price?: Price }
  | { type: 'pot'; pot?: Pot }
  | { type: 'pot-detail'; id: number }
  | { type: 'todo'; todo?: Todo; contract?: Contract }

export interface App extends Bootstrap {
  canEdit: boolean
  open: (s: OpenSheet) => void
  personName: (id: number) => string
}

export const AppContext = createContext<App>(null!)
export const useApp = () => useContext(AppContext)

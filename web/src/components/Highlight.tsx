import { createContext, useContext, useMemo, useState, type ReactNode } from 'react'
import type { Highlight } from '../api/types'

interface HighlightState {
  highlights: Highlight[]
  setHighlights: (h: Highlight[]) => void
  /** role of a node id, if highlighted by the agent */
  roleOf: (id: string) => 'source' | 'affected' | undefined
}

const Ctx = createContext<HighlightState>({ highlights: [], setHighlights: () => undefined, roleOf: () => undefined })

/** Shared between the agent panel (highlight_nodes) and the map views. */
export function HighlightProvider({ children }: { children: ReactNode }) {
  const [highlights, setHighlights] = useState<Highlight[]>([])
  const value = useMemo<HighlightState>(() => {
    const roles = new Map<string, 'source' | 'affected'>()
    for (const h of highlights) for (const id of h.ids) if (!roles.has(id) || h.role === 'source') roles.set(id, h.role)
    return { highlights, setHighlights, roleOf: (id) => roles.get(id) }
  }, [highlights])
  return <Ctx.Provider value={value}>{children}</Ctx.Provider>
}

export const useHighlights = () => useContext(Ctx)

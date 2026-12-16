import { useCallback, useEffect, useSyncExternalStore } from 'react'
import type { AgentStep, Citation, Highlight, MentionRef } from '../../api/types'

export interface Turn {
  id: number
  question: string
  mentions: MentionRef[]
  steps: AgentStep[]
  text: string
  status: 'streaming' | 'done' | 'error' | 'cancelled'
  citations?: Citation[]
  verified?: boolean
  cached?: boolean
  highlights: Highlight[]
  error?: string
}

/** One conversation per workspace; it outlives the views (tabs) that show it. */
export interface Session {
  turns: Turn[]
  input: string
  mentions: MentionRef[]
  provider: string
}

const EMPTY: Session = { turns: [], input: '', mentions: [], provider: '' }
const sessions = new Map<string, Session>()
const listeners = new Set<() => void>()
const emit = () => listeners.forEach((l) => l())
const subscribe = (l: () => void) => { listeners.add(l); return () => { listeners.delete(l) } }

/** In-flight request per workspace: switching tabs does not cancel it. */
export const controllers = new Map<string, AbortController>()
let seq = 0
export const nextTurnId = () => ++seq

export type SessionPatch = Partial<Session> | ((s: Session) => Partial<Session>)

export function patchSession(ws: string, p: SessionPatch) {
  const cur = sessions.get(ws) ?? EMPTY
  sessions.set(ws, { ...cur, ...(typeof p === 'function' ? p(cur) : p) })
  emit()
}

export function useAgentSession(ws: string): [Session, (p: SessionPatch) => void] {
  const s = useSyncExternalStore(subscribe, () => sessions.get(ws) ?? EMPTY)
  const set = useCallback((p: SessionPatch) => patchSession(ws, p), [ws])
  return [s, set]
}

/** Whether any workspace has an answer streaming (the collapsed tab shows it). */
export function useAgentBusy(ws: string) {
  return useSyncExternalStore(subscribe, () => (sessions.get(ws) ?? EMPTY).turns.some((t) => t.status === 'streaming'))
}

// ---- dock open/closed, shared by every view and remembered ----

const DOCK_KEY = 'ra:agentDock'
// First visit: open on wide screens; on narrow ones it would cover the view.
let dockOpen = (() => {
  try {
    const v = localStorage.getItem(DOCK_KEY)
    if (v) return v !== 'closed'
  } catch { /* private mode */ }
  return typeof window === 'undefined' || window.innerWidth > 1100
})()
const dockListeners = new Set<() => void>()

export function setDockOpen(open: boolean) {
  dockOpen = open
  try { localStorage.setItem(DOCK_KEY, open ? 'open' : 'closed') } catch { /* private mode */ }
  dockListeners.forEach((l) => l())
}

export function useAgentDock(): [boolean, (open: boolean) => void] {
  const open = useSyncExternalStore((l) => { dockListeners.add(l); return () => { dockListeners.delete(l) } }, () => dockOpen)
  return [open, setDockOpen]
}

/** ⌘J / Ctrl+J shows or hides the agent from any view. */
export function useDockShortcut() {
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && !e.altKey && !e.shiftKey && e.key.toLowerCase() === 'j') {
        e.preventDefault()
        setDockOpen(!dockOpen)
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [])
}

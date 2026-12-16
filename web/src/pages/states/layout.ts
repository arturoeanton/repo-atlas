// Deterministic grid layout for a state machine, following mock/State.dc.html:
// the main lifecycle (longest dominant path from the initial state) runs left→right on the first row,
// every other state sits below the column of its right-most predecessor, edges are orthogonal.
import type { StateMachine, Transition } from '../../api/types'
import { monoWidth } from '../sequence/ui'

export const STATE_W = 176
export const STATE_H = 64
const MIN_GAP = 96
const ROW_GAP = 116
const LEFT = 64 // room for the initial dot + arrow
const LANE = 22
const LABEL_H = 18

export interface Pt { x: number; y: number }
export interface LaidState { name: string; col: number; row: number; x: number; y: number }
export interface LaidEdge {
  index: number
  points: Pt[]
  /** label box (top-left) */
  label: { x: number; y: number; w: number; align: 'center' | 'left' | 'right' }
}
export interface MachineLayout { states: Record<string, LaidState>; edges: LaidEdge[]; initial?: { x: number; y: number }; width: number; height: number }

/** Label shown on a transition arrow: the trigger as a method call, e.g. "issue()". */
export function triggerLabel(trigger?: string): string {
  if (!trigger) return '—'
  return /\(.*\)$/.test(trigger) ? trigger : `${trigger}()`
}

const labelW = (t: Transition) => monoWidth(triggerLabel(t.trigger)) + 14 + (t.ai ? 18 : 0)

/** Longest simple path from `start` over dominant transitions (prefers ending in a final state). */
function mainPath(m: StateMachine, start: string): string[] {
  const order = new Map((m.states ?? []).map((s, i) => [s.name, i]))
  const final = new Set((m.states ?? []).filter((s) => s.final).map((s) => s.name))
  const out = new Map<string, string[]>()
  for (const t of m.transitions ?? []) {
    if (!t.dominant || t.from === t.to) continue
    out.set(t.from, [...(out.get(t.from) ?? []), t.to])
  }
  for (const v of out.values()) v.sort((a, b) => (order.get(a) ?? 0) - (order.get(b) ?? 0))
  let best: string[] = [start]
  const score = (p: string[]) => p.length * 2 + (final.has(p[p.length - 1]) ? 1 : 0)
  let budget = 20000
  const dfs = (path: string[], seen: Set<string>) => {
    if (--budget < 0) return
    if (score(path) > score(best)) best = path.slice()
    for (const n of out.get(path[path.length - 1]) ?? []) {
      if (seen.has(n)) continue
      seen.add(n); path.push(n)
      dfs(path, seen)
      path.pop(); seen.delete(n)
    }
  }
  dfs([start], new Set([start]))
  return best
}

/** Origin of a transition whose code does not check the previous state. */
export const ANY_STATE = '*'
export const stateLabel = (name: string) => (name === ANY_STATE ? 'cualquier estado' : name)

export function layoutMachine(m: StateMachine): MachineLayout {
  // «*» is drawn as a pseudo-state so unguarded writes are visible as such.
  const states = [...(m.states ?? []), ...((m.transitions ?? []).some((t) => t.from === ANY_STATE) ? [{ name: ANY_STATE, tested: true }] : [])]
  const names = new Set(states.map((s) => s.name))
  const transitions = (m.transitions ?? []).filter((t) => names.has(t.from) && names.has(t.to))
  const initial = states.find((s) => s.initial) ?? states.find((s) => s.name !== ANY_STATE)
  const pos = new Map<string, { col: number; row: number }>()
  const used = new Set<string>()
  const put = (name: string, col: number, row: number) => { pos.set(name, { col, row }); used.add(`${col}:${row}`) }

  if (initial) mainPath(m, initial.name).forEach((n, i) => put(n, i, 0))
  // Place the rest below the right-most placed predecessor (or left-most successor).
  let pending = states.filter((s) => !pos.has(s.name)).map((s) => s.name)
  while (pending.length) {
    let progressed = false
    for (const n of pending) {
      const preds = transitions.filter((t) => t.to === n && pos.has(t.from)).map((t) => pos.get(t.from)!.col)
      const succs = transitions.filter((t) => t.from === n && pos.has(t.to)).map((t) => pos.get(t.to)!.col)
      if (!preds.length && !succs.length) continue
      const col = preds.length ? Math.max(...preds) : Math.min(...succs)
      let row = 1
      while (used.has(`${col}:${row}`)) row++
      put(n, col, row)
      progressed = true
    }
    pending = pending.filter((n) => !pos.has(n))
    if (!progressed && pending.length) {
      // Disconnected state: next free column of the first row below.
      const n = pending.shift()!
      let col = 0
      while (used.has(`${col}:1`)) col++
      put(n, col, 1)
    }
  }

  const cols = Math.max(1, ...[...pos.values()].map((p) => p.col + 1))
  const rows = Math.max(1, ...[...pos.values()].map((p) => p.row + 1))
  const at = (n: string) => pos.get(n)!

  // Column gap wide enough for the labels of adjacent forward transitions on the same row.
  const gap = Math.max(MIN_GAP, ...transitions.filter((t) => at(t.from).row === at(t.to).row && at(t.to).col - at(t.from).col === 1).map((t) => labelW(t) + 24))

  // Same-row non-adjacent / backward transitions are U-routed in lanes above (row 0) or below (other rows).
  const isU = (t: Transition) => t.from !== t.to && at(t.from).row === at(t.to).row && at(t.to).col - at(t.from).col !== 1
  const lanes = new Map<Transition, number>()
  const laneCount = new Map<number, number>()
  for (const t of transitions.filter(isU).sort((a, b) => Math.abs(at(a.to).col - at(a.from).col) - Math.abs(at(b.to).col - at(b.from).col))) {
    const r = at(t.from).row
    const k = laneCount.get(r) ?? 0
    lanes.set(t, k)
    laneCount.set(r, k + 1)
  }
  const selfLoops = transitions.some((t) => t.from === t.to)
  const topLanes = Math.max(laneCount.get(0) ?? 0, selfLoops ? 1 : 0)
  const top = 32 + topLanes * LANE + (topLanes ? 12 : 0)
  // Rows below the first keep their U-lanes underneath, so push the following rows down.
  const rowTop = (r: number) => {
    let y = top + r * (STATE_H + ROW_GAP)
    for (let i = 1; i < r; i++) y += (laneCount.get(i) ?? 0) * LANE
    return y
  }
  const colX = (c: number) => LEFT + c * (STATE_W + gap)

  const laid: Record<string, LaidState> = {}
  for (const [name, p] of pos) laid[name] = { name, col: p.col, row: p.row, x: colX(p.col), y: rowTop(p.row) }
  const box = (n: string) => {
    const s = laid[n]
    return { l: s.x, r: s.x + STATE_W, t: s.y, b: s.y + STATE_H, cx: s.x + STATE_W / 2, cy: s.y + STATE_H / 2 }
  }
  const has = (from: string, to: string) => transitions.some((t) => t.from === from && t.to === to)

  const edges: LaidEdge[] = []
  ;(m.transitions ?? []).forEach((t, index) => {
    if (!names.has(t.from) || !names.has(t.to)) return
    const a = box(t.from)
    const b = box(t.to)
    const pa = at(t.from)
    const pb = at(t.to)
    const w = labelW(t)
    if (t.from === t.to) {
      const x1 = a.cx + 24
      const x2 = a.cx + 64
      const y = a.t - LANE
      edges.push({ index, points: [{ x: x1, y: a.t }, { x: x1, y }, { x: x2, y }, { x: x2, y: a.t }], label: { x: (x1 + x2) / 2 - w / 2, y: y - LABEL_H - 2, w, align: 'center' } })
    } else if (pa.row === pb.row && pb.col - pa.col === 1) {
      edges.push({ index, points: [{ x: a.r, y: a.cy }, { x: b.l, y: b.cy }], label: { x: (a.r + b.l) / 2 - w / 2, y: a.cy - LABEL_H - 6, w, align: 'center' } })
    } else if (pa.row === pb.row) {
      const k = lanes.get(t) ?? 0
      const above = pa.row === 0
      const dir = pb.col > pa.col ? 1 : -1
      const off = 28 + k * 14
      const x1 = a.cx + dir * off
      const x2 = b.cx - dir * off
      const y = above ? a.t - (k + 1) * LANE : a.b + (k + 1) * LANE
      edges.push({ index, points: [{ x: x1, y: above ? a.t : a.b }, { x: x1, y }, { x: x2, y }, { x: x2, y: above ? b.t : b.b }], label: { x: (x1 + x2) / 2 - w / 2, y: y - LABEL_H / 2, w, align: 'center' } })
    } else if (pa.col === pb.col) {
      const both = has(t.to, t.from)
      const down = pb.row > pa.row
      const x = a.cx + (both ? (down ? 20 : -20) : 0)
      const y1 = down ? a.b : a.t
      const y2 = down ? b.t : b.b
      const left = both && !down
      edges.push({ index, points: [{ x, y: y1 }, { x, y: y2 }], label: { x: left ? x - 10 - w : x + 10, y: (y1 + y2) / 2 - LABEL_H / 2, w, align: left ? 'right' : 'left' } })
    } else if (pb.row > pa.row) {
      // Down from the source, then sideways into the target.
      const x = a.cx + 20
      const y = b.cy - 10
      const xe = pb.col > pa.col ? b.l : b.r
      edges.push({ index, points: [{ x, y: a.b }, { x, y }, { x: xe, y }], label: { x: x + 10, y: (a.b + y) / 2 - LABEL_H / 2, w, align: 'left' } })
    } else {
      // Sideways out of the source, then up into the target (mock: Rechazada → Borrador).
      const x = b.cx - 20
      const y = a.cy + 10
      const xs = pb.col < pa.col ? a.l : a.r
      edges.push({ index, points: [{ x: xs, y }, { x, y }, { x, y: b.b }], label: { x: x - 10 - w, y: (b.b + y) / 2 - LABEL_H / 2, w, align: 'right' } })
    }
  })

  const bottomLanes = Math.max(0, ...[...laneCount.entries()].filter(([r]) => r === rows - 1 && r > 0).map(([, n]) => n))
  const width = colX(cols - 1) + STATE_W + 24 + (selfLoops ? 24 : 0)
  const height = rowTop(rows - 1) + STATE_H + bottomLanes * LANE + 40
  const init = initial && laid[initial.name]
  return { states: laid, edges, initial: init ? { x: 16, y: init.y + STATE_H / 2 - 8 } : undefined, width, height }
}

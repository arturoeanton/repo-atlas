import type { ClassBox, ClassMember, ClassRelation, ClassView } from '../../api/types'
import { layeredLayout, type Box, type Route } from '../../components/graph/layout'

export const CLASS_W = 280
export const GHOST_W = 200
export const GHOST_H = 58
export const HEAD_H = 54
export const ROW_H = 20
export const SEC_PAD = 6
export const MAX_ROWS = 8
const GAP = 40

/** Members drawn in a box: at most MAX_ROWS, public ones first, then in declared order. */
export function shownMembers(ms: ClassMember[], more = 0): { shown: ClassMember[]; hidden: number } {
  if (ms.length <= MAX_ROWS) return { shown: ms, hidden: more }
  const pub = ms.filter((m) => m.vis === '+' || !m.vis)
  const pick = new Set((pub.length >= MAX_ROWS ? pub : [...pub, ...ms.filter((m) => !pub.includes(m))]).slice(0, MAX_ROWS))
  return { shown: ms.filter((m) => pick.has(m)), hidden: ms.length - pick.size + more }
}

const rows = (n: number, hidden: number) => Math.max(1, n + (hidden ? 1 : 0))

/** Height of a class box: header, fields (or enum values) and methods compartments. */
export function classHeight(c: ClassBox): number {
  if (c.kind === 'enum') {
    const vals = c.values ?? []
    const n = Math.min(vals.length, MAX_ROWS) + (vals.length > MAX_ROWS ? 1 : 0)
    const m = shownMembers(c.methods, c.more_methods)
    return HEAD_H + Math.max(1, n) * ROW_H + SEC_PAD * 2 + (c.methods.length ? rows(m.shown.length, m.hidden) * ROW_H + SEC_PAD * 2 : 0)
  }
  const f = shownMembers(c.fields, c.more_fields)
  const m = shownMembers(c.methods, c.more_methods)
  const fieldRows = c.kind === 'interface' && !c.fields.length ? 0 : rows(f.shown.length, f.hidden)
  return HEAD_H + (fieldRows ? fieldRows * ROW_H + SEC_PAD * 2 : 0) + rows(m.shown.length, m.hidden) * ROW_H + SEC_PAD * 2
}

/**
 * Edges for the layout always go from the dependent type to the one it depends on
 * (subclass → superclass, owner → part): ELK places dependencies above.
 * Composition is drawn part → owner so the diamond (marker end) sits on the owner.
 */
export const drawnReversed = (r: ClassRelation) => r.kind === 'composition' || r.kind === 'embeds'

export const relLabel = (r: ClassRelation) =>
  r.kind === 'embeds' ? '«embebe»' : [r.label, r.mult].filter(Boolean).join(' ') || undefined

export interface ClassLayout { boxes: Map<string, Box>; routes: Map<string, Route> }

/** ELK layered layout of the package's types and their related types; isolated ones go in a grid below. */
export async function layoutClasses(v: ClassView): Promise<ClassLayout> {
  const size = new Map<string, { w: number; h: number }>()
  for (const c of v.classes) size.set(c.id, { w: CLASS_W, h: classHeight(c) })
  for (const g of v.ghosts) size.set(g.id, { w: GHOST_W, h: GHOST_H })
  const ids = [...size.keys()]
  const l = await layeredLayout(
    ids.map((id) => ({ id, ...size.get(id)! })),
    v.relations.filter((r) => size.has(r.from) && size.has(r.to)).map((r) => ({ id: r.id, from: r.from, to: r.to, label: relLabel(r), mono: true, reverse: drawnReversed(r) })),
    // UML convention: supertypes (and what a type depends on) above it; inheritance edges share a trunk.
    { layerGap: 72, nodeGap: 32, direction: 'UP', mergeEdges: true },
  )
  const placed = [...l.boxes.values()]
  const x1 = placed.length ? Math.max(...placed.map((b) => b.x + b.w)) : CLASS_W * 3 + GAP * 2 + 24
  let y = placed.length ? Math.max(...placed.map((b) => b.y + b.h)) + GAP : 24
  const rest = ids.filter((id) => !l.boxes.has(id))
  const perRow = Math.max(3, Math.floor((x1 - 24 + GAP) / (CLASS_W + GAP)))
  for (let i = 0; i < rest.length; i += perRow) {
    const row = rest.slice(i, i + perRow)
    const h = Math.max(...row.map((id) => size.get(id)!.h))
    row.forEach((id, j) => l.boxes.set(id, { x: 24 + j * (CLASS_W + GAP), y, ...size.get(id)! }))
    y += h + GAP
  }
  return l
}

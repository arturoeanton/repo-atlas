import type { DataModel, DbColumn, DbTable } from '../../api/types'
import { layeredLayout, type Box, type Route } from '../../components/graph/layout'

export const TABLE_W = 264
export const HEAD_H = 52
export const ROW_H = 24
export const MAX_COLS = 8
const PAD = 8
const GAP = 40
const BAND_PAD = 20
const BAND_LABEL_H = 56
const BAND_GAP = 24

/**
 * Columns drawn in the node: keys and sensitive columns first (so they are never hidden),
 * then the rest, keeping the declared order; at most MAX_COLS. keysOnly draws only the
 * keys and sensitive columns (compact view for big diagrams).
 */
export function visibleColumns(t: DbTable, keysOnly = false): { shown: DbColumn[]; hidden: number } {
  const cols = t.columns
  const important = (c: DbColumn) => c.pk || !!c.fk || !!c.sensitive
  if (keysOnly) {
    const shown = cols.filter(important).slice(0, MAX_COLS)
    return { shown, hidden: cols.length - shown.length }
  }
  if (cols.length <= MAX_COLS) return { shown: cols, hidden: 0 }
  const pick = new Set<DbColumn>(cols.filter(important).slice(0, MAX_COLS))
  for (const c of cols) { if (pick.size >= MAX_COLS) break; pick.add(c) }
  return { shown: cols.filter((c) => pick.has(c)), hidden: cols.length - pick.size }
}

export function tableHeight(t: DbTable, keysOnly = false): number {
  const { shown, hidden } = visibleColumns(t, keysOnly)
  const rows = Math.max(1, shown.length + (hidden ? 1 : 0))
  return HEAD_H + rows * ROW_H + PAD
}

export interface ERBand { id: string; label: string; detail: string; box: Box; labelAt: { x: number; y: number }; labelW: number }
export interface ERLayout { boxes: Map<string, Box>; routes: Map<string, Route>; bands: ERBand[] }

const shift = (b: Box, dx: number, dy: number): Box => ({ ...b, x: b.x + dx, y: b.y + dy })

/**
 * ER layout: one ELK layered (left → right) drawing per database, stacked vertically in
 * background bands when there is more than one database. Referencing tables go left of the
 * tables they point to; tables without relations go in a grid under the connected ones.
 */
export async function layoutER(d: DataModel, tableIds?: Set<string>, opts: { keysOnly?: boolean } = {}): Promise<ERLayout> {
  const height = (t: DbTable) => tableHeight(t, opts.keysOnly)
  const tables = d.tables.filter((t) => !tableIds || tableIds.has(t.id))
  const groups = new Map<string, DbTable[]>()
  for (const t of tables) groups.set(t.db || '', [...(groups.get(t.db || '') ?? []), t])
  const multi = groups.size > 1
  const boxes = new Map<string, Box>()
  const routes = new Map<string, Route>()
  const bands: ERBand[] = []

  const parts: { db: string; boxes: Map<string, Box>; routes: Map<string, Route>; w: number; h: number }[] = []
  for (const [db, ts] of groups) {
    const ids = new Set(ts.map((t) => t.id))
    const rels = d.relations.filter((r) => ids.has(r.from) && ids.has(r.to) && r.from !== r.to)
    const l = await layeredLayout(
      ts.map((t) => ({ id: t.id, w: TABLE_W, h: height(t) })),
      rels.map((r) => ({ id: r.id, from: r.from, to: r.to, label: r.cardinality, mono: true })),
      { layerGap: 96, nodeGap: GAP },
    )
    const placed = [...l.boxes.values()]
    let x1 = placed.length ? Math.max(...placed.map((b) => b.x + b.w)) : 0
    let y = placed.length ? Math.max(...placed.map((b) => b.y + b.h)) + GAP : 24
    // Isolated tables: grid below, as wide as the connected drawing (at least 3 columns).
    const rest = ts.filter((t) => !l.boxes.has(t.id))
    const perRow = Math.max(3, Math.floor((x1 - 24 + GAP) / (TABLE_W + GAP)))
    for (let i = 0; i < rest.length; i += perRow) {
      const row = rest.slice(i, i + perRow)
      const h = Math.max(...row.map(height))
      row.forEach((t, j) => l.boxes.set(t.id, { x: 24 + j * (TABLE_W + GAP), y, w: TABLE_W, h: height(t) }))
      y += h + GAP
    }
    const all = [...l.boxes.values()]
    x1 = Math.max(...all.map((b) => b.x + b.w))
    const y1 = Math.max(...all.map((b) => b.y + b.h))
    const x0 = Math.min(...all.map((b) => b.x))
    const y0 = Math.min(...all.map((b) => b.y))
    // Normalize to (0,0).
    const nb = new Map([...l.boxes].map(([k, b]) => [k, shift(b, -x0, -y0)]))
    const nr = new Map([...l.routes].map(([k, r]) => [k, { points: r.points.map((p) => ({ x: p.x - x0, y: p.y - y0 })), label: r.label && shift(r.label, -x0, -y0) }]))
    parts.push({ db, boxes: nb, routes: nr, w: x1 - x0, h: y1 - y0 })
  }

  const bandW = Math.max(0, ...parts.map((p) => p.w)) + 2 * BAND_PAD
  let y = 16
  for (const p of parts) {
    const dx = multi ? 16 + BAND_PAD : 24
    const dy = multi ? y + BAND_LABEL_H : 24
    for (const [k, b] of p.boxes) boxes.set(k, shift(b, dx, dy))
    for (const [k, r] of p.routes) routes.set(k, { points: r.points.map((pt) => ({ x: pt.x + dx, y: pt.y + dy })), label: r.label && shift(r.label, dx, dy) })
    if (multi) {
      const info = d.databases.find((x) => x.id === p.db)
      const n = d.tables.filter((t) => (t.db || '') === p.db).length
      const shown = p.boxes.size
      const h = BAND_LABEL_H + p.h + BAND_PAD
      bands.push({
        id: p.db || 'none', label: info?.label || p.db || 'Base de datos sin identificar',
        detail: [shown < n ? `${shown} de ${n} tablas` : `${n} ${n === 1 ? 'tabla' : 'tablas'}`, ...(info?.repos ?? [])].join(' · '),
        box: { x: 16, y, w: bandW, h }, labelAt: { x: 16 + BAND_PAD, y: y + 10 }, labelW: bandW - 2 * BAND_PAD,
      })
      y += h + BAND_GAP
    }
  }
  return { boxes, routes, bands }
}

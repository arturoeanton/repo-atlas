import type { DataModel, DbTable } from '../../api/types'

/** Above this many tables in view the ER starts with the most important ones only. */
export const LARGE_MODEL = 60
/** How many tables the limited first view shows. */
export const TOP_TABLES = 40

/** Importance of each table: relations weigh most, then sensitive points and queries. */
export function importance(d: DataModel): Map<string, number> {
  const score = new Map(d.tables.map((t) => [t.id, 0]))
  const add = (id: string | undefined, n: number) => { if (id && score.has(id)) score.set(id, score.get(id)! + n) }
  for (const r of d.relations) { if (r.from !== r.to) { add(r.from, 3); add(r.to, 3) } }
  for (const s of d.sensitive) add(s.table_id, 2)
  for (const q of d.queries) for (const id of q.table_ids) add(id, 1)
  return score
}

/** Table ids directly related to id (1 hop), id included. */
export function neighborhood(d: DataModel, id: string): Set<string> {
  const s = new Set([id])
  for (const r of d.relations) { if (r.from === id) s.add(r.to); if (r.to === id) s.add(r.from) }
  return s
}

/** Case-insensitive match on table name, entity or any column name. */
export function matchesTable(t: DbTable, q: string): boolean {
  if (!q) return true
  return t.name.toLowerCase().includes(q) || t.entity.toLowerCase().includes(q) || t.columns.some((c) => c.name.toLowerCase().includes(q))
}

export interface ERScope {
  /** tables to draw; undefined = all */
  ids?: Set<string>
  /** stable key of ids, to memoize the layout */
  key: string
  mode: 'all' | 'search' | 'focus'
  /** tables the current filters let through (before the size limit) */
  candidates: number
  /** search matches, most important first */
  matches: DbTable[]
  limited: boolean
}

/**
 * Which tables the ER draws. Focus (table + 1 hop) wins over everything; otherwise the
 * database filter and the search apply, and big sets are cut to the TOP_TABLES most
 * important ones (plus the selected table) unless showAll.
 */
export function scopeTables(d: DataModel, o: { db: string; query: string; focusId?: string; showAll: boolean; selected?: string; rank: Map<string, number> }): ERScope {
  const done = (ts: DbTable[], mode: ERScope['mode'], candidates: number, matches: DbTable[], limited: boolean): ERScope => {
    const all = ts.length === d.tables.length
    const ids = all ? undefined : new Set(ts.map((t) => t.id))
    return { ids, key: ids ? [...ids].sort().join('\n') : '*', mode, candidates, matches, limited }
  }
  if (o.focusId) {
    const n = neighborhood(d, o.focusId)
    const ts = d.tables.filter((t) => n.has(t.id))
    return done(ts, 'focus', ts.length, [], false)
  }
  const byRank = (a: DbTable, b: DbTable) => (o.rank.get(b.id) ?? 0) - (o.rank.get(a.id) ?? 0)
  let ts = o.db ? d.tables.filter((t) => t.db === o.db) : d.tables
  const matches = o.query ? ts.filter((t) => matchesTable(t, o.query)).sort(byRank) : []
  if (o.query) ts = ts.filter((t) => matchesTable(t, o.query))
  const candidates = ts.length
  const limited = !o.showAll && candidates > LARGE_MODEL
  if (limited) {
    const keep = new Set([...ts].sort(byRank).slice(0, TOP_TABLES).map((t) => t.id))
    if (o.selected && ts.some((t) => t.id === o.selected)) keep.add(o.selected)
    ts = ts.filter((t) => keep.has(t.id))
  }
  return done(ts, o.query ? 'search' : 'all', candidates, matches, limited)
}

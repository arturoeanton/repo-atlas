import { memo, useCallback, useEffect, useMemo, useState, type KeyboardEvent } from 'react'
import { MarkerType, Position, type Edge, type Node, type NodeProps } from '@xyflow/react'
import type { DataModel, DbTable } from '../../api/types'
import { useHighlights } from '../../components/Highlight'
import { EDGE_COLORS, GraphCanvas, makeEdge, NodeHandles, type BandData, type BandLabelData } from '../../components/graph/GraphCanvas'
import { HighlightLegend, LineLegend } from '../../components/graph/parts'
import { layoutER, TABLE_W, tableHeight, visibleColumns, type ERLayout } from './layoutER'
import { importance, LARGE_MODEL, scopeTables, TOP_TABLES } from './scope'
import { AI_COLOR, aiPillText, aiPillTitle, kindOf, REL_KIND, REL_LOOK, SENSITIVE, sensitiveOf } from './labels'

interface TableData extends Record<string, unknown> {
  table: DbTable; dbLabel: string; h: number; keysOnly: boolean
  selected: boolean; related: boolean; role?: 'source' | 'affected'; dimmed: boolean
}
type TableNode = Node<TableData, 'table'>

/** ER table: name, entity, database and the key / sensitive columns. */
const TableNodeView = memo(function TableNodeView({ data }: NodeProps<TableNode>) {
  const t = data.table
  const { shown, hidden } = visibleColumns(t, data.keysOnly)
  const cls = ['er-node', data.role === 'affected' ? 'is-affected' : (data.role === 'source' || data.selected) && 'is-selected',
    data.related && !data.selected && !data.role && 'is-related', data.dimmed && 'is-dimmed', t.ai && 'is-ai'].filter(Boolean).join(' ')
  return (
    <div className={cls} style={{ width: TABLE_W, height: data.h }}>
      <NodeHandles />
      <div className="er-head">
        <div className="er-head-text">
          <b className="mono">{t.name}</b>
          <span>{t.entity || '—'}</span>
        </div>
        {kindOf(t) && <span className="er-kind">{kindOf(t)!.tag}</span>}
        {t.ai && <span className="er-ai" title="Tabla agregada por la IA (verificada contra el código)">IA</span>}
        {data.dbLabel && <span className="er-db">{data.dbLabel}</span>}
      </div>
      <ul className="er-cols">
        {shown.map((c) => {
          const s = sensitiveOf(c)
          return (
            <li key={c.name}>
              <span className={`er-key${c.pk ? ' is-pk' : c.fk ? ' is-fk' : ''}`}>{c.pk ? 'PK' : c.fk ? 'FK' : ''}</span>
              <span className="er-col-name mono">{c.name}</span>
              <span className="er-col-type mono">{c.type}</span>
              {c.ai && !t.ai && <span className="er-ai" title="Columna agregada por la IA (verificada contra el código)">IA</span>}
              {s && <span className="er-sens" style={{ color: s.color, background: s.bg }} title={s.long}><i aria-hidden="true" style={{ background: s.color }} />{s.label}</span>}
            </li>
          )
        })}
        {!t.columns.length && <li className="er-more">{kindOf(t) ? 'Campos no declarados' : 'Columnas no declaradas'}</li>}
        {hidden > 0 && <li className="er-more">+{hidden} {hidden === 1 ? 'columna' : 'columnas'}</li>}
      </ul>
    </div>
  )
})
const extraNodeTypes = { table: TableNodeView }

function tableAria(t: DbTable, dbLabel: string): string {
  const sens = t.columns.filter((c) => c.sensitive).length
  return [`${kindOf(t)?.noun ?? 'Tabla'} ${t.name}`, t.entity && `entidad ${t.entity}`, dbLabel, `${t.columns.length} columnas`, sens && `${sens} sensibles`, t.ai && 'agregada por IA'].filter(Boolean).join(', ')
}

/** value, updated after ms without changes */
function useDebounced<T>(value: T, ms: number): T {
  const [v, setV] = useState(value)
  useEffect(() => {
    const t = setTimeout(() => setV(value), ms)
    return () => clearTimeout(t)
  }, [value, ms])
  return v
}

export function ERDiagram({ d, selected, onSelect }: { d: DataModel; selected?: string; onSelect: (id: string) => void }) {
  const { highlights, roleOf, setHighlights } = useHighlights()
  const big = d.tables.length > LARGE_MODEL
  const [db, setDb] = useState<string>('')
  const [text, setText] = useState('')
  const query = useDebounced(text.trim().toLowerCase(), 200)
  const [focus, setFocus] = useState(false)
  const [showAll, setShowAll] = useState(false)
  const [keysOnly, setKeysOnly] = useState(big)
  const [layout, setLayout] = useState<(ERLayout & { rev: number }) | null>(null)
  const [err, setErr] = useState('')
  const dbs = useMemo(() => [...new Set(d.tables.map((t) => t.db))], [d])
  const byId = useMemo(() => new Map(d.tables.map((t) => [t.id, t])), [d])
  const rank = useMemo(() => importance(d), [d])
  const focusId = focus && selected && byId.has(selected) ? selected : undefined
  const scope = useMemo(() => scopeTables(d, { db, query, focusId, showAll, selected, rank }), [d, db, query, focusId, showAll, selected, rank])
  // Layout only when the drawn set (or the column mode) really changes.
  const key = scope.key
  const visible = useMemo(() => (key === '*' ? undefined : new Set(key ? key.split('\n') : [])), [key])
  useEffect(() => {
    let alive = true
    // The previous drawing stays until the new one is ready (no flash while exploring).
    layoutER(d, visible, { keysOnly }).then((l) => alive && setLayout((p) => ({ ...l, rev: (p?.rev ?? 0) + 1 }))).catch((e: Error) => alive && setErr(e.message))
    return () => { alive = false }
  }, [d, visible, keysOnly])

  const dbLabel = useCallback((id: string) => d.databases.find((x) => x.id === id)?.label ?? '', [d])
  const onSearchKey = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'Escape') setText('')
    if (e.key !== 'Enter') return
    // Enter: the best match and its neighbors.
    const q = text.trim().toLowerCase()
    const first = q === query ? scope.matches[0] : scopeTables(d, { db, query: q, showAll, rank }).matches[0]
    if (first) { onSelect(first.id); setFocus(true) }
  }
  const selName = selected ? byId.get(selected)?.name : undefined
  const hlIds = useMemo(() => new Set(highlights.flatMap((h) => h.ids).filter((id) => byId.has(id))), [highlights, byId])
  const hasHL = hlIds.size > 0
  const related = useMemo(() => {
    const s = new Set<string>()
    for (const r of d.relations) { if (r.from === selected) s.add(r.to); if (r.to === selected) s.add(r.from) }
    return s
  }, [d, selected])

  const nodes = useMemo<Node[]>(() => {
    if (!layout) return []
    const out: Node[] = []
    for (const b of layout.bands) {
      out.push({ id: `band:${b.id}`, type: 'band', position: { x: b.box.x, y: b.box.y }, data: { w: b.box.w, h: b.box.h } satisfies BandData, width: b.box.w, height: b.box.h, selectable: false, focusable: false, zIndex: -1, ariaRole: 'presentation' })
      out.push({ id: `label:${b.id}`, type: 'bandLabel', position: b.labelAt, data: { label: b.label, detail: b.detail, w: b.labelW } satisfies BandLabelData, selectable: false, focusable: false, ariaRole: 'note', ariaLabel: `Base de datos ${b.label}: ${b.detail}` })
    }
    for (const t of d.tables) {
      const box = layout.boxes.get(t.id)
      if (!box) continue
      const role = hasHL ? roleOf(t.id) : undefined
      const h = tableHeight(t, keysOnly)
      const data: TableData = { table: t, dbLabel: dbLabel(t.db), h, keysOnly, selected: t.id === selected, related: related.has(t.id), role, dimmed: hasHL && !role }
      out.push({ id: t.id, type: 'table', position: { x: box.x, y: box.y }, data, width: TABLE_W, height: h, ariaLabel: tableAria(t, dbLabel(t.db)) })
    }
    return out
  }, [layout, d, selected, related, hasHL, roleOf, dbLabel, keysOnly])

  const edges = useMemo<Edge[]>(() => {
    if (!layout) return []
    const name = (id: string) => byId.get(id)?.name ?? id
    return d.relations.filter((r) => layout.boxes.has(r.from) && layout.boxes.has(r.to)).map((r) => {
      const self = r.from === r.to
      const touches = !!selected && (r.from === selected || r.to === selected)
      const e = makeEdge({
        id: r.id, source: r.from, target: r.to, boxes: layout.boxes, route: layout.routes.get(r.id), look: REL_LOOK[r.kind],
        label: r.cardinality, mono: true, sides: self ? { source: Position.Right, target: Position.Right } : undefined,
        ariaLabel: `${name(r.from)}.${r.from_column} → ${name(r.to)}.${r.to_column}: ${REL_KIND[r.kind]}, ${r.cardinality}, confianza ${r.confidence}${r.ai ? ', agregada por IA' : ''}`,
        selected: touches,
        dimmed: hasHL ? !(roleOf(r.from) && roleOf(r.to)) : !!selected && !touches,
      })
      // AI relations: dashed, in the AI color.
      return r.ai ? { ...e, className: 'is-ai', style: { ...e.style, stroke: AI_COLOR, strokeDasharray: '6 4' }, markerEnd: { type: MarkerType.ArrowClosed, color: AI_COLOR, width: 14, height: 14 } } : e
    })
  }, [layout, d, byId, selected, hasHL, roleOf])

  const kinds = new Set(d.relations.map((r) => r.kind))
  const hasAI = d.tables.some((t) => t.ai || t.columns.some((c) => c.ai)) || d.relations.some((r) => r.ai)
  const sensKinds = new Set(d.tables.flatMap((t) => t.columns.map((c) => c.sensitive)).filter(Boolean))
  return (
    <section className="gv-card" aria-label="Diagrama entidad-relación">
      <div className="gv-card-head">
        <div className="gv-card-title">
          <h2>Diagrama entidad-relación (inferido del código)</h2>
          <span>{hasHL ? `${hlIds.size} ${hlIds.size === 1 ? 'tabla resaltada' : 'tablas resaltadas'} por el agente` : `${d.tables.length} tablas · ${d.relations.length} relaciones`}</span>
          {d.ai && <span className="er-ai-pill" title={aiPillTitle(d.ai)}>{aiPillText(d.ai)}</span>}
        </div>
        {hasHL ? <HighlightLegend onClear={() => setHighlights([])} /> : (
          <div className="gv-legend" aria-label="Leyenda">
            {(kinds.has('fk') || !kinds.size) && <LineLegend color={EDGE_COLORS.sync}>FK explícita</LineLegend>}
            {kinds.has('orm') && <LineLegend color={EDGE_COLORS.async}>Relación ORM</LineLegend>}
            {kinds.has('inferred') && <LineLegend color={EDGE_COLORS.dep} dashed>Inferida por nombre</LineLegend>}
            {hasAI && <LineLegend color={AI_COLOR} dashed>IA (verificado contra el código)</LineLegend>}
            {[...sensKinds].map((k) => {
              const s = SENSITIVE[k as keyof typeof SENSITIVE]
              return s && <span key={k} className="gv-legend-item"><span aria-hidden="true" className="er-dot" style={{ background: s.color }} />{s.long}</span>
            })}
          </div>
        )}
      </div>
      {dbs.length > 1 && (
        <div className="er-filter" role="group" aria-label="Filtrar por base de datos">
          <button type="button" className="er-chip" aria-pressed={!db} onClick={() => { setDb(''); setFocus(false) }}>Todas ({d.tables.length})</button>
          {dbs.map((id) => (
            <button key={id} type="button" className="er-chip" aria-pressed={db === id} onClick={() => { setDb(id); setFocus(false) }}>
              {dbLabel(id) || id || 'Sin identificar'} ({d.tables.filter((t) => t.db === id).length})
            </button>
          ))}
        </div>
      )}
      <div className="er-tools">
        <input className="ra-input er-search er-tsearch" type="search" placeholder="Buscar tabla, entidad o columna" aria-label="Buscar tablas"
          value={text} onChange={(e) => { setText(e.target.value); setFocus(false) }} onKeyDown={onSearchKey} />
        {selName && (
          <button type="button" className="er-chip" aria-pressed={!!focusId} onClick={() => setFocus(!focusId)}
            title="Muestra solo la tabla seleccionada y las tablas con las que se relaciona directamente">
            Solo <span className="mono">{selName}</span> y relacionadas
          </button>
        )}
        <button type="button" className="er-chip" aria-pressed={keysOnly} onClick={() => setKeysOnly(!keysOnly)}
          title="Muestra en cada tabla solo las claves (PK, FK) y las columnas sensibles">Solo claves</button>
        <ScopeStatus scope={scope} total={d.tables.length} focusName={focusId && byId.get(focusId)?.name} big={big} showAll={showAll}
          onShowAll={setShowAll} onExitFocus={() => setFocus(false)} onClearSearch={() => setText('')} />
      </div>
      {err && <div className="error-box" style={{ margin: 16 }}>No se pudo calcular el diagrama: {err}</div>}
      {scope.mode === 'search' && !scope.candidates ? <div className="gv-canvas empty" style={{ height: 200 }}>Ninguna tabla coincide con «{text.trim()}».</div>
        : layout ? <GraphCanvas key={layout.rev} nodes={nodes} edges={edges} label="Tablas y relaciones" onSelectNode={onSelect} extraNodeTypes={extraNodeTypes} maxHeight={760} />
        : !err && <div className="gv-canvas empty" style={{ height: 420 }}>Calculando diagrama…</div>}
    </section>
  )
}

/** What part of the model is drawn, and how to see the rest. */
function ScopeStatus({ scope, total, focusName, big, showAll, onShowAll, onExitFocus, onClearSearch }: {
  scope: ReturnType<typeof scopeTables>; total: number; focusName?: string; big: boolean; showAll: boolean
  onShowAll: (v: boolean) => void; onExitFocus: () => void; onClearSearch: () => void
}) {
  const n = scope.ids?.size ?? total
  if (scope.mode === 'focus') {
    return (
      <div className="er-scope" role="status">
        <span><span className="mono">{focusName}</span> y {n - 1} {n - 1 === 1 ? 'tabla relacionada' : 'tablas relacionadas'}</span>
        <button type="button" className="gv-link-btn" onClick={onExitFocus}>Volver a todas</button>
      </div>
    )
  }
  return (
    <div className="er-scope" role="status">
      {scope.mode === 'search' && <span>{scope.candidates} {scope.candidates === 1 ? 'tabla coincide' : 'tablas coinciden'}</span>}
      {scope.limited && <span>Mostrando las {TOP_TABLES} más conectadas{n > TOP_TABLES ? ' y la seleccionada' : ''} de {scope.candidates}</span>}
      {scope.limited && <button type="button" className="gv-link-btn" onClick={() => onShowAll(true)}>Mostrar todas ({scope.candidates})</button>}
      {big && showAll && scope.candidates > LARGE_MODEL && <button type="button" className="gv-link-btn" onClick={() => onShowAll(false)}>Mostrar solo las principales</button>}
      {scope.mode === 'search' && <button type="button" className="gv-link-btn" onClick={onClearSearch}>Limpiar búsqueda</button>}
    </div>
  )
}

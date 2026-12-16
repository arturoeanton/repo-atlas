import { memo, useEffect, useMemo, useState } from 'react'
import type { Edge, Node, NodeProps } from '@xyflow/react'
import type { ClassBox, ClassMember, ClassView } from '../../api/types'
import { useHighlights } from '../../components/Highlight'
import { GraphCanvas, makeEdge, NodeHandles } from '../../components/graph/GraphCanvas'
import { HighlightLegend } from '../../components/graph/parts'
import { CLASS_W, GHOST_H, GHOST_W, classHeight, drawnReversed, layoutClasses, relLabel, shownMembers, MAX_ROWS, type ClassLayout } from './layout'
import { KIND_NOUN, pkgLabel, REL_COLOR, REL_DASHED, REL_MARKER, relSentence, stereotype, UML, VIS_LABEL } from './labels'

interface ClassData extends Record<string, unknown> {
  cls: ClassBox; label: string; ghost: boolean; h: number
  selected: boolean; related: boolean; role?: 'source' | 'affected'; dimmed: boolean
}
type ClassNode = Node<ClassData, 'uml'>

function MemberRow({ m, method }: { m: ClassMember; method: boolean }) {
  const cls = ['uml-row', m.static && 'is-static', (m.abstract && method) && 'is-abstract'].filter(Boolean).join(' ')
  return (
    <li className={cls} title={`${m.vis ? `${VIS_LABEL[m.vis]} · ` : ''}${m.name}${method ? `(${m.params ?? ''})` : ''}${m.type ? `: ${m.type}` : ''}`}>
      <span className={`uml-vis v${m.vis === '+' ? 'pub' : m.vis === '-' ? 'priv' : m.vis === '#' ? 'prot' : 'pkg'}`} aria-hidden="true">{m.vis ?? ''}</span>
      <span className="uml-name">{m.name}{method && <span className="uml-params">({m.params ?? ''})</span>}</span>
      {m.type && <span className="uml-type">{m.type}</span>}
    </li>
  )
}

/** UML class box: stereotype, name, package; attributes; operations. */
const ClassNodeView = memo(function ClassNodeView({ data }: NodeProps<ClassNode>) {
  const c = data.cls
  const st = stereotype(c)
  const cls = ['uml-node', data.ghost && 'is-ghost', data.role === 'affected' ? 'is-affected' : (data.role === 'source' || data.selected) && 'is-selected',
    data.related && !data.selected && !data.role && 'is-related', data.dimmed && 'is-dimmed', `k-${c.kind}`].filter(Boolean).join(' ')
  if (data.ghost) {
    return (
      <div className={cls} style={{ width: GHOST_W, height: GHOST_H }}>
        <NodeHandles />
        <div className="uml-head is-ghost">
          {st && <span className="uml-st">{st}</span>}
          <b className={c.kind === 'interface' || c.abstract ? 'is-abstract' : undefined}>{c.name}</b>
          <span className="uml-pkg">{pkgLabel(c.package)}</span>
        </div>
      </div>
    )
  }
  const f = shownMembers(c.fields, c.more_fields)
  const m = shownMembers(c.methods, c.more_methods)
  const vals = c.values ?? []
  return (
    <div className={cls} style={{ width: CLASS_W, height: data.h }}>
      <NodeHandles />
      <div className="uml-head">
        {st && <span className="uml-st">{st}</span>}
        <b className={c.kind === 'interface' || c.abstract ? 'is-abstract' : undefined}>{c.name}</b>
        <span className="uml-pkg">{c.lang}</span>
      </div>
      {c.kind === 'enum' ? (
        <ul className="uml-sec">
          {vals.slice(0, MAX_ROWS).map((v) => <li key={v} className="uml-row"><span className="uml-name">{v}</span></li>)}
          {vals.length > MAX_ROWS && <li className="uml-more">+{vals.length - MAX_ROWS} valores</li>}
          {!vals.length && <li className="uml-more">Sin valores</li>}
        </ul>
      ) : !(c.kind === 'interface' && !c.fields.length) && (
        <ul className="uml-sec">
          {f.shown.map((x) => <MemberRow key={`f${x.name}${x.line}`} m={x} method={false} />)}
          {f.hidden > 0 && <li className="uml-more">+{f.hidden} {f.hidden === 1 ? 'atributo' : 'atributos'}</li>}
          {!f.shown.length && !f.hidden && <li className="uml-more">{c.fields_known ? 'Sin atributos' : 'Atributos no extraídos'}</li>}
        </ul>
      )}
      {(c.kind !== 'enum' || c.methods.length > 0) && (
        <ul className="uml-sec">
          {m.shown.map((x) => <MemberRow key={`m${x.name}${x.line}`} m={x} method />)}
          {m.hidden > 0 && <li className="uml-more">+{m.hidden} {m.hidden === 1 ? 'método' : 'métodos'}</li>}
          {!m.shown.length && !m.hidden && <li className="uml-more">Sin métodos</li>}
        </ul>
      )}
    </div>
  )
})
const extraNodeTypes = { uml: ClassNodeView }

function classAria(c: ClassBox, ghost: boolean): string {
  if (ghost) return `${KIND_NOUN[c.kind]} ${c.name}, del paquete ${pkgLabel(c.package)}`
  return [`${KIND_NOUN[c.kind]}${c.abstract ? ' abstracta' : ''} ${c.name}`, c.kind === 'enum' ? `${c.values?.length ?? 0} valores` : `${c.fields.length + (c.more_fields ?? 0)} atributos`,
    `${c.methods.length + (c.more_methods ?? 0)} métodos`].join(', ')
}

/** SVG markers of UML relations (referenced by id from the edges). */
export function UmlMarkers() {
  return (
    <svg width="0" height="0" style={{ position: 'absolute' }} aria-hidden="true" focusable="false">
      <defs>
        <marker id="uml-tri" viewBox="0 0 20 20" refX="19" refY="10" markerWidth="18" markerHeight="18" markerUnits="userSpaceOnUse" orient="auto-start-reverse">
          <path d="M1.5,1.5 L18.5,10 L1.5,18.5 Z" fill="#FFFFFF" stroke={UML.inherit} strokeWidth="1.6" strokeLinejoin="round" />
        </marker>
        <marker id="uml-diamond" viewBox="0 0 26 14" refX="25" refY="7" markerWidth="22" markerHeight="12" markerUnits="userSpaceOnUse" orient="auto-start-reverse">
          <path d="M1,7 L13,1 L25,7 L13,13 Z" fill={UML.part} stroke={UML.part} strokeWidth="1.2" strokeLinejoin="round" />
        </marker>
        <marker id="uml-arrow" viewBox="0 0 18 18" refX="17" refY="9" markerWidth="14" markerHeight="14" markerUnits="userSpaceOnUse" orient="auto-start-reverse">
          <path d="M2,2 L16,9 L2,16" fill="none" stroke={UML.ref} strokeWidth="1.8" strokeLinecap="round" strokeLinejoin="round" />
        </marker>
      </defs>
    </svg>
  )
}

export function ClassDiagram({ v, selected, onSelect }: { v: ClassView; selected?: string; onSelect: (id: string) => void }) {
  const { highlights, roleOf, setHighlights } = useHighlights()
  const [layout, setLayout] = useState<(ClassLayout & { rev: number }) | null>(null)
  const [err, setErr] = useState('')
  const key = useMemo(() => [v.package, v.focus, ...v.classes.map((c) => c.id), ...v.ghosts.map((g) => g.id)].join('\n'), [v])
  useEffect(() => {
    let alive = true
    layoutClasses(v).then((l) => alive && setLayout((p) => ({ ...l, rev: (p?.rev ?? 0) + 1 }))).catch((e: Error) => alive && setErr(e.message))
    return () => { alive = false }
    // eslint-disable-next-line react-hooks/exhaustive-deps -- relayout only when the drawn set changes
  }, [key])
  const byId = useMemo(() => new Map([...v.classes, ...v.ghosts].map((c) => [c.id, c])), [v])
  const ghosts = useMemo(() => new Set(v.ghosts.map((g) => g.id)), [v])
  const hlIds = useMemo(() => new Set(highlights.flatMap((h) => h.ids).filter((id) => byId.has(id))), [highlights, byId])
  const hasHL = hlIds.size > 0
  const related = useMemo(() => {
    const s = new Set<string>()
    for (const r of v.relations) { if (r.from === selected) s.add(r.to); if (r.to === selected) s.add(r.from) }
    return s
  }, [v, selected])

  const nodes = useMemo<Node[]>(() => {
    if (!layout) return []
    const out: Node[] = []
    for (const c of [...v.classes, ...v.ghosts]) {
      const box = layout.boxes.get(c.id)
      if (!box) continue
      const ghost = ghosts.has(c.id)
      const role = hasHL ? roleOf(c.id) : undefined
      const h = ghost ? GHOST_H : classHeight(c)
      const data: ClassData = { cls: c, label: c.name, ghost, h, selected: c.id === selected, related: related.has(c.id), role, dimmed: hasHL ? !role : false }
      out.push({ id: c.id, type: 'uml', position: { x: box.x, y: box.y }, data, width: ghost ? GHOST_W : CLASS_W, height: h, ariaLabel: classAria(c, ghost) })
    }
    return out
  }, [layout, v, ghosts, selected, related, hasHL, roleOf])

  const edges = useMemo<Edge[]>(() => {
    if (!layout) return []
    const name = (id: string) => byId.get(id)?.name ?? id
    return v.relations.filter((r) => layout.boxes.has(r.from) && layout.boxes.has(r.to)).map((r) => {
      const rev = drawnReversed(r)
      const touches = !!selected && (r.from === selected || r.to === selected)
      const e = makeEdge({
        id: r.id, source: rev ? r.to : r.from, target: rev ? r.from : r.to, boxes: layout.boxes, route: layout.routes.get(r.id), look: 'sync',
        label: relLabel(r), mono: true, ariaLabel: relSentence(r, name), selected: touches,
        dimmed: hasHL ? !(roleOf(r.from) && roleOf(r.to)) : !!selected && !touches,
      })
      const color = REL_COLOR[r.kind]
      return {
        ...e,
        style: { ...e.style, stroke: color, strokeDasharray: REL_DASHED[r.kind] ? '7 5' : undefined, strokeWidth: touches ? 2.6 : 1.6 },
        labelStyle: { ...(e.labelStyle ?? {}), fill: color, fontSize: 11 },
        markerEnd: REL_MARKER[r.kind],
      }
    })
  }, [layout, v, byId, selected, hasHL, roleOf])

  const kinds = new Set(v.relations.map((r) => r.kind))
  return (
    <section className="gv-card" aria-label="Diagrama de clases">
      <UmlMarkers />
      <div className="gv-card-head">
        <div className="gv-card-title">
          <h2>Diagrama de clases (UML, desde el código)</h2>
          <span>{hasHL ? `${hlIds.size} resaltadas por el agente` : `${v.classes.length} ${v.classes.length === 1 ? 'tipo' : 'tipos'} · ${v.relations.length} relaciones${v.ghosts.length ? ` · ${v.ghosts.length} de otros paquetes` : ''}`}</span>
        </div>
        {hasHL ? <HighlightLegend onClear={() => setHighlights([])} /> : (
          <div className="gv-legend uml-legend" aria-label="Leyenda">
            {(kinds.has('extends') || !kinds.size) && <UmlLegend marker="uml-tri" color={UML.inherit}>Hereda</UmlLegend>}
            {kinds.has('implements') && <UmlLegend marker="uml-tri" color={UML.inherit} dashed>Implementa</UmlLegend>}
            {(kinds.has('composition') || kinds.has('embeds')) && <UmlLegend marker="uml-diamond" color={UML.part} start>Contiene</UmlLegend>}
            {kinds.has('association') && <UmlLegend marker="uml-arrow" color={UML.ref}>Referencia</UmlLegend>}
            {v.ghosts.length > 0 && <span className="gv-legend-item"><span className="uml-ghost-swatch" aria-hidden="true" />Otro paquete</span>}
          </div>
        )}
      </div>
      {err && <div className="error-box" style={{ margin: 16 }}>No se pudo calcular el diagrama: {err}</div>}
      {layout ? <GraphCanvas key={layout.rev} nodes={nodes} edges={edges} label="Clases y relaciones" onSelectNode={onSelect} extraNodeTypes={extraNodeTypes} maxHeight={820} readableZoom={0.7} focusId={selected} />
        : !err && <div className="gv-canvas empty" style={{ height: 420 }}>Calculando diagrama…</div>}
    </section>
  )
}

function UmlLegend({ marker, color, dashed, start, children }: { marker: string; color: string; dashed?: boolean; start?: boolean; children: string }) {
  return (
    <span className="gv-legend-item">
      <svg width="34" height="12" aria-hidden="true">
        <line x1={start ? 14 : 2} y1="6" x2={start ? 32 : 22} y2="6" stroke={color} strokeWidth="1.6" strokeDasharray={dashed ? '4 3' : undefined} />
        {marker === 'uml-tri' && <path d="M22,1.5 L31,6 L22,10.5 Z" fill="#fff" stroke={color} strokeWidth="1.4" />}
        {marker === 'uml-diamond' && <path d="M2,6 L8,2.5 L14,6 L8,9.5 Z" fill={color} />}
        {marker === 'uml-arrow' && <path d="M24,1.5 L31,6 L24,10.5" fill="none" stroke={color} strokeWidth="1.6" />}
      </svg>
      {children}
    </span>
  )
}

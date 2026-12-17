import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useParams, useSearchParams } from 'react-router-dom'
import type { Edge, Node } from '@xyflow/react'
import { downloadPNG } from '../components/ExportMenu'
import { c4ExportURL, useC4, useFlows, useTopology } from '../api/client'
import type { GraphEdge, GraphNode, Topology, WorkspaceInfo } from '../api/types'
import { WorkspaceLayout } from '../components/WorkspaceLayout'
import { useHighlights } from '../components/Highlight'
import { EDGE_COLORS, GraphCanvas, makeEdge, type CardData } from '../components/graph/GraphCanvas'
import type { Layout } from '../components/graph/layout'
import { HighlightLegend, LineLegend } from '../components/graph/parts'
import { langColor } from '../lib'
import { drawEnds, layoutTopology, NODE_H, NODE_W } from './topology/layoutTopology'
import { EdgeInspector, NodeInspector } from './topology/TopologyInspector'
import { dataView, hasDataView, isClientEdge } from './topology/dataView'
import { StoresPanel } from './topology/StoresPanel'
import { C4Editor } from './topology/C4Editor'
import { Loading, QueryError } from '../components/Status'

type Selection = { type: 'node' | 'edge'; id: string }
type Mode = 'red' | 'datos' | 'contexto' | 'contenedores' | 'componentes'
const MODES: Mode[] = ['red', 'datos', 'contexto', 'contenedores', 'componentes']
const C4_LEVEL: Partial<Record<Mode, string>> = { contexto: 'context', contenedores: 'containers', componentes: 'components' }
const EMPTY: Topology = { nodes: [], edges: [] }

const TITLES: Record<Mode, string> = {
  red: 'Topología entre repos', datos: 'Dónde están los datos', contexto: 'C4 · Contexto del sistema',
  contenedores: 'C4 · Contenedores', componentes: 'C4 · Componentes',
}

/** Default selection: the node with most findings, else the first repo. */
export function defaultNode(t: Topology): string | undefined {
  let best: GraphNode | undefined
  for (const n of t.nodes) if ((n.findings?.length ?? 0) > (best?.findings?.length ?? 0)) best = n
  return (best ?? t.nodes.find((n) => n.kind === 'repo') ?? t.nodes[0])?.id
}

function edgeAria(e: GraphEdge, name: (id: string) => string): string {
  const from = name(e.from)
  const to = name(e.to)
  if (e.kind === 'dep') return `${from} importa contratos de ${to}`
  if (e.kind === 'async') return e.from.startsWith('infra:') ? `${to} consume ${e.label} desde ${from}` : `${from} publica en ${to}`
  return `De ${from} a ${to}${e.protocol ? ` por ${e.protocol}` : ''}`
}

function TopologyView({ slug, ws, selection, onSelect, mode, onMode, container, onContainer }: { slug: string; ws: WorkspaceInfo & { result_id: number }; selection?: Selection; onSelect: (s: Selection) => void; mode: Mode; onMode: (m: Mode) => void; container?: string; onContainer: (id: string) => void }) {
  const topo = useTopology(slug, ws.result_id)
  const flows = useFlows(slug, ws.result_id)
  const { highlights, roleOf, setHighlights } = useHighlights()
  // The layout belongs to the graph it was computed for: a view is never
  // drawn with the boxes of the one before it, and each layout gets a fresh
  // canvas (React Flow keeps what it measured of the nodes it had).
  const [laid, setLaid] = useState<{ of: Topology; layout: Layout; rev: number } | null>(null)
  const [layoutErr, setLayoutErr] = useState('')
  const canData = !!topo.data && hasDataView(topo.data)
  const c4 = useC4(slug, ws.result_id)
  const c4List = c4.data?.list ?? []
  const containerId = container && c4.data?.components[container] ? container : c4List[0]?.id
  // The same map draws every view: who calls whom, where the data is, and
  // the three C4 levels.
  const data = useMemo(() => {
    if (!topo.data) return undefined
    switch (mode) {
      case 'datos': return canData ? dataView(topo.data) : topo.data
      case 'contexto': return c4.data ? c4.data.context : undefined
      case 'contenedores': return c4.data ? c4.data.containers : undefined
      case 'componentes': return c4.data ? (containerId ? c4.data.components[containerId] ?? EMPTY : EMPTY) : undefined
      default: return topo.data
    }
  }, [topo.data, c4.data, mode, canData, containerId])
  const clients = topo.data?.clients ?? []
  const pending = clients.filter((c) => !c.target)

  useEffect(() => {
    if (!data) return
    let alive = true
    setLayoutErr('')
    layoutTopology(data).then((l) => alive && setLaid((p) => ({ of: data, layout: l, rev: (p?.rev ?? 0) + 1 }))).catch((e: Error) => alive && setLayoutErr(e.message))
    return () => { alive = false }
  }, [data])

  useEffect(() => {
    if (!data) return
    // Nothing selected, or a node of another view: select one of this view.
    const missing = selection?.type === 'node' && !data.nodes.some((n) => n.id === selection.id)
    if (!selection || missing) {
      const id = defaultNode(data)
      if (id) onSelect({ type: 'node', id })
    }
  }, [data, selection, onSelect])

  const byId = useMemo(() => new Map((data?.nodes ?? []).map((n) => [n.id, n])), [data])
  const hlCount = useMemo(() => new Set(highlights.flatMap((h) => h.ids)).size, [highlights])
  const hasHL = hlCount > 0
  const selNodeId = selection?.type === 'node' ? selection.id : undefined
  const selEdgeId = selection?.type === 'edge' ? selection.id : undefined
  const lastNode = useLastNode(selNodeId)
  const layout = laid && laid.of === data ? laid.layout : null
  // A map too wide to read whole opens on the node selected when it was
  // drawn; choosing another one afterwards does not move the view.
  const focusOf = useRef<{ rev: number; id?: string }>({ rev: -1 })
  if (laid && focusOf.current.rev !== laid.rev && selNodeId) focusOf.current = { rev: laid.rev, id: selNodeId }
  const focus = focusOf.current.id
  const boxes = layout?.boxes

  const nodes = useMemo<Node[]>(() => {
    if (!data || !boxes) return []
    return data.nodes.map((n) => {
      const b = boxes.get(n.id) ?? { x: 0, y: 0, w: NODE_W, h: NODE_H }
      const role = roleOf(n.id)
      const d: CardData = {
        label: n.label, subtitle: n.subtitle, color: n.kind === 'infra' ? '#98A2B3' : n.kind === 'external' ? '#D97706' : langColor(n.lang), infra: n.kind !== 'repo',
        selected: n.id === selNodeId, role, dimmed: hasHL && !role, w: b.w, h: NODE_H,
      }
      return { id: n.id, type: 'card', position: { x: b.x, y: b.y }, data: d, width: b.w, height: NODE_H, ariaLabel: `${n.label}${n.subtitle ? `, ${n.subtitle}` : ''}${n.findings?.length ? `, ${n.findings.length} hallazgos` : ''}` }
    })
  }, [data, boxes, roleOf, hasHL, selNodeId])

  const edges = useMemo<Edge[]>(() => {
    if (!data || !boxes) return []
    const name = (id: string) => byId.get(id)?.label ?? id
    const labeledLibs = new Set<string>()
    return data.edges.filter((e) => byId.has(e.from) && byId.has(e.to)).map((e) => {
      const [source, target] = drawEnds(e)
      // One "importa .proto" per library is enough; the rest would pile up around it.
      let label: string | undefined = e.label
      if (e.kind === 'dep') { if (labeledLibs.has(`${source}|${e.label}`)) label = undefined; labeledLibs.add(`${source}|${e.label}`) }
      return makeEdge({
        id: e.id, source, target, boxes, route: layout?.routes.get(e.id), label,
        look: isClientEdge(e) || (e.confidence === 'declarada' && mode !== 'red') ? 'declared' : e.kind,
        mono: e.kind === 'async' && !!e.topics?.includes(e.label),
        ariaLabel: edgeAria(e, name), selected: e.id === selEdgeId,
        dimmed: hasHL && !(roleOf(e.from) && roleOf(e.to)),
      })
    })
  }, [data, boxes, layout, byId, roleOf, hasHL, selEdgeId, mode])

  const selectNode = useCallback((id: string) => onSelect({ type: 'node', id }), [onSelect])
  const selectEdge = useCallback((id: string) => onSelect({ type: 'edge', id }), [onSelect])

  if (topo.isError) return <QueryError error={topo.error} onRetry={() => void topo.refetch()} what="la topología" />
  if (C4_LEVEL[mode] && c4.isError) return <QueryError error={c4.error} onRetry={() => void c4.refetch()} what="el modelo C4" />
  if (!data) return <Loading label="Cargando topología…" />
  if (!data.nodes.length && mode === 'red') return <div className="card empty">El análisis no encontró servicios ni conexiones entre los repos de este workspace.</div>
  const c4Level = C4_LEVEL[mode]

  const selEdge = selEdgeId ? data.edges.find((e) => e.id === selEdgeId) : undefined
  // An edge of the other view (Red/Datos) is not drawn here: show its node.
  const selNode = selNodeId ? byId.get(selNodeId) : selEdgeId && !selEdge && lastNode ? byId.get(lastNode) : undefined
  return (
    <div className="gv-split">
      <section className="gv-card" aria-label="Topología entre repos">
        <div className="gv-card-head">
          <div className="gv-card-title">
            <h2>{TITLES[mode]}</h2>
            <span>{hasHL ? `${hlCount} ${hlCount === 1 ? 'nodo resaltado' : 'nodos resaltados'} por el agente` : `${data.nodes.length} nodos · ${data.edges.length} conexiones`}</span>
            {!hasHL && pending.length > 0 && (
              <button type="button" className="gv-pending" onClick={() => onSelect({ type: 'node', id: `repo:${pending[0]!.repo}` })}
                title="Llamadas a un cliente de un paquete cuyo destino el código no muestra">
                {pending.length === 1 ? `${pending[0]!.repo} llama a ${pending[0]!.type}: ¿a qué servicio va?` : `${pending.length} clientes sin destino declarado`}
              </button>
            )}
          </div>
          <div className="gv-seg" role="group" aria-label="Vista">
            <button type="button" aria-pressed={mode === 'red'} onClick={() => onMode('red')} title="Quién llama a quién, repo por repo">Red</button>
            {canData && <button type="button" aria-pressed={mode === 'datos'} onClick={() => onMode('datos')} title="Dónde están los datos de cada servicio">Datos</button>}
            <button type="button" aria-pressed={mode === 'contexto'} onClick={() => onMode('contexto')} title="C4 nivel 1: el sistema, las personas y los sistemas externos">Contexto</button>
            <button type="button" aria-pressed={mode === 'contenedores'} onClick={() => onMode('contenedores')} title="C4 nivel 2: los programas que se despliegan, sus almacenes y colas">Contenedores</button>
            {c4List.length > 0 && <button type="button" aria-pressed={mode === 'componentes'} onClick={() => onMode('componentes')} title="C4 nivel 3: los componentes de un contenedor">Componentes</button>}
          </div>
          {mode === 'componentes' && c4List.length > 0 && (
            <select className="gv-select" aria-label="Contenedor" value={containerId ?? ''} onChange={(e) => onContainer(e.target.value)}>
              {c4List.map((c) => <option key={c.id} value={c.id}>{c.name} · {c.components} componentes</option>)}
            </select>
          )}
          {c4Level && (
            <span className="gv-c4-export">
              <a href={c4ExportURL(slug, 'structurizr')} download title="El modelo completo, para Structurizr">Structurizr DSL</a>
              <a href={c4ExportURL(slug, 'mermaid', c4Level, c4Level === 'components' ? containerId : undefined)} download title="Este nivel como diagrama C4 de Mermaid">Mermaid C4</a>
              <a href={c4ExportURL(slug, 'svg', c4Level, c4Level === 'components' ? containerId : undefined)} download title="Este nivel como imagen vectorial">SVG</a>
              <button type="button" title="Este nivel como imagen PNG"
                onClick={() => void downloadPNG(c4ExportURL(slug, 'svg', c4Level, c4Level === 'components' ? containerId : undefined), `c4-${c4Level}-${slug}`).catch(() => undefined)}>PNG</button>
            </span>
          )}
          {hasHL ? <HighlightLegend onClear={() => setHighlights([])} /> : (
            <div className="gv-legend">
              <LineLegend color={EDGE_COLORS.sync}>Síncrono</LineLegend>
              <LineLegend color={EDGE_COLORS.async}>Asíncrono</LineLegend>
              <LineLegend color={EDGE_COLORS.dep} dashed>Dependencia de código</LineLegend>
              {data.edges.some((e) => e.confidence === 'declarada') && <LineLegend color={EDGE_COLORS.declared} dashed>Declarada por una persona</LineLegend>}
            </div>
          )}
        </div>
        {layoutErr && <div className="error-box" style={{ margin: 16 }}>No se pudo calcular el diagrama: {layoutErr}</div>}
        {!data.nodes.length && <div className="gv-canvas empty" style={{ height: 240 }}>Los flujos de este contenedor no cruzan componentes.</div>}
        {!data.nodes.length ? null : boxes ? <GraphCanvas key={laid?.rev} readableZoom={0.65} focusId={focus} nodes={nodes} edges={edges} label="Mapa de nodos y conexiones" onSelectNode={selectNode} onSelectEdge={selectEdge} />
          : !layoutErr && <div className="gv-canvas empty" style={{ height: 540 }}>Calculando diagrama…</div>}
        {c4Level && c4.data && <C4Editor slug={slug} edits={c4.data.edits ?? []} canEdit={!!c4.data.can_edit} node={selNode} nodes={data.nodes} level={c4Level} />}
        {mode === 'datos' && canData && <StoresPanel stores={topo.data?.stores ?? []} onSelect={selectNode} />}
      </section>
      {selEdge
        ? <EdgeInspector edge={selEdge} nodes={byId} slug={slug} ws={ws} flows={flows.data} onBack={() => onSelect({ type: 'node', id: lastNode ?? selEdge.from })} />
        : selNode && <NodeInspector node={selNode} slug={slug} ws={ws} flows={flows.data}
            clients={clients.filter((c) => selNode.repo && c.repo === selNode.repo)} repos={data.nodes.filter((n) => n.kind === 'repo')} />}
    </div>
  )
}

/** Remembers the last selected node (to come back from an edge). */
function useLastNode(id?: string) {
  const [last, setLast] = useState(id)
  useEffect(() => { if (id) setLast(id) }, [id])
  return id ?? last
}

export default function TopologyPage() {
  const { workspace = '' } = useParams()
  // Selection lives in the URL: ?node=<id> or ?edge=<id> (deep links, back button).
  const [sp, setSp] = useSearchParams()
  const selection = useMemo<Selection | undefined>(() => {
    const e = sp.get('edge'); const n = sp.get('node')
    return e ? { type: 'edge', id: e } : n ? { type: 'node', id: n } : undefined
  }, [sp])
  const onSelect = useCallback((s: Selection) => {
    setSp((p) => {
      if (p.get(s.type) === s.id) return p
      const n = new URLSearchParams(p)
      n.delete('node'); n.delete('edge'); n.set(s.type, s.id)
      return n
    }, { replace: !(sp.has('node') || sp.has('edge')) })
  }, [setSp, sp])
  const mode: Mode = MODES.find((m) => m === sp.get('vista')) ?? 'red'
  const onMode = useCallback((m: Mode) => {
    setSp((p) => { const n = new URLSearchParams(p); if (m === 'red') n.delete('vista'); else n.set('vista', m); n.delete('node'); n.delete('edge'); return n }, { replace: true })
  }, [setSp])
  const container = sp.get('contenedor') ?? undefined
  const onContainer = useCallback((id: string) => {
    setSp((p) => { const n = new URLSearchParams(p); n.set('contenedor', id); n.delete('node'); n.delete('edge'); return n }, { replace: true })
  }, [setSp])
  return (
    <WorkspaceLayout title="Mapa de arquitectura" exportView={{ view: 'topology' }} agent={{ view: 'topology', node: selection?.type === 'node' ? selection.id : undefined, onSelectNode: (id) => onSelect({ type: 'node', id }) }}>
      {(ws) => <TopologyView key={ws.result_id} slug={workspace} ws={ws} selection={selection} onSelect={onSelect} mode={mode} onMode={onMode} container={container} onContainer={onContainer} />}
    </WorkspaceLayout>
  )
}

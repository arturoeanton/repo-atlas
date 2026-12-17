import { useCallback, useEffect, useMemo, useState } from 'react'
import { useParams, useSearchParams } from 'react-router-dom'
import type { Edge, Node } from '@xyflow/react'
import { useFlows, useTopology } from '../api/client'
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
import { Loading, QueryError } from '../components/Status'

type Selection = { type: 'node' | 'edge'; id: string }
type Mode = 'red' | 'datos'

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

function TopologyView({ slug, ws, selection, onSelect, mode, onMode }: { slug: string; ws: WorkspaceInfo & { result_id: number }; selection?: Selection; onSelect: (s: Selection) => void; mode: Mode; onMode: (m: Mode) => void }) {
  const topo = useTopology(slug, ws.result_id)
  const flows = useFlows(slug, ws.result_id)
  const { highlights, roleOf, setHighlights } = useHighlights()
  const [layout, setLayout] = useState<Layout | null>(null)
  const [layoutErr, setLayoutErr] = useState('')
  const canData = !!topo.data && hasDataView(topo.data)
  const data = useMemo(() => (topo.data && mode === 'datos' && canData ? dataView(topo.data) : topo.data), [topo.data, mode, canData])
  const clients = topo.data?.clients ?? []
  const pending = clients.filter((c) => !c.target)

  useEffect(() => {
    if (!data) return
    let alive = true
    layoutTopology(data).then((l) => alive && setLayout(l)).catch((e: Error) => alive && setLayoutErr(e.message))
    return () => { alive = false }
  }, [data])

  useEffect(() => {
    if (data && !selection) {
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
  const boxes = layout?.boxes

  const nodes = useMemo<Node[]>(() => {
    if (!data || !boxes) return []
    return data.nodes.map((n) => {
      const b = boxes.get(n.id) ?? { x: 0, y: 0, w: NODE_W, h: NODE_H }
      const role = roleOf(n.id)
      const d: CardData = {
        label: n.label, subtitle: n.subtitle, color: n.kind === 'infra' ? '#98A2B3' : n.kind === 'external' ? '#D97706' : langColor(n.lang), infra: n.kind !== 'repo',
        selected: n.id === selNodeId, role, dimmed: hasHL && !role, w: NODE_W, h: NODE_H,
      }
      return { id: n.id, type: 'card', position: { x: b.x, y: b.y }, data: d, width: NODE_W, height: NODE_H, ariaLabel: `${n.label}${n.subtitle ? `, ${n.subtitle}` : ''}${n.findings?.length ? `, ${n.findings.length} hallazgos` : ''}` }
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
        look: isClientEdge(e) || (e.confidence === 'declarada' && mode === 'datos') ? 'declared' : e.kind,
        mono: e.kind === 'async' && !!e.topics?.includes(e.label),
        ariaLabel: edgeAria(e, name), selected: e.id === selEdgeId,
        dimmed: hasHL && !(roleOf(e.from) && roleOf(e.to)),
      })
    })
  }, [data, boxes, layout, byId, roleOf, hasHL, selEdgeId, mode])

  const selectNode = useCallback((id: string) => onSelect({ type: 'node', id }), [onSelect])
  const selectEdge = useCallback((id: string) => onSelect({ type: 'edge', id }), [onSelect])

  if (topo.isError) return <QueryError error={topo.error} onRetry={() => void topo.refetch()} what="la topología" />
  if (!data) return <Loading label="Cargando topología…" />
  if (!data.nodes.length) return <div className="card empty">El análisis no encontró servicios ni conexiones entre los repos de este workspace.</div>

  const selEdge = selEdgeId ? data.edges.find((e) => e.id === selEdgeId) : undefined
  // An edge of the other view (Red/Datos) is not drawn here: show its node.
  const selNode = selNodeId ? byId.get(selNodeId) : selEdgeId && !selEdge && lastNode ? byId.get(lastNode) : undefined
  return (
    <div className="gv-split">
      <section className="gv-card" aria-label="Topología entre repos">
        <div className="gv-card-head">
          <div className="gv-card-title">
            <h2>Topología entre repos</h2>
            <span>{hasHL ? `${hlCount} ${hlCount === 1 ? 'nodo resaltado' : 'nodos resaltados'} por el agente` : `${data.nodes.length} nodos · ${data.edges.length} conexiones`}</span>
            {!hasHL && pending.length > 0 && (
              <button type="button" className="gv-pending" onClick={() => onSelect({ type: 'node', id: `repo:${pending[0]!.repo}` })}
                title="Llamadas a un cliente de un paquete cuyo destino el código no muestra">
                {pending.length === 1 ? `${pending[0]!.repo} llama a ${pending[0]!.type}: ¿a qué servicio va?` : `${pending.length} clientes sin destino declarado`}
              </button>
            )}
          </div>
          {canData && (
            <div className="gv-seg" role="group" aria-label="Vista">
              <button type="button" aria-pressed={mode === 'red'} onClick={() => onMode('red')} title="Quién llama a quién">Red</button>
              <button type="button" aria-pressed={mode === 'datos'} onClick={() => onMode('datos')} title="Dónde están los datos de cada servicio">Datos</button>
            </div>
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
        {boxes ? <GraphCanvas nodes={nodes} edges={edges} label="Mapa de nodos y conexiones" onSelectNode={selectNode} onSelectEdge={selectEdge} />
          : !layoutErr && <div className="gv-canvas empty" style={{ height: 540 }}>Calculando diagrama…</div>}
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
  const mode: Mode = sp.get('vista') === 'datos' ? 'datos' : 'red'
  const onMode = useCallback((m: Mode) => {
    setSp((p) => { const n = new URLSearchParams(p); if (m === 'datos') n.set('vista', 'datos'); else n.delete('vista'); return n }, { replace: true })
  }, [setSp])
  return (
    <WorkspaceLayout title="Mapa de arquitectura" exportView={{ view: 'topology' }} agent={{ view: 'topology', node: selection?.type === 'node' ? selection.id : undefined, onSelectNode: (id) => onSelect({ type: 'node', id }) }}>
      {(ws) => <TopologyView key={ws.result_id} slug={workspace} ws={ws} selection={selection} onSelect={onSelect} mode={mode} onMode={onMode} />}
    </WorkspaceLayout>
  )
}

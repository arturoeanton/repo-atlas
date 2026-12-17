import { memo, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type CSSProperties } from 'react'
import {
  Background, BackgroundVariant, BaseEdge, Controls, Handle, MarkerType, Position, ReactFlow, getSmoothStepPath, useReactFlow, useViewportStore,
  type Edge, type EdgeProps, type Node, type NodeProps, type NodeTypes, type OnEdgesChange, type OnNodesChange,
} from '@xyflow/react'
import type { Box, Route } from './layout'
import { handleId, pickSides, roundedPath } from './layout'
import './graph.css'

/** Data of a card node (repo, infra or package). */
export interface CardData extends Record<string, unknown> {
  label: string
  subtitle?: string
  color: string
  infra?: boolean
  selected?: boolean
  role?: 'source' | 'affected'
  dimmed?: boolean
  w: number
  h: number
  badge?: { text: string; className: string; title: string }
}
export type CardNode = Node<CardData, 'card'>

const SIDES = [Position.Top, Position.Right, Position.Bottom, Position.Left]

/** Invisible source/target handles on the four sides ("s-top", "t-left"…), used by makeEdge. */
export function NodeHandles() {
  return (
    <>
      {SIDES.map((p) => <Handle key={`s${p}`} id={handleId('s', p)} type="source" position={p} isConnectable={false} />)}
      {SIDES.map((p) => <Handle key={`t${p}`} id={handleId('t', p)} type="target" position={p} isConnectable={false} />)}
    </>
  )
}

/** Node card as drawn in the mocks: language dot, bold name, subtitle. */
export const CardNodeView = memo(function CardNodeView({ data }: NodeProps<CardNode>) {
  const cls = ['gv-node', data.infra && 'is-infra', data.role === 'affected' ? 'is-affected' : (data.role === 'source' || data.selected) && 'is-source', data.dimmed && 'is-dimmed'].filter(Boolean).join(' ')
  return (
    <div className={cls} style={{ width: data.w, height: data.h }}>
      <NodeHandles />
      <span aria-hidden="true" className="gv-node-dot" style={{ background: data.color }} />
      <span className="gv-node-text">
        <b title={data.label}>{data.label}</b>
        {data.subtitle && <span className="gv-node-sub" title={data.subtitle}>{data.subtitle}</span>}
      </span>
      {data.badge && <span className={`gv-node-badge ${data.badge.className}`} title={data.badge.title}>{data.badge.text}</span>}
    </div>
  )
})

/** Background band of a monorepo layer, with its label on the right. */
export interface BandData extends Record<string, unknown> { w: number; h: number }
export const BandNodeView = memo(function BandNodeView({ data }: NodeProps<Node<BandData, 'band'>>) {
  return <div className="gv-band" style={{ width: data.w, height: data.h }} />
})
export interface BandLabelData extends Record<string, unknown> { label: string; detail: string; w: number }
export const BandLabelView = memo(function BandLabelView({ data }: NodeProps<Node<BandLabelData, 'bandLabel'>>) {
  return <div className="gv-band-label" style={{ width: data.w }}><code>{data.label}</code><br />{data.detail}</div>
})

const nodeTypes = { card: CardNodeView, band: BandNodeView, bandLabel: BandLabelView }

/** Edge drawn along the ELK route when there is one, else a smooth step between handles. */
type RoutedEdge = Edge<{ route?: Route }, 'routed'>
function RoutedEdgeView(p: EdgeProps<RoutedEdge>) {
  const route = p.data?.route
  let path: string
  let lx: number
  let ly: number
  if (route && route.points.length > 1) {
    path = roundedPath(route.points)
    if (route.label) { lx = route.label.x + route.label.w / 2; ly = route.label.y + route.label.h / 2 } else {
      const m = route.points[Math.floor(route.points.length / 2)]!
      const m0 = route.points[Math.floor(route.points.length / 2) - 1] ?? m
      lx = (m.x + m0.x) / 2; ly = (m.y + m0.y) / 2
    }
  } else {
    ;[path, lx, ly] = getSmoothStepPath({ sourceX: p.sourceX, sourceY: p.sourceY, sourcePosition: p.sourcePosition, targetX: p.targetX, targetY: p.targetY, targetPosition: p.targetPosition, borderRadius: 6, offset: 16 })
  }
  return (
    <BaseEdge
      id={p.id} path={path} style={p.style} markerEnd={p.markerEnd} interactionWidth={16}
      label={p.label} labelX={lx} labelY={ly} labelStyle={p.labelStyle} labelShowBg={p.labelShowBg}
      labelBgStyle={p.labelBgStyle} labelBgPadding={p.labelBgPadding} labelBgBorderRadius={2}
    />
  )
}
const edgeTypes = { routed: RoutedEdgeView }

export type EdgeLook = 'sync' | 'async' | 'dep' | 'violation' | 'declared'
export const EDGE_COLORS: Record<EdgeLook, string> = { sync: '#6B7380', async: '#2F5BEA', dep: '#98A2B3', violation: '#B42318', declared: '#7A5AF8' }

/** Builds a React Flow edge between two laid-out boxes with the mock's look. */
export function makeEdge(o: {
  id: string; source: string; target: string; boxes: Map<string, Box>; route?: Route; look: EdgeLook; label?: string; mono?: boolean
  sides?: { source: Position; target: Position }
  ariaLabel: string; dimmed?: boolean; selected?: boolean
}): Edge {
  const s = o.boxes.get(o.source)
  const t = o.boxes.get(o.target)
  const sides = o.sides ?? (s && t ? pickSides(s, t) : { source: Position.Right, target: Position.Left })
  const color = EDGE_COLORS[o.look]
  const dashed = o.look === 'dep' || o.look === 'violation' || o.look === 'declared'
  const labelStyle: CSSProperties = o.mono
    ? { fontFamily: 'var(--mono)', fontSize: 12, fill: color }
    : { fontFamily: 'var(--font)', fontSize: 13, fill: o.look === 'violation' ? color : '#5B6472' }
  return {
    id: o.id,
    source: o.source,
    target: o.target,
    sourceHandle: handleId('s', sides.source),
    targetHandle: handleId('t', sides.target),
    type: 'routed',
    data: { route: o.route },
    selected: o.selected,
    label: o.label || undefined,
    labelStyle,
    labelShowBg: true,
    labelBgPadding: [4, 2],
    labelBgStyle: { fill: '#FFFFFF' },
    ariaLabel: o.ariaLabel,
    style: { stroke: color, strokeWidth: o.selected ? 3 : 2, strokeDasharray: o.look === 'declared' ? '2 5' : dashed ? '6 6' : undefined, opacity: o.dimmed ? 0.3 : 1 },
    markerEnd: { type: MarkerType.ArrowClosed, color, width: 14, height: 14 },
  } as Edge
}

const ARIA = {
  'controls.ariaLabel': 'Controles del mapa',
  'controls.zoomIn.ariaLabel': 'Acercar',
  'controls.zoomOut.ariaLabel': 'Alejar',
  'controls.fitView.ariaLabel': 'Ajustar a la vista',
  'controls.interactive.ariaLabel': 'Bloquear interacción',
  'node.a11yDescription.default': 'Pulsa Enter o Espacio para seleccionar el nodo y ver su detalle.',
  'edge.a11yDescription.default': 'Pulsa Enter o Espacio para seleccionar la conexión y ver su evidencia.',
}

const FIT_PAD = 20
// A drawing that almost fits at the readable zoom is shown whole, a little
// smaller, instead of with a sliver cut off.
const NEAR_FIT = 0.85
const CTRL_H = 44 // room for the zoom controls under the drawing
const FIT = { padding: { top: `${FIT_PAD}px`, left: `${FIT_PAD}px`, right: `${FIT_PAD}px`, bottom: `${CTRL_H}px` } as const, maxZoom: 1 }

/** Bounds of the drawing (nodes with a known size). */
function contentSize(nodes: Node[]): { w: number; h: number } | null {
  let x0 = Infinity, y0 = Infinity, x1 = -Infinity, y1 = -Infinity
  for (const n of nodes) {
    if (!n.width || !n.height) continue
    x0 = Math.min(x0, n.position.x); y0 = Math.min(y0, n.position.y)
    x1 = Math.max(x1, n.position.x + n.width); y1 = Math.max(y1, n.position.y + n.height)
  }
  return x1 > x0 ? { w: x1 - x0, h: y1 - y0 } : null
}

/**
 * Re-fits the view when the pane is resized (agent panel opened/closed, window
 * resize). With readableZoom, a drawing that would only fit with unreadable
 * text is shown at that zoom instead, centered on the focus node.
 */
function AutoFit({ readableZoom, focusId }: { readableZoom?: number; focusId?: string }) {
  const rf = useReactFlow()
  const w = useViewportStore((s) => s.width)
  const h = useViewportStore((s) => s.height)
  useEffect(() => {
    if (!w || !h) return
    void rf.fitView(FIT).then(() => {
      if (!readableZoom || rf.getZoom() >= readableZoom * NEAR_FIT) return
      const n = (focusId && rf.getNode(focusId)) || rf.getNodes()[0]
      if (!n) return
      const nw = n.measured?.width ?? n.width ?? 0
      const nh = n.measured?.height ?? n.height ?? 0
      // Center on the node only along the axis that does not fit, and never
      // past the ends of the drawing: no empty band beside it.
      const b = rf.getNodesBounds(rf.getNodes())
      const along = (lo: number, len: number, view: number, at: number) => {
        const half = view / readableZoom / 2
        return len <= 2 * half ? lo + len / 2 : Math.min(Math.max(at, lo + half - FIT_PAD), lo + len - half + FIT_PAD)
      }
      void rf.setCenter(along(b.x, b.width, w, n.position.x + nw / 2), along(b.y, b.height, h - CTRL_H, n.position.y + nh / 2), { zoom: readableZoom })
    })
  }, [rf, w, h, readableZoom, focusId])
  return null
}

/**
 * Read-only map canvas: dotted background, zoom/pan controls, no dragging.
 * Its height follows the drawing at the zoom that fits the available width.
 * Selection (click or Enter on a focused node/edge) is reported through onSelect.
 */
export function GraphCanvas({ nodes, edges, onSelectNode, onSelectEdge, label, minHeight = 320, maxHeight = 640, extraNodeTypes, readableZoom, focusId }: {
  nodes: Node[]; edges: Edge[]; label: string; minHeight?: number; maxHeight?: number
  /** never open below this zoom: center on focusId instead (large diagrams) */
  readableZoom?: number; focusId?: string
  onSelectNode: (id: string) => void; onSelectEdge?: (id: string) => void
  /** additional node renderers (must be a stable object) */
  extraNodeTypes?: NodeTypes
}) {
  const types = useMemo(() => (extraNodeTypes ? { ...nodeTypes, ...extraNodeTypes } : nodeTypes), [extraNodeTypes])
  const ref = useRef<HTMLDivElement>(null)
  const [width, setWidth] = useState(0)
  useLayoutEffect(() => {
    const el = ref.current
    if (!el || typeof ResizeObserver === 'undefined') return
    setWidth(el.clientWidth)
    const ro = new ResizeObserver((es) => setWidth(es[0]?.contentRect.width ?? 0))
    ro.observe(el)
    return () => ro.disconnect()
  }, [])
  const size = useMemo(() => contentSize(nodes), [nodes])
  const fit = size && width ? Math.min(1, (width - 2 * FIT_PAD) / size.w) : 1
  const scale = readableZoom && fit < readableZoom * NEAR_FIT ? readableZoom : fit
  const height = Math.round(Math.min(maxHeight, Math.max(minHeight, size ? size.h * scale + FIT_PAD + CTRL_H + 4 : minHeight)))
  const onNodesChange = useCallback<OnNodesChange>((ch) => {
    for (const c of ch.getByType('select')) if (c.selected) onSelectNode(c.id)
  }, [onSelectNode])
  const onEdgesChange = useCallback<OnEdgesChange>((ch) => {
    for (const c of ch.getByType('select')) if (c.selected) onSelectEdge?.(c.id)
  }, [onSelectEdge])
  return (
    <div ref={ref} className="gv-canvas" style={{ height }} role="region" aria-label={label}>
      <ReactFlow
        nodes={nodes}
        edges={edges}
        nodeTypes={types}
        edgeTypes={edgeTypes}
        onNodesChange={onNodesChange}
        onEdgesChange={onEdgesChange}
        onNodeClick={(_, n) => { if (n.selectable !== false) onSelectNode(n.id) }}
        onEdgeClick={(_, e) => onSelectEdge?.(e.id)}
        nodesDraggable={false}
        nodesConnectable={false}
        edgesReconnectable={false}
        elementsSelectable
        deleteKeyCode={null}
        selectionKeyCode={null}
        multiSelectionKeyCode={null}
        fitView
        fitViewOptions={FIT}
        minZoom={0.3}
        maxZoom={2}
        ariaLabelConfig={ARIA}
      >
        <Background variant={BackgroundVariant.Dots} gap={16} size={2} color="#E6E9EE" />
        <Controls showInteractive={false} position="bottom-left" orientation="horizontal" fitViewOptions={FIT} />
        <AutoFit readableZoom={readableZoom} focusId={focusId} />
      </ReactFlow>
      <GraphTextAlternative label={label} nodes={nodes} edges={edges} />
    </div>
  )
}

/** Screen-reader alternative to the drawing: the nodes and their connections as lists. */
const GraphTextAlternative = memo(function GraphTextAlternative({ label, nodes, edges }: { label: string; nodes: Node[]; edges: Edge[] }) {
  const name = (n?: Node) => (n ? String((n.data as { label?: unknown })?.label ?? n.id) : '')
  const byId = useMemo(() => new Map(nodes.map((n) => [n.id, n])), [nodes])
  const shown = nodes.filter((n) => n.selectable !== false && typeof (n.data as { label?: unknown })?.label === 'string')
  return (
    <div className="sr-only">
      <h3>{label}: {shown.length} elementos y {edges.length} conexiones</h3>
      <ul aria-label="Elementos">
        {shown.map((n) => <li key={n.id}>{`${n.ariaLabel ?? name(n)}.`}</li>)}
      </ul>
      <ul aria-label="Conexiones">
        {edges.map((e) => <li key={e.id}>{`${name(byId.get(e.source)) || e.source} → ${name(byId.get(e.target)) || e.target}${typeof e.label === 'string' && e.label ? ` (${e.label})` : ''}.`}</li>)}
      </ul>
    </div>
  )
})

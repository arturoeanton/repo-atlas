import type { ElkNode } from 'elkjs/lib/elk-api'
import { Position } from '@xyflow/react'

export interface XY { x: number; y: number }
export interface Box { x: number; y: number; w: number; h: number }
export interface Route { points: XY[]; label?: Box }
export interface LayoutEdge {
  id: string; from: string; to: string
  /** label text (placed along the route, avoiding overlaps) */
  label?: string
  mono?: boolean
  /** route is computed from→to but drawn to→from */
  reverse?: boolean
}
export interface Layout { boxes: Map<string, Box>; routes: Map<string, Route> }

// elkjs (~1.4 MB) is its own chunk, loaded with the first layout.
let elkP: Promise<{ layout: (g: ElkNode) => Promise<ElkNode> }> | undefined
const getElk = () => (elkP ??= import('elkjs/lib/elk.bundled.js').then((m) => new m.default()))

const MAX_LAYER_GAP = 280

export const labelWidth = (text: string, mono?: boolean) => Math.ceil(text.length * (mono ? 7.3 : 7) + 8)

const overlaps = (a: Box, b: Box) => a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h

/**
 * Label boxes along the routes: prefer the middle of a horizontal segment long enough for
 * the text, avoiding nodes and labels already placed.
 */
function placeLabels(routes: Map<string, Route>, edges: LayoutEdge[], nodes: Box[]) {
  const used: Box[] = []
  const order = edges.filter((e) => e.label && routes.has(e.id)).sort((a, b) => b.label!.length - a.label!.length)
  for (const e of order) {
    const pts = routes.get(e.id)!.points
    const w = labelWidth(e.label!, e.mono)
    const h = 16
    const cands: { box: Box; score: number }[] = []
    for (let i = 1; i < pts.length; i++) {
      const a = pts[i - 1]!, b = pts[i]!
      const len = Math.hypot(b.x - a.x, b.y - a.y)
      const horiz = Math.abs(a.y - b.y) < 1
      for (const t of [0.5, 0.35, 0.65, 0.2, 0.8]) {
        const cx = a.x + (b.x - a.x) * t, cy = a.y + (b.y - a.y) * t
        const fits = horiz ? len >= w + 8 : true
        cands.push({ box: { x: cx - w / 2, y: cy - h / 2, w, h }, score: (horiz ? 2 : 0) + (fits ? 4 : 0) + len / 1000 - Math.abs(t - 0.5) })
      }
    }
    cands.sort((x, y) => y.score - x.score)
    const free = cands.find((c) => !used.some((u) => overlaps(u, c.box)) && !nodes.some((n) => overlaps(n, c.box)))
    const pick = (free ?? cands[0])?.box
    if (pick) { used.push(pick); routes.get(e.id)!.label = pick }
  }
}

/**
 * Layered left-to-right layout with orthogonal edge routes (ELK).
 * Nodes that take part in no edge are left out so the caller can place them.
 */
export async function layeredLayout(nodes: { id: string; w: number; h: number }[], edges: LayoutEdge[], opts: { layerGap?: number; nodeGap?: number; direction?: 'RIGHT' | 'UP'; mergeEdges?: boolean } = {}): Promise<Layout> {
  const ids = new Set(nodes.map((n) => n.id))
  const used = new Set<string>()
  const es = edges.filter((e) => ids.has(e.from) && ids.has(e.to) && e.from !== e.to)
  for (const e of es) { used.add(e.from); used.add(e.to) }
  // The gap between layers holds the widest label, so none ends under a node.
  const horizontal = (opts.direction ?? 'RIGHT') === 'RIGHT'
  const widest = Math.max(0, ...es.map((e) => (e.label ? labelWidth(e.label, e.mono) : 0)))
  const layerGap = Math.max(opts.layerGap ?? 112, horizontal ? Math.min(widest + 48, MAX_LAYER_GAP) : 0)
  const graph: ElkNode = {
    id: 'root',
    layoutOptions: {
      'elk.algorithm': 'layered',
      'elk.direction': opts.direction ?? 'RIGHT',
      ...(opts.mergeEdges ? { 'elk.layered.mergeEdges': 'true' } : {}),
      'elk.layered.spacing.nodeNodeBetweenLayers': String(layerGap),
      'elk.spacing.nodeNode': String(opts.nodeGap ?? 88),
      'elk.spacing.edgeEdge': '14',
      'elk.spacing.edgeNode': '20',
      'elk.layered.spacing.edgeNodeBetweenLayers': '20',
      'elk.layered.spacing.edgeEdgeBetweenLayers': '14',
      'elk.layered.nodePlacement.strategy': 'BRANDES_KOEPF',
      'elk.layered.considerModelOrder.strategy': 'NODES_AND_EDGES',
      'elk.edgeRouting': 'ORTHOGONAL',
      'elk.padding': '[top=24,left=24,bottom=24,right=24]',
    },
    children: nodes.filter((n) => used.has(n.id)).map((n) => ({ id: n.id, width: n.w, height: n.h })),
    edges: es.map((e) => ({ id: e.id, sources: [e.from], targets: [e.to] })),
  }
  const out = await (await getElk()).layout(graph)
  const boxes = new Map<string, Box>()
  for (const c of out.children ?? []) boxes.set(c.id, { x: c.x ?? 0, y: c.y ?? 0, w: c.width ?? 0, h: c.height ?? 0 })
  const routes = new Map<string, Route>()
  const byId = new Map(es.map((e) => [e.id, e]))
  for (const e of out.edges ?? []) {
    const sec = e.sections?.[0]
    if (!sec) continue
    let points: XY[] = [sec.startPoint, ...(sec.bendPoints ?? []), sec.endPoint].map((p) => ({ x: p.x, y: p.y }))
    if (byId.get(e.id)?.reverse) points = points.reverse()
    routes.set(e.id, { points })
  }
  placeLabels(routes, es, [...boxes.values()])
  return { boxes, routes }
}

/** Orthogonal polyline with rounded corners. */
export function roundedPath(pts: XY[], r = 6): string {
  if (pts.length < 2) return ''
  let d = `M ${pts[0]!.x} ${pts[0]!.y}`
  for (let i = 1; i < pts.length - 1; i++) {
    const p = pts[i - 1]!, c = pts[i]!, n = pts[i + 1]!
    const d1 = Math.hypot(c.x - p.x, c.y - p.y), d2 = Math.hypot(n.x - c.x, n.y - c.y)
    const k = Math.min(r, d1 / 2, d2 / 2)
    if (k < 0.5) { d += ` L ${c.x} ${c.y}`; continue }
    const a = { x: c.x - ((c.x - p.x) / d1) * k, y: c.y - ((c.y - p.y) / d1) * k }
    const b = { x: c.x + ((n.x - c.x) / d2) * k, y: c.y + ((n.y - c.y) / d2) * k }
    d += ` L ${a.x} ${a.y} Q ${c.x} ${c.y} ${b.x} ${b.y}`
  }
  const last = pts[pts.length - 1]!
  return `${d} L ${last.x} ${last.y}`
}

/** Picks the sides an edge without a route should leave/enter, given both node boxes. */
export function pickSides(s: Box, t: Box): { source: Position; target: Position } {
  const dx = t.x + t.w / 2 - (s.x + s.w / 2)
  const dy = t.y + t.h / 2 - (s.y + s.h / 2)
  if (Math.abs(dy) >= (s.h + t.h) / 2) return dy < 0 ? { source: Position.Top, target: Position.Bottom } : { source: Position.Bottom, target: Position.Top }
  return dx > 0 ? { source: Position.Right, target: Position.Left } : { source: Position.Left, target: Position.Right }
}

/** Handle ids used by the card node: "s-top", "t-left"… */
export const handleId = (kind: 's' | 't', p: Position) => `${kind}-${p}`

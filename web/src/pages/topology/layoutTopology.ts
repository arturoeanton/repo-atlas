import type { Topology } from '../../api/types'
import { layeredLayout, type Box, type Layout, type LayoutEdge } from '../../components/graph/layout'

export const NODE_W = 176
export const NODE_H = 72
const NODE_W_MAX = 296
const GAP = 72

/**
 * Width of the cards of a graph: the usual one, or wider when a name would be cut
 * («PostgreSQL · orderingdb», «OrderProcessor»). One width for the whole graph keeps
 * the columns aligned.
 */
export function nodeWidth(nodes: { label: string; subtitle?: string; findings?: unknown[] }[]): number {
  let need = NODE_W
  for (const n of nodes) {
    const badge = n.findings?.length ? 34 : 0
    need = Math.max(need, Math.ceil(n.label.length * 7.9) + 56 + badge, Math.ceil((n.subtitle?.length ?? 0) * 6.5) + 56 + badge)
  }
  return Math.min(NODE_W_MAX, need)
}

/** Drawing direction: code dependencies go library → dependent (the API gives dependent → library). */
export const drawEnds = (e: { kind: string; from: string; to: string }): [string, string] => (e.kind === 'dep' ? [e.to, e.from] : [e.from, e.to])

/**
 * Left-to-right layout like the mock: callers → services → infra.
 * infra → repo edges (a consumer reading a topic) are routed reversed so infra stays on
 * the right of the services; code-only libraries go below their first dependent;
 * isolated nodes go below the first column.
 */
export async function layoutTopology(t: Topology): Promise<Layout> {
  const kind = new Map(t.nodes.map((n) => [n.id, n.kind]))
  const W = nodeWidth(t.nodes)
  // Code dependencies don't drive the layering (see below).
  const edges: LayoutEdge[] = t.edges.filter((e) => e.kind !== 'dep').map((e) => {
    const lbl = { label: e.label, mono: e.kind === 'async' && !!e.topics?.includes(e.label) }
    if (kind.get(e.from) === 'infra' && kind.get(e.to) === 'repo') return { id: e.id, from: e.to, to: e.from, reverse: true, ...lbl }
    return { id: e.id, from: e.from, to: e.to, ...lbl }
  })
  const layout = await layeredLayout(t.nodes.map((n) => ({ id: n.id, w: W, h: NODE_H })), edges, { layerGap: 120, nodeGap: GAP })
  const { boxes } = layout
  const colBottom = (x: number) => Math.max(-Infinity, ...[...boxes.values()].filter((b) => Math.abs(b.x - x) < W / 2).map((b) => b.y + b.h))

  // A library used only through code goes below its leftmost dependent (shared-contracts under api-gateway).
  for (let pass = 0; pass < 2; pass++) {
    for (const n of t.nodes) {
      if (boxes.has(n.id)) continue
      const deps = t.edges.filter((e) => e.kind === 'dep' && e.to === n.id).map((e) => boxes.get(e.from)).filter((b): b is Box => !!b)
      if (!deps.length) continue
      const x = Math.min(...deps.map((d) => d.x))
      boxes.set(n.id, { x, y: colBottom(x) + GAP, w: W, h: NODE_H })
    }
  }

  const rest = t.nodes.filter((n) => !boxes.has(n.id))
  if (!rest.length) return layout
  if (boxes.size === 0) {
    rest.forEach((n, i) => boxes.set(n.id, { x: 24 + (i % 4) * (W + 96), y: 24 + Math.floor(i / 4) * (NODE_H + GAP), w: W, h: NODE_H }))
    return layout
  }
  const all = [...boxes.values()]
  const x0 = Math.min(...all.map((b) => b.x))
  let y = Math.max(...all.filter((b: Box) => Math.abs(b.x - x0) < W / 2).map((b) => b.y + b.h)) + GAP
  for (const n of rest) {
    boxes.set(n.id, { x: x0, y, w: W, h: NODE_H })
    y += NODE_H + GAP
  }
  return layout
}

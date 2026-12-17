import type { GraphEdge, Topology } from '../../api/types'

/** An edge from a repo to the service its package client calls (declared, or read from the code). */
export const isClientEdge = (e: GraphEdge) => e.protocol === 'cliente'

/** Data stores of the topology: the ones the server lists, else every infra node a sync edge reaches. */
function storeIds(t: Topology): Set<string> {
  if (t.stores?.length) return new Set(t.stores.map((s) => s.id))
  return new Set(t.edges.filter((e) => e.kind === 'sync' && e.to.startsWith('infra:')).map((e) => e.to))
}

/** Whether there is a «Datos» view: the workspace has at least one data store. */
export function hasDataView(t: Topology): boolean {
  return storeIds(t).size > 0
}

/**
 * «Datos» view: where each service's data lives, one node per store. Only the
 * stores and the services that use them are drawn. A client edge A → G (G
 * being, say, a data gateway) becomes A → G's stores, labeled «vía G»: A's
 * data is there, though A never opens a connection to them.
 */
export function dataView(t: Topology): Topology {
  const stores = storeIds(t)
  const label = new Map(t.nodes.map((n) => [n.id, n.label]))
  const toStores = (repo: string) => t.edges.filter((x) => x.from === repo && x.kind === 'sync' && stores.has(x.to))
  const edges: GraphEdge[] = []
  for (const e of t.edges) {
    if (e.kind === 'sync' && stores.has(e.to)) { edges.push(e); continue }
    if (!isClientEdge(e)) continue
    for (const d of toStores(e.to)) {
      edges.push({
        ...e, id: `${e.id}~${d.to}`, to: d.to, protocol: d.protocol || 'SQL', label: `vía ${label.get(e.to) ?? e.to}`,
        routes: undefined, topics: undefined, evidence: [...e.evidence, ...d.evidence.slice(0, 2)],
      })
    }
  }
  const used = new Set(edges.flatMap((e) => [e.from, e.to]))
  return { ...t, nodes: t.nodes.filter((n) => used.has(n.id)), edges }
}

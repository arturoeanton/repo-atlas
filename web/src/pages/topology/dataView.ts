import type { GraphEdge, Topology } from '../../api/types'

/** An edge from a repo to the service its package client calls (declared, or read from the code). */
export const isClientEdge = (e: GraphEdge) => e.protocol === 'cliente'

const dbEdgesOf = (t: Topology, repo: string) => t.edges.filter((x) => x.from === repo && x.kind === 'sync' && x.to.startsWith('infra:'))

/** Whether the «Datos» view differs from «Red»: some client reaches a service that has a database. */
export function hasDataView(t: Topology): boolean {
  return t.edges.some((e) => isClientEdge(e) && dbEdgesOf(t, e.to).length > 0)
}

/**
 * «Datos» view: where each repo's data really lives. A client edge
 * A → G (G being, say, a data gateway) becomes A → G's databases, labeled
 * «vía G»; G keeps its own edges. «Red» is the topology as is.
 */
export function dataView(t: Topology): Topology {
  const label = new Map(t.nodes.map((n) => [n.id, n.label]))
  const edges: GraphEdge[] = []
  for (const e of t.edges) {
    const dbs = isClientEdge(e) ? dbEdgesOf(t, e.to) : []
    if (!dbs.length) { edges.push(e); continue }
    for (const d of dbs) {
      edges.push({
        ...e, id: `${e.id}~${d.to}`, to: d.to, protocol: 'SQL', label: `vía ${label.get(e.to) ?? e.to}`,
        routes: undefined, topics: undefined, evidence: [...e.evidence, ...d.evidence.slice(0, 2)],
      })
    }
  }
  // A node left with no edge to or from it in this view still shows (it is a service of the workspace).
  return { ...t, edges }
}

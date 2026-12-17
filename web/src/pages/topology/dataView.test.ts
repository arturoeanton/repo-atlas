import { describe, expect, it } from 'vitest'
import type { GraphEdge, GraphNode, Topology } from '../../api/types'
import { dataView, hasDataView } from './dataView'

const edge = (from: string, to: string, protocol: string, confidence: GraphEdge['confidence'] = 'alta', kind: GraphEdge['kind'] = 'sync'): GraphEdge =>
  ({ id: `${from}->${to}:${protocol}`, from, to, kind, protocol, label: protocol, confidence, evidence: [{ repo: 'x', path: `${from}.cs`, line: 1 }] })
const node = (id: string, kind: GraphNode['kind'], label: string): GraphNode => ({ id, kind, label, subtitle: '', inputs: [], outputs: [], evidence: [], findings: [] })

const topo: Topology = {
  nodes: [node('repo:catalog', 'repo', 'catalog'), node('repo:gw', 'repo', 'DataGateway'), node('repo:web', 'repo', 'web'),
    node('infra:postgres/@gw', 'infra', 'PostgreSQL'), node('infra:kafka', 'infra', 'Kafka'), node('ext:stripe', 'external', 'Stripe')],
  edges: [edge('repo:catalog', 'repo:gw', 'cliente', 'declarada'), edge('repo:gw', 'infra:postgres/@gw', 'SQL'),
    edge('repo:web', 'repo:catalog', 'HTTP'), edge('repo:gw', 'infra:kafka', 'Kafka', 'alta', 'async'), edge('repo:gw', 'ext:stripe', 'API')],
  stores: [{ id: 'infra:postgres/@gw', kind: 'postgres', label: 'PostgreSQL', users: [] }],
}

describe('dataView', () => {
  it('turns a client edge into the gateway stores, «vía» the gateway', () => {
    expect(hasDataView(topo)).toBe(true)
    const v = dataView(topo)
    const e = v.edges.find((x) => x.from === 'repo:catalog')!
    expect(e.to).toBe('infra:postgres/@gw')
    expect(e.label).toBe('vía DataGateway')
    expect(e.confidence).toBe('declarada')
    expect(v.edges.some((x) => x.from === 'repo:gw' && x.to === 'infra:postgres/@gw')).toBe(true)
  })

  it('draws only the stores and the services that use them', () => {
    const v = dataView(topo)
    expect(v.nodes.map((n) => n.id).sort()).toEqual(['infra:postgres/@gw', 'repo:catalog', 'repo:gw'])
    expect(v.edges).toHaveLength(2)
  })

  it('exists whenever the workspace has a store, with or without clients', () => {
    const t = { ...topo, edges: [edge('repo:gw', 'infra:postgres/@gw', 'SQL')] }
    expect(hasDataView(t)).toBe(true)
    expect(dataView(t).edges).toHaveLength(1)
    expect(hasDataView({ ...topo, stores: [], edges: [edge('repo:web', 'repo:catalog', 'HTTP')] })).toBe(false)
  })
})

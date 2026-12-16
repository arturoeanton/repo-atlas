import { describe, expect, it } from 'vitest'
import type { GraphEdge, Topology } from '../../api/types'
import { dataView, hasDataView } from './dataView'

const edge = (from: string, to: string, protocol: string, confidence: GraphEdge['confidence'] = 'alta'): GraphEdge =>
  ({ id: `${from}->${to}:${protocol}`, from, to, kind: 'sync', protocol, label: protocol, confidence, evidence: [{ repo: 'x', path: `${from}.cs`, line: 1 }] })

const topo: Topology = {
  nodes: [
    { id: 'repo:catalog', kind: 'repo', label: 'catalog', subtitle: '', inputs: [], outputs: [], evidence: [], findings: [] },
    { id: 'repo:gw', kind: 'repo', label: 'DataGateway', subtitle: '', inputs: [], outputs: [], evidence: [], findings: [] },
    { id: 'infra:postgres', kind: 'infra', label: 'PostgreSQL', subtitle: '', inputs: [], outputs: [], evidence: [], findings: [] },
  ],
  edges: [edge('repo:catalog', 'repo:gw', 'cliente', 'declarada'), edge('repo:gw', 'infra:postgres', 'SQL')],
}

describe('dataView', () => {
  it('turns a declared client edge into the gateway databases, «vía» the gateway', () => {
    expect(hasDataView(topo)).toBe(true)
    const v = dataView(topo)
    const e = v.edges.find((x) => x.from === 'repo:catalog')!
    expect(e.to).toBe('infra:postgres')
    expect(e.label).toBe('vía DataGateway')
    expect(e.confidence).toBe('declarada')
    expect(v.edges.some((x) => x.from === 'repo:gw' && x.to === 'infra:postgres')).toBe(true)
  })

  it('has nothing to show without a declared client', () => {
    const t = { ...topo, edges: [edge('repo:catalog', 'repo:gw', 'HTTP'), edge('repo:gw', 'infra:postgres', 'SQL')] }
    expect(hasDataView(t)).toBe(false)
    expect(dataView(t).edges).toEqual(t.edges)
  })
})

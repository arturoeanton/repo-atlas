import { describe, expect, it } from 'vitest'
import { NODE_W, nodeWidth } from './layoutTopology'

describe('nodeWidth', () => {
  it('keeps the usual width when every name fits', () => {
    expect(nodeWidth([{ label: 'api-gateway', subtitle: 'Go · servicio' }, { label: 'Kafka' }])).toBe(NODE_W)
  })
  it('widens the cards of a graph for a name that would be cut, up to a limit', () => {
    const w = nodeWidth([{ label: 'api' }, { label: 'PostgreSQL · orderingdb', subtitle: 'base de datos' }])
    expect(w).toBeGreaterThan(NODE_W)
    expect(w).toBeGreaterThanOrEqual(22 * 7.9 + 56)
    expect(nodeWidth([{ label: 'x'.repeat(200) }])).toBe(296)
  })
  it('leaves room for the findings badge', () => {
    const plain = nodeWidth([{ label: 'OrderProcessorService' }])
    expect(nodeWidth([{ label: 'OrderProcessorService', findings: [{}] }])).toBeGreaterThan(plain)
  })
})

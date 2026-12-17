import { describe, expect, it } from 'vitest'
import { labelWidth, layeredLayout } from './layout'

const overlaps = (a: { x: number; y: number; w: number; h: number }, b: typeof a) => a.x < b.x + b.w && b.x < a.x + a.w && a.y < b.y + b.h && b.y < a.y + a.h

describe('layeredLayout', () => {
  it('leaves room between layers for the widest label, so none ends under a node', async () => {
    const label = 'SQL · invoices, scores, customers'
    const nodes = ['api', 'db', 'cache'].map((id) => ({ id, w: 168, h: 52 }))
    const l = await layeredLayout(nodes, [
      { id: 'e1', from: 'api', to: 'db', label },
      { id: 'e2', from: 'api', to: 'cache', label: 'GET, SET' },
    ], { layerGap: 120 })
    const api = l.boxes.get('api')!, db = l.boxes.get('db')!
    expect(db.x - (api.x + api.w)).toBeGreaterThanOrEqual(labelWidth(label))
    for (const r of l.routes.values()) {
      expect(r.label).toBeDefined()
      for (const b of l.boxes.values()) expect(overlaps(r.label!, b)).toBe(false)
    }
  })
  it('keeps the gap it was given when labels are short, and caps it for huge ones', async () => {
    const nodes = ['a', 'b'].map((id) => ({ id, w: 100, h: 40 }))
    const short = await layeredLayout(nodes, [{ id: 'e', from: 'a', to: 'b', label: 'HTTP' }], { layerGap: 120 })
    expect(short.boxes.get('b')!.x - short.boxes.get('a')!.x - 100).toBe(120)
    const huge = await layeredLayout(nodes, [{ id: 'e', from: 'a', to: 'b', label: 'x'.repeat(300) }], { layerGap: 120 })
    expect(huge.boxes.get('b')!.x - huge.boxes.get('a')!.x - 100).toBe(280)
  })
})

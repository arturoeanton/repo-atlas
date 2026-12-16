import type { Monorepo, Package } from '../../api/types'
import type { Box } from '../../components/graph/layout'

export const PKG_W = 200
export const PKG_H = 64
const BAND_H = 96
const BAND_STEP = 160
const TOP = 24
const LEFT = 16
const LABEL_W = 144

export interface Band { id: string; label: string; detail: string; box: Box; labelAt: { x: number; y: number }; labelW: number }
export interface PackagesLayout { bands: Band[]; boxes: Map<string, Box>; row: Map<string, number>; col: Map<string, number> }

/**
 * Layer bands as in the mock (apps/ · packages/ · go.work), top to bottom.
 * Layers are ordered so a layer comes right after the layers that import it (DFS over the
 * layer graph); inside a band packages are ordered by the position of what they connect to,
 * a library used only inside its band sits between its dependents, orphans go last.
 */
export function layoutPackages(m: Monorepo): PackagesLayout {
  const pkgs = m.packages
  const layerOf = new Map(pkgs.map((p) => [p.id, p.layer]))
  const layers = [...m.layers]
  for (const p of pkgs) if (!layers.some((l) => l.id === p.layer)) layers.push({ id: p.layer, label: p.layer, detail: '' })

  // Layer order.
  const parents = new Map<string, Set<string>>(layers.map((l) => [l.id, new Set()]))
  const children = new Map<string, Set<string>>(layers.map((l) => [l.id, new Set()]))
  for (const e of m.edges) {
    const a = layerOf.get(e.from), b = layerOf.get(e.to)
    if (!a || !b || a === b) continue
    children.get(a)?.add(b); parents.get(b)?.add(a)
  }
  const order: string[] = []
  const seen = new Set<string>()
  const visit = (id: string) => {
    if (seen.has(id)) return
    seen.add(id); order.push(id)
    for (const l of layers) if (children.get(id)?.has(l.id) && [...(parents.get(l.id) ?? [])].every((p) => seen.has(p))) visit(l.id)
  }
  for (const l of layers) if (!parents.get(l.id)?.size) visit(l.id)
  for (const l of layers) visit(l.id)
  const used = order.filter((id) => pkgs.some((p) => p.layer === id))

  // Order inside each band.
  const idx = new Map<string, number>()
  const rows: Package[][] = []
  const neighbors = (id: string) => m.edges.flatMap((e) => (e.from === id ? [e.to] : e.to === id ? [e.from] : []))
  used.forEach((layer, li) => {
    let row = pkgs.filter((p) => p.layer === layer)
    row.forEach((p, i) => idx.set(p.id, i))
    const above = new Set(used.slice(0, li))
    const key = new Map(row.map((p, i) => {
      const ns = neighbors(p.id).filter((n) => above.has(layerOf.get(n) ?? ''))
      return [p.id, ns.length ? ns.reduce((s, n) => s + (idx.get(n) ?? 0), 0) / ns.length : i] as const
    }))
    const lonely = (p: Package) => neighbors(p.id).length === 0
    row = [...row].sort((a, b) => Number(lonely(a)) - Number(lonely(b)) || key.get(a.id)! - key.get(b.id)!)
    // A library used only within its band goes between its dependents.
    for (const lib of [...row]) {
      const ns = neighbors(lib.id)
      if (!ns.length || ns.some((n) => layerOf.get(n) !== layer)) continue
      const deps = m.edges.filter((e) => e.to === lib.id).map((e) => e.from)
      if (deps.length < 2) continue
      const rest = row.filter((p) => p.id !== lib.id)
      const pos = deps.map((d) => rest.findIndex((p) => p.id === d)).filter((i) => i >= 0)
      if (pos.length < 2) continue
      rest.splice(Math.ceil(pos.reduce((s, i) => s + i, 0) / pos.length + 0.01), 0, lib)
      row = rest
    }
    row.forEach((p, i) => idx.set(p.id, i))
    rows.push(row)
  })

  const cols = Math.max(1, ...rows.map((r) => r.length))
  const COL = cols > 3 ? 232 : 280 // mock spacing; tighter when a band has many packages
  const labelX = LEFT + 16 + (cols - 1) * COL + PKG_W + 32
  const bandW = labelX + LABEL_W + 16 - LEFT
  const boxes = new Map<string, Box>()
  const row = new Map<string, number>()
  const col = new Map<string, number>()
  const bands: Band[] = used.map((id, i) => {
    const l = layers.find((x) => x.id === id)!
    const y = TOP + i * BAND_STEP
    rows[i]!.forEach((p, j) => {
      boxes.set(p.id, { x: LEFT + 16 + j * COL, y: y + 16, w: PKG_W, h: PKG_H })
      row.set(p.id, i); col.set(p.id, j)
    })
    return { id, label: l.label, detail: l.detail, box: { x: LEFT, y, w: bandW, h: BAND_H }, labelAt: { x: labelX, y: y + 14 }, labelW: LABEL_W }
  })
  return { bands, boxes, row, col }
}

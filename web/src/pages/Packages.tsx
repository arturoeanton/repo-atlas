import { useCallback, useMemo, useState } from 'react'
import { Link, useLocation, useParams } from 'react-router-dom'
import { Position, type Edge, type Node } from '@xyflow/react'
import { usePackages } from '../api/client'
import type { Monorepo, PackagesResponse } from '../api/types'
import { WorkspaceLayout } from '../components/WorkspaceLayout'
import { useHighlights } from '../components/Highlight'
import { EDGE_COLORS, GraphCanvas, makeEdge, type BandData, type BandLabelData, type CardData } from '../components/graph/GraphCanvas'
import { HighlightLegend, LineLegend } from '../components/graph/parts'
import { ago, langColor } from '../lib'
import { layoutPackages, PKG_H, PKG_W } from './packages/layoutPackages'
import { PackagesPanel } from './packages/PackagesPanel'
import { Loading, QueryError } from '../components/Status'

function subtitleOf(d?: PackagesResponse): string | undefined {
  if (!d) return undefined
  const m = d.monorepo
  if (!m) return `${d.kind || 'Repositorio'} · análisis ${ago(d.analyzed_at)}`
  return ['Monorepo', m.tools.join(' + ') || undefined, `${m.packages.length} paquetes`, `análisis ${ago(d.analyzed_at)}`].filter(Boolean).join(' · ')
}

function PackageGraph({ m, selected, onSelect }: { m: Monorepo; selected?: string; onSelect: (id: string) => void }) {
  const { highlights, roleOf, setHighlights } = useHighlights()
  const layout = useMemo(() => layoutPackages(m), [m])
  const hlIds = useMemo(() => new Set(highlights.flatMap((h) => h.ids).filter((id) => m.packages.some((p) => p.id === id))), [highlights, m])
  const hasHL = hlIds.size > 0
  const role = useCallback((id: string) => (hasHL ? roleOf(id) : undefined), [hasHL, roleOf])

  const nodes = useMemo<Node[]>(() => {
    const out: Node[] = []
    for (const b of layout.bands) {
      out.push({ id: `band:${b.id}`, type: 'band', position: { x: b.box.x, y: b.box.y }, data: { w: b.box.w, h: b.box.h } satisfies BandData, width: b.box.w, height: b.box.h, selectable: false, focusable: false, zIndex: -1, ariaRole: 'presentation' })
      out.push({ id: `label:${b.id}`, type: 'bandLabel', position: b.labelAt, data: { label: b.label, detail: b.detail, w: b.labelW } satisfies BandLabelData, selectable: false, focusable: false, ariaRole: 'note', ariaLabel: `Capa ${b.label}${b.detail ? `: ${b.detail}` : ''}` })
    }
    for (const p of m.packages) {
      const box = layout.boxes.get(p.id)
      if (!box) continue
      const r = role(p.id)
      const d: CardData = {
        label: p.dir, subtitle: p.framework || p.lang, color: langColor(p.lang), selected: p.id === selected,
        role: r, dimmed: hasHL && !r, w: PKG_W, h: PKG_H,
      }
      out.push({ id: p.id, type: 'card', position: { x: box.x, y: box.y }, data: d, width: PKG_W, height: PKG_H, ariaLabel: `${p.dir}, ${p.framework || p.lang}` })
    }
    return out
  }, [layout, m, selected, role, hasHL])

  const edges = useMemo<Edge[]>(() => m.edges.filter((e) => layout.boxes.has(e.from) && layout.boxes.has(e.to)).map((e) => {
    // As in the mock: arrow from the importing package to the imported one.
    const source = e.from, target = e.to
    const sameRow = layout.row.get(source) === layout.row.get(target)
    const apart = Math.abs((layout.col.get(source) ?? 0) - (layout.col.get(target) ?? 0)) > 1
    return makeEdge({
      id: `${e.from}->${e.to}`, source, target, boxes: layout.boxes, look: e.violation ? 'violation' : 'dep',
      label: e.violation ? 'límite violado' : undefined,
      // Inside a band, skip over the packages in between by going under them.
      sides: sameRow && apart ? { source: Position.Bottom, target: Position.Bottom } : undefined,
      ariaLabel: `${e.from} importa ${e.to}${e.violation ? ' (límite violado)' : ''}`,
      dimmed: hasHL && !(roleOf(e.from) && roleOf(e.to)),
    })
  }), [m, layout, hasHL, roleOf])

  const hasViolations = m.edges.some((e) => e.violation)
  return (
    <section className="gv-card" aria-label="Grafo de paquetes">
      <div className="gv-card-head">
        <div className="gv-card-title">
          <h2>Grafo de paquetes</h2>
          <span>{hasHL ? `${hlIds.size} ${hlIds.size === 1 ? 'paquete resaltado' : 'paquetes resaltados'} por el agente` : `${m.packages.length} paquetes · ${m.edges.length} dependencias internas`}</span>
        </div>
        {hasHL ? <HighlightLegend onClear={() => setHighlights([])} /> : (
          <div className="gv-legend">
            <LineLegend color={EDGE_COLORS.dep} dashed>Importa</LineLegend>
            {hasViolations && <LineLegend color={EDGE_COLORS.violation} dashed>Límite violado</LineLegend>}
          </div>
        )}
      </div>
      {m.packages.length
        ? <GraphCanvas nodes={nodes} edges={edges} label="Paquetes del monorepo por capa" onSelectNode={onSelect} />
        : <div className="empty">No se encontraron paquetes en el workspace.</div>}
    </section>
  )
}

function PackagesView({ repo, slug, data, error, selected, onSelect }: { repo: string; slug: string; data?: PackagesResponse; error?: Error | null; selected?: string; onSelect: (id?: string) => void }) {
  if (error) return <QueryError error={error} what="los paquetes" />
  if (!data) return <Loading label="Cargando paquetes…" />
  const m = data.monorepo
  if (!m) {
    return (
      <div className="card card-pad" style={{ display: 'flex', flexDirection: 'column', gap: 12, alignItems: 'flex-start' }}>
        <h2 className="card-title">{repo} no es un monorepo</h2>
        <p className="card-sub" style={{ fontSize: 14, lineHeight: '20px' }}>
          No se detectó ninguna herramienta de workspace (por ejemplo <code>go.work</code>, <code>pnpm-workspace.yaml</code> o <code>turbo.json</code>), así que no hay grafo de paquetes que mostrar.
        </p>
        <Link className="btn" to={`/w/${slug}/topology`}>Ver topología de servicios</Link>
      </div>
    )
  }
  const pkg = selected ? m.packages.find((p) => p.id === selected) : undefined
  return (
    <div className="gv-split">
      <PackageGraph m={m} selected={selected} onSelect={onSelect} />
      <PackagesPanel m={m} repo={data.repo?.name ?? repo} slug={slug} selected={pkg} onSelect={onSelect} />
    </div>
  )
}

export default function PackagesPage() {
  const { repo = '' } = useParams()
  const location = useLocation()
  const wsSlug = new URLSearchParams(location.search).get('ws') ?? undefined
  const [selected, setSelected] = useState<string>()
  const onSelect = useCallback((id?: string) => setSelected(id), [])
  const pk = usePackages(repo)
  return (
    <WorkspaceLayout
      title={repo}
      heading={repo}
      crumb={repo}
      subtitle={subtitleOf(pk.data)}
      workspaceSlug={wsSlug}
      exportView={{ view: 'packages', params: { id: repo } }}
      agent={{ view: 'packages', node: selected, onSelectNode: onSelect }}
    >
      {(ws) => <PackagesView repo={repo} slug={ws.slug} data={pk.data} error={pk.error as Error | null} selected={selected} onSelect={onSelect} />}
    </WorkspaceLayout>
  )
}

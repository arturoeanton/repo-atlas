import { Link } from 'react-router-dom'
import type { Monorepo, Package } from '../../api/types'
import { CodeRef } from '../../components/FileViewer'
import { Icon } from '../../components/Icon'
import { EvidenceList, Field, FindingList } from '../../components/graph/parts'
import { langColor } from '../../lib'

const pct = (n: number) => `${Math.round(n)} %`

function PkgButtons({ ids, onSelect }: { ids: string[]; onSelect: (id: string) => void }) {
  if (!ids.length) return null
  return (
    <>
      {ids.map((id, i) => (
        <span key={id}>{i > 0 && ', '}<button type="button" className="gv-link-btn mono" style={{ fontSize: 13 }} onClick={() => onSelect(id)}>{id}</button></span>
      ))}
    </>
  )
}

/** Detail of the selected package. */
function Selected({ pkg, m, repo, onSelect, onClear }: { pkg: Package; m: Monorepo; repo: string; onSelect: (id: string) => void; onClear: () => void }) {
  const out = m.edges.filter((e) => e.from === pkg.id)
  const inc = m.edges.filter((e) => e.to === pkg.id)
  const findings = (m.findings ?? m.violations ?? []).filter((f) => f.node_id === pkg.id)
  const evidence = out.flatMap((e) => e.evidence ?? [])
  return (
    <>
      <div className="gv-wide" style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
        <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
          <p className="gv-eyebrow">Seleccionado</p>
          <button type="button" className="icon-btn" aria-label="Quitar selección" onClick={onClear}><Icon name="close" size={14} /></button>
        </div>
        <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
          <h2 className="gv-title">{pkg.dir}</h2>
          <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6, fontSize: 13 }}>
            <span aria-hidden="true" className="lang-dot" style={{ background: langColor(pkg.lang) }} />
            {[pkg.lang, pkg.framework].filter(Boolean).join(' · ') || '—'}
          </span>
        </div>
      </div>
      <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
        <Field label="Nombre"><code>{pkg.name}</code></Field>
        <Field label="Manifiesto">{pkg.manifest ? <CodeRef repo={repo} path={pkg.manifest} label={pkg.manifest} /> : undefined}</Field>
        <Field label="Depende de"><PkgButtons ids={out.map((e) => e.to)} onSelect={onSelect} /></Field>
        <Field label="Usado por"><PkgButtons ids={inc.map((e) => e.from)} onSelect={onSelect} /></Field>
      </div>
      <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
        <p className="gv-eyebrow">Evidencia de imports</p>
        <EvidenceList items={evidence} />
        {findings.length > 0 && <FindingList findings={findings} />}
      </div>
      <div className="gv-sep gv-wide" />
    </>
  )
}

export function PackagesPanel({ m, repo, slug, selected, onSelect }: { m: Monorepo; repo: string; slug: string; selected?: Package; onSelect: (id?: string) => void }) {
  const langs = (m.languages ?? []).filter((l) => l.pct > 0)
  const cycles = m.cycles ?? []
  const orphans = m.orphans ?? []
  const findings = m.findings ?? m.violations ?? []
  return (
    <aside className="gv-aside" aria-label="Resumen del monorepo">
      <div className="gv-aside-body">
        {selected && <Selected pkg={selected} m={m} repo={repo} onSelect={onSelect} onClear={() => onSelect(undefined)} />}
        <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
          <p className="gv-eyebrow">Workspace detectado</p>
          <div className="gv-chips">
            {m.tool_files.length ? m.tool_files.map((f) => <code key={f}>{f}</code>) : <span className="muted">—</span>}
          </div>
          {langs.length > 0 && (
            <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
              <div className="gv-langbar" role="img" aria-label={`Lenguajes: ${langs.map((l) => `${l.name} ${pct(l.pct)}`).join(', ')}`}>
                {langs.map((l) => <span key={l.name} style={{ width: `${l.pct}%`, background: langColor(l.name) }} />)}
              </div>
              <div className="gv-langs">
                {langs.map((l) => <span key={l.name}><span aria-hidden="true" className="lang-dot" style={{ background: langColor(l.name) }} />{l.name} {pct(l.pct)}</span>)}
              </div>
            </div>
          )}
          <div className="gv-row"><span>Paquetes</span><span>{m.packages.length}</span></div>
          <div className="gv-row"><span>Ciclos de dependencia</span><span>{cycles.length}</span></div>
          <div className="gv-row"><span>Paquetes huérfanos</span><span>{orphans.length}</span></div>
          <div className="gv-row"><span>Límites violados</span><span>{m.violations?.length ?? 0}</span></div>
          {cycles.length > 0 && (
            <Field label="Ciclos">
              {cycles.map((c, i) => <code key={i} style={{ display: 'block', fontSize: 12 }}>{[...c, c[0]].join(' → ')}</code>)}
            </Field>
          )}
          {orphans.length > 0 && <Field label="Huérfanos"><PkgButtons ids={orphans} onSelect={onSelect} /></Field>}
        </div>
        <div className="gv-sep" />
        <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
          <p className="gv-eyebrow">Hallazgos</p>
          {findings.length ? <FindingList findings={findings} max={4} /> : <span className="muted" style={{ fontSize: 13 }}>Sin hallazgos en el grafo de paquetes.</span>}
          <div className="gv-actions">
            <Link className="btn" to={`/w/${slug}/topology`}><span>Ver topología de servicios</span></Link>
          </div>
        </div>
      </div>
    </aside>
  )
}

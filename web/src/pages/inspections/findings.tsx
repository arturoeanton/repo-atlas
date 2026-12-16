import { useEffect, useMemo, useState, type KeyboardEvent } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import type { Evidence, Inspection, InspectionFinding, InspectionKind, Severity } from '../../api/types'
import { CodeRef } from '../../components/FileViewer'
import { EvidenceList, SeverityBadge } from '../../components/graph/parts'
import { Icon } from '../../components/Icon'
import { Pill, Section } from '../theory/ui'
import { FixBlock } from './FixBlock'
import { askQuestion, matchesText, sortInspectionFindings } from './labels'
import type { Filters } from './summary'

/** Rows rendered per page: 1,000+ findings stay fast (the list grows on demand). */
export const PAGE_SIZE = 100

/** ↑/↓ (or j/k) move between findings, Home/End jump; Enter/Space open (native button). */
function onListKey(e: KeyboardEvent<HTMLUListElement>) {
  const keys = ['ArrowDown', 'ArrowUp', 'j', 'k', 'Home', 'End']
  if (!keys.includes(e.key) || e.altKey || e.ctrlKey || e.metaKey) return
  const target = e.target as HTMLElement
  if (!target.classList.contains('in-f-toggle')) return
  const all = Array.from(e.currentTarget.querySelectorAll<HTMLButtonElement>('.in-f-toggle'))
  const i = all.indexOf(target as HTMLButtonElement)
  if (i < 0) return
  const next = e.key === 'Home' ? 0 : e.key === 'End' ? all.length - 1
    : e.key === 'ArrowDown' || e.key === 'j' ? Math.min(all.length - 1, i + 1) : Math.max(0, i - 1)
  e.preventDefault()
  all[next]?.focus()
}

const SEG: [Filters['severity'], string][] = [['', 'Todas'], ['alto', 'Alto'], ['medio', 'Medio'], ['bajo', 'Bajo']]

/** Evidence snippet with line numbers (from evidence.line), the flagged lines highlighted. */
function Snippet({ e }: { e: Evidence }) {
  if (!e.snippet) return null
  const lines = e.snippet.replace(/\r/g, '').replace(/\n$/, '').split('\n')
  const start = e.line ?? 0
  const end = e.line_end ?? start
  return (
    <pre className="code-view in-snippet" tabIndex={0} aria-label={`Fragmento de ${e.path}`}>
      {lines.map((l, i) => {
        const n = start ? start + i : 0
        return (
          <span key={i} className={n && n >= start && n <= end ? 'hl' : undefined} style={{ display: 'block' }}>
            {n ? <span className="ln">{n}</span> : null}{l}{'\n'}
          </span>
        )
      })}
    </pre>
  )
}

function FindingDetail({ f, kind, slug, rid, id }: { f: InspectionFinding; kind: InspectionKind; slug: string; rid: number; id: string }) {
  const ask = `/w/${encodeURIComponent(slug)}/topology?${new URLSearchParams({ ask: askQuestion(f, kind) })}`
  return (
    <div className="in-detail" id={id}>
      <div className="in-detail-text">
        <p className="in-p">{f.description || '—'}</p>
        {kind === 'security' && (
          <div className="in-callout in-callout-danger">
            <h4 className="in-h4">Cómo lo explotaría un atacante</h4>
            <p className="in-p">{f.attack || '—'}</p>
          </div>
        )}
        <div className="in-callout in-callout-ok">
          <h4 className="in-h4">Arreglo sugerido (reglas)</h4>
          <p className="in-p">{f.fix_hint || '—'}</p>
        </div>
      </div>
      <div className="in-detail-code">
        <div className="in-ev-head">
          <h4 className="in-h4">Evidencia</h4>
          {f.evidence.path && <CodeRef repo={f.evidence.repo || f.repo} path={f.evidence.path} line={f.evidence.line} lineEnd={f.evidence.line_end} full />}
        </div>
        {f.evidence.snippet ? <Snippet e={{ ...f.evidence, repo: f.evidence.repo || f.repo }} /> : <p className="ra-note">Sin fragmento: abre el archivo para ver el código.</p>}
        <div className="in-kv">
          <span>Función</span><span className="mono">{f.function || '—'}</span>
          <span>Regla</span><span className="mono">{f.rule || '—'}</span>
        </div>
        {f.related.length > 0 && (
          <div className="in-related">
            <h4 className="in-h4">Evidencia relacionada</h4>
            <EvidenceList items={f.related} />
          </div>
        )}
        <Link className="gv-link-btn in-ask" to={ask}><Icon name="sparkle" />Preguntar al agente</Link>
      </div>
      <div className="in-detail-wide">
        <FixBlock slug={slug} rid={rid} findingId={f.id} />
      </div>
    </div>
  )
}

function FindingRow({ f, kind, slug, rid, catLabel, open, onToggle }: {
  f: InspectionFinding; kind: InspectionKind; slug: string; rid: number; catLabel: string; open: boolean; onToggle: () => void
}) {
  const detailId = `fd-${f.id.replace(/[^A-Za-z0-9_-]/g, '_')}`
  return (
    <li className={`in-f${open ? ' is-open' : ''}`} data-finding={f.id}>
      <div className="in-f-head">
        <SeverityBadge severity={f.severity} />
        <div className="in-f-main">
          <button type="button" className="in-f-toggle" aria-expanded={open} aria-controls={open ? detailId : undefined} onClick={onToggle}>
            <span className="in-chev" aria-hidden="true"><Icon name="chevron" /></span>
            <span className="in-f-title">{f.title}</span>
          </button>
          <div className="in-f-meta">
            <Pill tone="neutral">{catLabel}</Pill>
            <span className="in-conf">confianza {f.confidence || '—'}</span>
            {f.cwe && <span className="chip mono" title="Common Weakness Enumeration">{f.cwe}</span>}
            {f.owasp && <span className="chip" title="OWASP Top 10">{f.owasp}</span>}
            <span className="in-f-repo">{f.repo}</span>
            {f.evidence.path && <span className="ra-path-sm"><CodeRef repo={f.evidence.repo || f.repo} path={f.evidence.path} line={f.evidence.line} lineEnd={f.evidence.line_end} /></span>}
            {f.entry && <span className="in-entry">alcanzable desde <span className="mono">{f.entry}</span></span>}
          </div>
        </div>
      </div>
      {open && <FindingDetail f={f} kind={kind} slug={slug} rid={rid} id={detailId} />}
    </li>
  )
}

export function FindingsSection({ insp, slug, rid, filters, onFilter }: {
  insp: Inspection; slug: string; rid: number; filters: Filters; onFilter: (f: Partial<Filters>) => void
}) {
  // Deep link: ?f=<finding id> opens (and scrolls to) that finding.
  const [sp, setSp] = useSearchParams()
  const linked = sp.get('f') ?? ''
  const [open, setOpen] = useState<Set<string>>(() => new Set(linked ? [linked] : []))
  const sorted = useMemo(() => sortInspectionFindings(insp.findings), [insp])
  const cats = useMemo(() => {
    const ids = [...new Set([...insp.categories.map((c) => c.id), ...insp.findings.map((f) => f.category)])]
    return ids.map((id) => ({ id, label: insp.categories.find((c) => c.id === id)?.label ?? insp.summary.by_category.find((c) => c.id === id)?.label ?? id }))
  }, [insp])
  const catLabel = (id: string) => cats.find((c) => c.id === id)?.label ?? id
  const repos = useMemo(() => [...new Set(insp.findings.map((f) => f.repo))].sort(), [insp])
  const needle = filters.text.trim().toLowerCase()
  const rows = useMemo(() => sorted.filter((f) => (!filters.severity || f.severity === filters.severity) && (!filters.category || f.category === filters.category)
    && (!filters.repo || f.repo === filters.repo) && matchesText(f, needle)), [sorted, filters.severity, filters.category, filters.repo, needle])
  const [shown, setShown] = useState(PAGE_SIZE)
  useEffect(() => setShown(PAGE_SIZE), [filters.severity, filters.category, filters.repo, needle])
  const visible = rows.length > shown ? rows.slice(0, shown) : rows
  const toggle = (id: string) => {
    const opening = !open.has(id)
    setOpen((s) => { const n = new Set(s); if (n.has(id)) n.delete(id); else n.add(id); return n })
    setSp((p) => { const n = new URLSearchParams(p); if (opening) n.set('f', id); else if (n.get('f') === id) n.delete('f'); return n }, { replace: true })
  }
  // A linked finding beyond the first page: show enough rows to include it, then scroll to it once.
  const linkedAt = linked ? rows.findIndex((f) => f.id === linked) : -1
  useEffect(() => { if (linkedAt >= PAGE_SIZE) setShown((n) => Math.max(n, linkedAt + 1)) }, [linkedAt])
  useEffect(() => {
    if (!linked) return
    const el = document.querySelector<HTMLElement>(`[data-finding="${typeof CSS !== 'undefined' && CSS.escape ? CSS.escape(linked) : linked.replace(/["\\]/g, '')}"]`)
    if (el && typeof el.scrollIntoView === 'function') el.scrollIntoView({ block: 'center' })
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [linked && shown > linkedAt])
  const any = !!(filters.severity || filters.category || filters.repo || filters.text)
  return (
    <Section title="Hallazgos" aside={`${rows.length} de ${insp.findings.length}`} labelledBy="in-findings">
      <div className="in-filters">
        <div className="ra-seg" role="group" aria-label="Filtrar por severidad">
          {SEG.map(([v, l]) => <button key={v} type="button" aria-pressed={filters.severity === v} onClick={() => onFilter({ severity: v as '' | Severity })}>{l}</button>)}
        </div>
        <label className="ra-select">
          Categoría
          <select value={filters.category} onChange={(e) => onFilter({ category: e.target.value })} aria-label="Filtrar por categoría">
            <option value="">Todas</option>
            {cats.map((c) => <option key={c.id} value={c.id}>{c.label}</option>)}
          </select>
        </label>
        <label className="ra-select">
          Repo
          <select value={filters.repo} onChange={(e) => onFilter({ repo: e.target.value })} aria-label="Filtrar por repo">
            <option value="">Todos</option>
            {repos.map((r) => <option key={r} value={r}>{r}</option>)}
          </select>
        </label>
        <input className="ra-input in-search" type="search" placeholder="Buscar título, archivo, función, CWE…" aria-label="Buscar en los hallazgos" value={filters.text} onChange={(e) => onFilter({ text: e.target.value })} />
        {any && <button type="button" className="gv-link-btn" onClick={() => onFilter({ severity: '', category: '', repo: '', text: '' })}>Quitar filtros</button>}
      </div>
      {rows.length
        ? (
          <>
            <ul className="in-flist" onKeyDown={onListKey} aria-label="Hallazgos (flechas o j/k para moverse, Enter para abrir)">
              {visible.map((f) => (
                <FindingRow key={f.id} f={f} kind={insp.kind} slug={slug} rid={rid} catLabel={catLabel(f.category)} open={open.has(f.id)} onToggle={() => toggle(f.id)} />
              ))}
            </ul>
            {rows.length > visible.length && (
              <div className="in-more">
                <span className="ra-note">Mostrando {visible.length} de {rows.length}</span>
                <button type="button" className="btn btn-sm" onClick={() => setShown((n) => n + PAGE_SIZE)}>
                  Mostrar {Math.min(PAGE_SIZE, rows.length - visible.length)} más
                </button>
              </div>
            )}
          </>
        )
        : <p className="ra-note">Ningún hallazgo coincide con los filtros.</p>}
    </Section>
  )
}

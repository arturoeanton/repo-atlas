import { useCallback, useMemo } from 'react'
import { useParams, useSearchParams } from 'react-router-dom'
import { ApiError, useQuality, useSecurity, useWorkspace } from '../../api/client'
import type { Inspection, InspectionKind, WorkspaceInfo } from '../../api/types'
import { WorkspaceLayout } from '../../components/WorkspaceLayout'
import { Icon } from '../../components/Icon'
import { Loading } from '../theory/ui'
import { FindingsSection } from './findings'
import { KIND_TEXT } from './labels'
import { AttackSurfaceSection, CategoryBars, RepoTable, SummaryCards, type Filters } from './summary'
import './inspections.css'
import { QueryError } from '../../components/Status'

const useInspection = (kind: InspectionKind, slug: string, rid?: number) => {
  // Both hooks are called; only the enabled one fetches (rid undefined disables the other).
  const sec = useSecurity(slug, kind === 'security' ? rid : undefined)
  const qual = useQuality(slug, kind === 'quality' ? rid : undefined)
  return kind === 'security' ? sec : qual
}

/** Shared page for «Seguridad» and «Calidad»: summary, (attack surface), filterable findings and AI fixes. */
export function InspectionPage({ kind }: { kind: InspectionKind }) {
  const { workspace = '' } = useParams()
  const ws = useWorkspace(workspace)
  const t = KIND_TEXT[kind]
  const n = ws.data?.repos?.length
  return (
    <WorkspaceLayout title={t.title} subtitle={n === undefined ? t.subtitle : `${t.subtitle} · ${n} ${n === 1 ? 'repositorio' : 'repositorios'}`}>
      {(info) => <InspectionBody key={`${kind}:${info.result_id}`} kind={kind} ws={info} />}
    </WorkspaceLayout>
  )
}

function InspectionBody({ kind, ws }: { kind: InspectionKind; ws: WorkspaceInfo & { result_id: number } }) {
  const q = useInspection(kind, ws.slug, ws.result_id)
  const t = KIND_TEXT[kind]
  if (q.isPending) return <Loading label={t.loading} />
  if (q.isError) {
    const e = q.error as Error
    return e instanceof ApiError && e.status === 404
      ? <div className="error-box" role="alert">{t.notExposed}</div>
      : <QueryError error={e} onRetry={() => void q.refetch()} what="la inspección" />
  }
  return <InspectionView insp={q.data} slug={ws.slug} rid={ws.result_id} />
}

/** Filters live in the URL (?sev=&cat=&repo=&q=) so a filtered view can be shared. */
const PARAM: Record<keyof Filters, string> = { severity: 'sev', category: 'cat', repo: 'repo', text: 'q' }
const SEVS = new Set(['alto', 'medio', 'bajo'])

export function useUrlFilters(): [Filters, (f: Partial<Filters>) => void] {
  const [sp, setSp] = useSearchParams()
  const filters = useMemo<Filters>(() => {
    const sev = sp.get(PARAM.severity) ?? ''
    return { severity: (SEVS.has(sev) ? sev : '') as Filters['severity'], category: sp.get(PARAM.category) ?? '', repo: sp.get(PARAM.repo) ?? '', text: sp.get(PARAM.text) ?? '' }
  }, [sp])
  const onFilter = useCallback((f: Partial<Filters>) => {
    setSp((prev) => {
      const n = new URLSearchParams(prev)
      for (const [k, v] of Object.entries(f) as [keyof Filters, string][]) {
        if (v) n.set(PARAM[k], v)
        else n.delete(PARAM[k])
      }
      return n
    }, { replace: true })
  }, [setSp])
  return [filters, onFilter]
}

function InspectionView({ insp, slug, rid }: { insp: Inspection; slug: string; rid: number }) {
  const [filters, onFilter] = useUrlFilters()
  // Picking from the summary scrolls the (filtered) list into view.
  const pickAndShow = useCallback((f: Partial<Filters>) => {
    onFilter(f)
    requestAnimationFrame(() => document.getElementById('in-findings')?.scrollIntoView?.({ behavior: 'smooth', block: 'start' }))
  }, [onFilter])
  const surface = insp.kind === 'security' ? <AttackSurfaceSection s={insp.attack_surface} /> : null
  if (!insp.findings.length) {
    return (
      <>
        <EmptyInspection kind={insp.kind} score={insp.summary.score} />
        {surface}
      </>
    )
  }
  return (
    <>
      <SummaryCards insp={insp} filters={filters} onFilter={onFilter} />
      <div className="ra-split">
        <CategoryBars insp={insp} active={filters.category} onPick={(category) => pickAndShow({ category })} />
        <RepoTable insp={insp} active={filters.repo} onPick={(repo) => pickAndShow({ repo })} />
      </div>
      {surface}
      <FindingsSection insp={insp} slug={slug} rid={rid} filters={filters} onFilter={onFilter} />
    </>
  )
}

function EmptyInspection({ kind, score }: { kind: InspectionKind; score: number | null }) {
  const t = KIND_TEXT[kind]
  return (
    <div className="card card-pad in-empty">
      <div className="in-empty-head">
        <span className="in-empty-icon" aria-hidden="true"><Icon name="check" /></span>
        <div>
          <h2 className="card-title">No se detectaron problemas {t.noun} con las reglas actuales</h2>
          <p className="card-sub">Eso no significa que no existan: el análisis es estático y sintáctico, no ejecuta el código.{score !== null ? ` Puntuación: ${score}/100.` : ''}</p>
        </div>
      </div>
      <p className="card-sub">Qué se revisa:</p>
      <ul>{t.checks.map((c) => <li key={c}>{c}</li>)}</ul>
    </div>
  )
}

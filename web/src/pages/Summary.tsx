import { useState, type ReactNode } from 'react'
import { Link, useParams } from 'react-router-dom'
import { useQueryClient } from '@tanstack/react-query'
import { regenerateSummary, useAIStatus, useSummary, useWorkspace } from '../api/client'
import type { RepoSummary, SummaryCard, SummaryDep, SummarySentence, SummaryText, WorkspaceInfo } from '../api/types'
import { WorkspaceLayout } from '../components/WorkspaceLayout'
import { CodeRef } from '../components/FileViewer'
import { Icon } from '../components/Icon'
import { AnswerInline } from '../components/agent/AgentAnswer'
import { langColor } from '../lib'
import { Dot, Loading, Pill } from './theory/ui'
import '../components/agent/agent.css'
import './summary/summary.css'
import { QueryError } from '../components/Status'

// «Resumen»: what each repo does, readable in 30 seconds (less than half a
// page per repo), even when the repo has no README. Every sentence carries
// clickable citations; the ones the backend could not verify are flagged.

const CAPS_SHOWN = 4
const READ_SHOWN = 5
const nf = new Intl.NumberFormat('es-AR')

export default function SummaryPage() {
  const { workspace = 'acme' } = useParams()
  const ws = useWorkspace(workspace)
  const n = ws.data?.repos?.length
  return (
    <WorkspaceLayout
      title="Resumen"
      subtitle={`Qué hace cada repositorio, para entenderlo en 30 segundos${n !== undefined ? ` · ${n} ${n === 1 ? 'repositorio' : 'repositorios'}` : ''}`}
    >
      {(info) => <SummaryBody ws={info} />}
    </WorkspaceLayout>
  )
}

function SummaryBody({ ws }: { ws: WorkspaceInfo & { result_id: number } }) {
  const q = useSummary(ws.slug, ws.result_id)
  if (q.isPending) return <Loading label="Cargando el resumen…" />
  if (q.isError) return <QueryError error={q.error} onRetry={() => void q.refetch()} what="el resumen" />
  if (q.data.length === 0) return <div className="card empty">No hay repositorios visibles en este análisis.</div>
  return (
    <div className={`sum-grid${q.data.length > 1 ? ' multi' : ''}`}>
      {q.data.map((r) => <RepoSummaryCard key={r.repo} ws={ws} row={r} />)}
    </div>
  )
}

const noop = () => {}

/** A sentence with clickable citations (validated by the backend) and the «no verificado» flag. */
function Cited({ s }: { s: SummarySentence }) {
  return (
    <>
      <AnswerInline text={s.text} citations={s.citations} onNode={noop} />
      {!s.verified && <span className="sum-unverified" title="La IA no dio una cita que exista en el código analizado">no verificado</span>}
    </>
  )
}

const DEP_KIND: Record<SummaryDep['kind'], string> = { db: 'base', cache: 'caché', search: 'búsqueda', broker: 'mensajería', repo: 'repo', external: 'API' }

function depLink(ws: string, d: SummaryDep): string {
  return d.kind === 'db' ? `/w/${ws}/data` : `/w/${ws}/topology`
}

function RepoSummaryCard({ ws, row }: { ws: WorkspaceInfo & { result_id: number }; row: RepoSummary }) {
  const { card } = row
  const pending = row.status === 'pending'
  const text: SummaryText = row.ai ?? card.text
  const showSkeleton = pending && !row.ai
  const headingId = `sum-${card.repo}`
  return (
    <article className="sum-card" aria-labelledby={headingId} aria-busy={pending}>
      <header className="sum-head">
        <div className="sum-title">
          <h2 id={headingId} title={card.repo}>{card.repo}</h2>
          <Pill tone="blue">{card.kind_label}</Pill>
        </div>
        <div className="sum-actions">
          <RegenerateButton ws={ws} row={row} />
        </div>
        <Chips card={card} />
      </header>

      {showSkeleton
        ? <Skeleton />
        : (
          <>
            <p className="sum-headline"><Cited s={text.headline} /></p>
            {text.what_it_does.length > 0 && (
              <section className="sum-block" aria-label="Qué hace">
                <h3 className="sum-label">Qué hace</h3>
                <p className="sum-what">
                  {text.what_it_does.map((s, i) => <span key={i}>{i > 0 && ' '}<Cited s={s} /></span>)}
                </p>
              </section>
            )}
            {(text.how_it_works.length > 0 || text.main_capabilities.length > 0) && (
              <div className="sum-cols">
                {text.how_it_works.length > 0 && <Bullets title="Cómo funciona" items={text.how_it_works} />}
                {text.main_capabilities.length > 0 && <Bullets title="Capacidades" items={text.main_capabilities} max={CAPS_SHOWN} />}
              </div>
            )}
          </>
        )}

      <div className="sum-cols">
        {card.depends_on.length > 0 && (
          <section className="sum-block" aria-label="Depende de">
            <h3 className="sum-label">Depende de</h3>
            <div className="sum-chips">
              {card.depends_on.map((d) => (
                <Link key={`${d.kind}-${d.name}`} className="sum-chip" to={depLink(ws.slug, d)} title={`${d.evidence.repo}/${d.evidence.path}:${d.evidence.line ?? 1}`}>
                  <span className="sum-chip-kind">{DEP_KIND[d.kind] ?? d.kind}</span>{d.name}
                </Link>
              ))}
            </div>
          </section>
        )}
        {text.start_reading.length > 0 && <StartReading repo={card.repo} items={text.start_reading} />}
      </div>

      {!showSkeleton && text.glossary.length > 0 && (
        <details className="sum-details sum-block">
          <summary><span className="sum-label">Glosario · {text.glossary.length} {text.glossary.length === 1 ? 'término' : 'términos'}</span></summary>
          <dl className="sum-gloss">
            {text.glossary.map((g) => (
              <div key={g.term}>
                <dt>{g.term}</dt>{' — '}
                <dd><Cited s={{ text: g.meaning, verified: g.verified, citations: g.citations }} /></dd>
              </div>
            ))}
          </dl>
        </details>
      )}

      {row.note && !row.ai && <p className="sum-note">{row.note}</p>}
      <Footer card={card} row={row} />
    </article>
  )
}

function Chips({ card }: { card: SummaryCard }) {
  const langs = card.languages.filter((l) => l.pct >= 5 && !['SQL', 'Shell'].includes(l.name)).slice(0, 2)
  const fws = card.frameworks.filter((f) => f.category !== 'auth').slice(0, 3)
  return (
    <div className="sum-chips" aria-label="Tecnología">
      {langs.map((l, i) => (
        <span key={l.name} className="sum-chip" title={`${l.pct} % del código propio`}>
          <Dot color={langColor(l.name)} />{i === 0 && card.runtime?.startsWith(l.name) ? card.runtime : l.name}
        </span>
      ))}
      {fws.map((f) => <span key={f.label} className="sum-chip" title={f.detail}>{f.label}</span>)}
    </div>
  )
}

function Bullets({ title, items, max }: { title: string; items: SummarySentence[]; max?: number }) {
  const [all, setAll] = useState(false)
  const shown = max && !all ? items.slice(0, max) : items
  return (
    <section className="sum-block" aria-label={title}>
      <h3 className="sum-label">{title}</h3>
      <ul className="sum-list">
        {shown.map((s, i) => <li key={i}><Cited s={s} /></li>)}
      </ul>
      {max && items.length > max && (
        <button type="button" className="sum-more" onClick={() => setAll(!all)} aria-expanded={all}>
          {all ? 'Ver menos' : `Ver ${items.length - max} más`}
        </button>
      )}
    </section>
  )
}

function StartReading({ repo, items }: { repo: string; items: SummaryText['start_reading'] }) {
  return (
    <section className="sum-block" aria-label="Por dónde empezar a leer">
      <h3 className="sum-label">Por dónde empezar a leer</h3>
      <ol className="sum-read">
        {items.slice(0, READ_SHOWN).map((r, i) => (
          <li key={r.path}>
            <span className="sum-n" aria-hidden="true">{i + 1}</span>
            <span style={{ minWidth: 0 }}>
              <CodeRef repo={repo} path={r.path} line={r.line || undefined} label={r.path} />
              {r.why && <span className="sum-why"> — {r.why}</span>}
            </span>
          </li>
        ))}
      </ol>
    </section>
  )
}

function Footer({ card, row }: { card: SummaryCard; row: RepoSummary }) {
  const st = card.stats
  const stat = (v: ReactNode, label: string, title?: string) => <li title={title}><b>{v}</b> {label}</li>
  let prov: ReactNode
  if (row.status === 'pending') {
    prov = <span className="sum-pending" role="status"><span className="sum-dot" aria-hidden="true" />{row.ai ? 'Regenerando con IA…' : 'Generando resumen…'}</span>
  } else if (row.ai) {
    const pct = Math.round(row.ai.verified_ratio * 100)
    prov = <><Icon name="sparkle" /><span title={row.ai.model}>Redactado con IA · {row.ai.provider} · {pct} % de frases verificadas</span></>
  } else {
    prov = <span>Resumen determinista (sin IA)</span>
  }
  return (
    <footer className="sum-foot">
      <ul className="sum-stats" aria-label="Tamaño">
        {stat(nf.format(st.loc), 'líneas', 'Líneas no vacías de código propio, tests incluidos. No cuenta vendor, minificados ni código generado; el reparto por lenguaje no incluye los tests.')}
        {stat(nf.format(st.files), 'archivos')}
        {stat(nf.format(st.endpoints), st.endpoints === 1 ? 'endpoint' : 'endpoints')}
        {stat(nf.format(st.tables), st.tables === 1 ? 'tabla' : 'tablas')}
        <li>tests <b>{st.has_tests ? 'sí' : 'no'}</b></li>
        {!card.readme && <li>sin README</li>}
        {card.license && <li title={`${card.license.evidence.path}`}>{card.license.label}</li>}
      </ul>
      <span className="sum-prov">{prov}</span>
    </footer>
  )
}

function Skeleton() {
  return (
    <div className="sum-skel" aria-hidden="true">
      <span className="big" />
      <span style={{ width: '96%' }} />
      <span style={{ width: '90%' }} />
      <span style={{ width: '70%' }} />
      <span style={{ width: '82%', marginTop: 8 }} />
      <span style={{ width: '64%' }} />
    </div>
  )
}

function RegenerateButton({ ws, row }: { ws: WorkspaceInfo & { result_id: number }; row: RepoSummary }) {
  const status = useAIStatus()
  const qc = useQueryClient()
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const enabled = !!status.data?.enabled
  const pending = row.status === 'pending'
  const run = async () => {
    setBusy(true)
    setErr('')
    try {
      await regenerateSummary(ws.slug, row.repo)
      await qc.invalidateQueries({ queryKey: ['ws', ws.slug, ws.result_id, 'summary'] })
    } catch (e) {
      setErr((e as Error).message)
    } finally {
      setBusy(false)
    }
  }
  const title = !enabled ? (status.data?.message ?? 'La IA no está disponible') : pending ? 'Ya se está generando' : 'Vuelve a redactar el resumen con IA a partir del código'
  return (
    <>
      {err && <span role="alert" style={{ fontSize: 12, color: 'var(--danger)' }}>{err}</span>}
      <button type="button" className="btn btn-sm" onClick={run} disabled={!enabled || busy || pending} title={title}>
        <Icon name="sparkle" />Regenerar con IA
      </button>
    </>
  )
}

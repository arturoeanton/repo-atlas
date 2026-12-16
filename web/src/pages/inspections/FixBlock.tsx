import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { suggestFix, useAIStatus } from '../../api/client'
import type { Citation, FixSuggestion } from '../../api/types'
import { AgentAnswer } from '../../components/agent/AgentAnswer'
import { Icon } from '../../components/Icon'
import '../../components/agent/agent.css'

const noop = () => undefined

/** Unified diff with +/-/@@ colouring; mono, horizontal scroll. */
export function DiffView({ patch }: { patch: string }) {
  const lines = patch.replace(/\r/g, '').replace(/\n$/, '').split('\n')
  const cls = (l: string) => (l.startsWith('+++') || l.startsWith('---') ? 'in-diff-file'
    : l.startsWith('@@') ? 'in-diff-hunk'
      : l.startsWith('+') ? 'in-diff-add'
        : l.startsWith('-') ? 'in-diff-del' : 'in-diff-ctx')
  return (
    <pre className="in-diff" aria-label="Patch sugerido" tabIndex={0}>
      {lines.map((l, i) => <span key={i} className={cls(l)}>{l || ' '}{'\n'}</span>)}
    </pre>
  )
}

function CopyPatch({ patch }: { patch: string }) {
  const [state, setState] = useState<'' | 'ok' | 'err'>('')
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(patch)
      setState('ok')
    } catch { setState('err') }
    window.setTimeout(() => setState(''), 2500)
  }
  return (
    <>
      <button type="button" className="btn btn-sm" onClick={copy}><Icon name={state === 'ok' ? 'check' : 'copy'} />{state === 'ok' ? 'Copiado' : 'Copiar patch'}</button>
      <span className="sr-only" role="status">{state === 'ok' ? 'Patch copiado al portapapeles' : state === 'err' ? 'No se pudo copiar el patch' : ''}</span>
      {state === 'err' && <span className="in-small in-err-text">No se pudo copiar: selecciona el texto del patch.</span>}
    </>
  )
}

function FixResult({ fix }: { fix: FixSuggestion }) {
  const cites: Citation[] = fix.citations.map((c) => ({ repo: c.repo, path: c.path, line_start: c.line }))
  return (
    <div className="in-fix-result">
      <div className="agent-meta">
        {fix.verified
          ? <span className="agent-badge agent-badge-ok"><Icon name="check" />citas verificadas</span>
          : <span className="agent-badge agent-badge-warn"><Icon name="alert" />no verificado</span>}
        <span>{[fix.provider, fix.model].filter(Boolean).join(' · ') || '—'}</span>
        {fix.cached && <span className="chip">desde caché</span>}
      </div>
      {fix.summary && <p className="in-fix-summary">{fix.summary}</p>}
      {fix.explanation && <AgentAnswer text={fix.explanation} citations={cites} onNode={noop} />}
      {fix.patch ? (
        <div className="in-fix-block">
          <div className="in-fix-row">
            <h5 className="in-h5">Patch sugerido</h5>
            <CopyPatch patch={fix.patch} />
          </div>
          <DiffView patch={fix.patch} />
        </div>
      ) : <p className="ra-note">La IA no propone un patch para este hallazgo: sigue los pasos.</p>}
      {fix.steps.length > 0 && (
        <div className="in-fix-block">
          <h5 className="in-h5">Pasos</h5>
          <ol className="in-ol">{fix.steps.map((s, i) => <li key={i}>{s}</li>)}</ol>
        </div>
      )}
      {fix.tests.length > 0 && (
        <div className="in-fix-block">
          <h5 className="in-h5">Pruebas sugeridas</h5>
          <ul className="in-ol">{fix.tests.map((s, i) => <li key={i}>{s}</li>)}</ul>
        </div>
      )}
      <div className="in-fix-block">
        <h5 className="in-h5">Riesgos</h5>
        <p className="in-p">{fix.risks || '—'}</p>
      </div>
    </div>
  )
}

/** «Sugerir arreglo con IA»: the result lives in the query cache (keyed by finding id), so collapsing keeps it. */
export function FixBlock({ slug, rid, findingId }: { slug: string; rid: number; findingId: string }) {
  const ai = useAIStatus()
  const q = useQuery({
    queryKey: ['ws', slug, rid, 'fix', findingId],
    queryFn: () => suggestFix(slug, findingId),
    enabled: false, retry: false, staleTime: Infinity, gcTime: 60 * 60_000,
  })
  const enabled = !!ai.data?.enabled
  const loading = q.fetchStatus === 'fetching'
  const reason = ai.isPending ? 'Comprobando si la IA está disponible…' : ai.isError ? 'No se pudo comprobar el estado de la IA.' : ai.data?.message || 'La IA no está activa.'
  const reasonId = `fix-reason-${findingId.replace(/[^A-Za-z0-9_-]/g, '_')}`
  return (
    <div className="in-fix">
      <div className="in-fix-row">
        <h4 className="in-h4"><Icon name="sparkle" />Arreglo sugerido por IA</h4>
        {!loading && (
          <button
            type="button" className="btn btn-sm btn-accent" disabled={!enabled}
            aria-describedby={!enabled ? reasonId : undefined} onClick={() => void q.refetch()}
          >
            {q.data ? 'Volver a generar' : q.isError ? 'Reintentar' : 'Sugerir arreglo con IA'}
          </button>
        )}
      </div>
      {!enabled && !q.data && <p id={reasonId} className="ra-note">{reason}</p>}
      <div aria-live="polite" aria-busy={loading}>
        {loading && (
          <p className="agent-typing" role="status"><i /><i /><i /> Generando el arreglo… puede tardar hasta 2 min.</p>
        )}
        {!loading && q.isError && (
          <div className="error-box" role="alert">No se pudo generar el arreglo: {(q.error as Error).message}</div>
        )}
        {!loading && q.data && <FixResult fix={q.data} />}
      </div>
      <p className="ra-note in-fix-note">RepoAtlas no aplica cambios: copia el patch y revísalo en tu repo.</p>
    </div>
  )
}

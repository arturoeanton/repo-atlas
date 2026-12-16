import { useState } from 'react'
import { useParams } from 'react-router-dom'
import { useQueryClient } from '@tanstack/react-query'
import { explainSql, useAIStatus, useSqlExplain, useWorkspace } from '../api/client'
import type { DbQuery } from '../api/types'
import { Icon } from './Icon'
import { useOpenAISettings } from './ai/AISettings'
import './sql-explain.css'

const SEV_RANK: Record<string, number> = { alto: 0, medio: 1, bajo: 2 }
const SEV_LABEL: Record<string, string> = { alto: 'Alto', medio: 'Medio', bajo: 'Bajo' }

/** The SQL as written, folded when long. */
export function SqlBlock({ sql }: { sql: string }) {
  const [open, setOpen] = useState(false)
  const long = sql.length > 140 || sql.split('\n').length > 3
  return (
    <div className="er-sql-wrap">
      <pre className={`er-sql${long && !open ? ' is-clamped' : ''}`}>{sql}</pre>
      {long && <button type="button" className="sqx-link" aria-expanded={open} onClick={() => setOpen(!open)}>{open ? 'Ver menos' : 'Ver SQL completo'}</button>}
    </div>
  )
}

/** «`judges`» → <code>judges</code>: the AI names tables and columns in backticks. */
function Ticks({ text }: { text: string }) {
  const parts = text.split(/`([^`]+)`/g)
  return <>{parts.map((p, i) => (i % 2 ? <code key={i}>{p}</code> : p))}</>
}

/**
 * What a query does. Layer 1, always: a sentence read from the SQL itself and
 * its risky shapes. Layer 2, on demand and only for complex statements: an AI
 * explanation that may only name what the SQL contains, marked «IA», cached by
 * the statement, and always shown next to the SQL (never instead of it).
 */
export function SqlExplain({ q }: { q: DbQuery }) {
  const e = q.explain
  const { workspace = '' } = useParams()
  const rid = useWorkspace(workspace).data?.result_id
  const complex = !!e?.complex
  const cached = useSqlExplain(workspace, rid, q.id, complex)
  const status = useAIStatus()
  const openSettings = useOpenAISettings()
  const qc = useQueryClient()
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [hidden, setHidden] = useState(false)
  if (!e) return null
  const ai = cached.data?.ai
  const run = async (regenerate = false) => {
    setBusy(true)
    setErr('')
    try {
      const r = await explainSql(workspace, q.id, regenerate)
      qc.setQueryData(['ws', workspace, rid, `data-model/explain?q=${encodeURIComponent(q.id)}`], r)
      setHidden(false)
    } catch (x) {
      setErr((x as Error).message)
    } finally {
      setBusy(false)
    }
  }
  return (
    <div className="sqx">
      <p className="sqx-sentence">{e.sentence}</p>
      {!!e.warnings?.length && (
        <ul className="sqx-warns" aria-label="Alertas de la consulta">
          {[...e.warnings].sort((a, b) => (SEV_RANK[a.severity] ?? 9) - (SEV_RANK[b.severity] ?? 9)).map((w) => (
            <li key={w.rule} className={`sqx-warn sev-${w.severity}`}>
              <span className="sqx-sev">{SEV_LABEL[w.severity] ?? w.severity}</span>
              {w.text}
            </li>
          ))}
        </ul>
      )}
      {complex && (ai && !hidden ? (
        <div className="sqx-ai" aria-label="Explicación de la IA">
          <div className="sqx-ai-head">
            <span className="aic-badge">IA</span>
            <span>Explicación de la consulta</span>
            <span className="sqx-actions">
              {status.data?.enabled && (
                <button type="button" className="sqx-link" disabled={busy} onClick={() => run(true)}>{busy ? 'Regenerando…' : 'Regenerar'}</button>
              )}
              <button type="button" className="sqx-link" onClick={() => setHidden(true)}>Ocultar</button>
            </span>
          </div>
          <p className="sqx-ai-summary"><Ticks text={ai.summary} /></p>
          {ai.steps.length > 0 && (
            <ol className="sqx-ai-steps">{ai.steps.map((s, i) => <li key={i}><Ticks text={s} /></li>)}</ol>
          )}
          <p className="sqx-ai-foot">
            {ai.provider}{ai.model ? ` · ${ai.model}` : ''} · solo nombra tablas y columnas que están en el SQL
            {ai.dropped > 0 ? (ai.dropped === 1 ? ' · se descartó 1 oración que nombraba otras' : ` · se descartaron ${ai.dropped} oraciones que nombraban otras`) : ''}
          </p>
        </div>
      ) : (
        <div className="sqx-cta">
          <span className="sqx-why">Consulta compleja: {e.complex_why?.join(', ')}</span>
          {ai && hidden ? (
            <button type="button" className="sqx-link" onClick={() => setHidden(false)}>Ver la explicación de la IA</button>
          ) : status.data?.enabled ? (
            <button type="button" className="btn btn-sm sqx-btn" disabled={busy} onClick={() => run()}>
              <Icon name="sparkle" size={14} />{busy ? 'Explicando…' : 'Explicar con IA'}
            </button>
          ) : status.data ? (
            <button type="button" className="sqx-link" onClick={openSettings}>Configurar IA para explicarla</button>
          ) : null}
        </div>
      ))}
      {err && <p className="sqx-err" role="alert">{err}</p>}
    </div>
  )
}

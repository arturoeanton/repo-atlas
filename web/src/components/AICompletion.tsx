import { useState, type ReactNode } from 'react'
import { useAIStatus } from '../api/client'
import { CodeRef } from './FileViewer'
import { Icon } from './Icon'
import { useOpenAISettings } from './ai/AISettings'
import './ai-completion.css'

export interface AIGap { repo: string; path: string; line?: number; why: string }

interface Props {
  /** what the static analysis could not resolve, in one sentence */
  title: string
  children?: ReactNode
  gaps?: AIGap[]
  /** runs the completion; resolves when the view has the merged result */
  onRun: () => Promise<unknown>
  /** completion already applied: shown as a compact note instead of the call to action */
  done?: { added: number; rejected: number; provider: string; model?: string; noun: [string, string] }
  label?: string
}

/**
 * «Completar con IA» for the gaps the deterministic analysis marks: the AI
 * reads only those regions, everything it adds is verified against the code
 * and drawn apart (dotted, «IA»). Nothing replaces what the code says.
 */
export function AICompletion({ title, children, gaps, onRun, done, label = 'Completar con IA' }: Props) {
  const status = useAIStatus()
  const openSettings = useOpenAISettings()
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const enabled = !!status.data?.enabled
  const run = async () => {
    setBusy(true)
    setErr('')
    try { await onRun() } catch (e) { setErr((e as Error).message) } finally { setBusy(false) }
  }
  if (done) {
    const [one, many] = done.noun
    return (
      <div className="aic-done" role="status">
        <span className="aic-badge" aria-hidden="true">IA</span>
        <span>
          {done.added > 0
            ? <>La IA agregó <b>{done.added} {done.added === 1 ? one : many}</b>, {done.added === 1 ? 'comprobada' : 'comprobadas'} contra el código (punteadas y marcadas «IA»)</>
            : <>La IA no encontró {many} que se pudieran verificar en el código</>}
          {done.rejected > 0 && <>; descartó {done.rejected} que no {done.rejected === 1 ? 'se pudo' : 'se pudieron'} comprobar</>}.
          <span className="muted"> {done.provider}{done.model ? ` · ${done.model}` : ''}</span>
        </span>
      </div>
    )
  }
  return (
    <section className="card card-pad aic" aria-label="Completar con IA">
      <div className="aic-head">
        <span className="aic-ico" aria-hidden="true"><Icon name="sparkle" size={16} /></span>
        <div style={{ minWidth: 0 }}>
          <h2 className="aic-title">{title}</h2>
          <p className="aic-sub">
            {children} La IA lee solo esas partes del código; lo que agregue cita archivo y línea, se verifica contra el código y se dibuja aparte (punteado, «IA»). Lo que no pueda comprobar se descarta.
          </p>
        </div>
      </div>
      {gaps && gaps.length > 0 && (
        <ul className="aic-gaps" aria-label="Partes sin resolver">
          {gaps.map((g) => (
            <li key={`${g.repo}/${g.path}:${g.line ?? 0}`}><CodeRef repo={g.repo} path={g.path} line={g.line} full /> <span className="muted">— {g.why}</span></li>
          ))}
        </ul>
      )}
      <div className="aic-actions">
        <button type="button" className="btn btn-primary" disabled={!enabled || busy} onClick={run} title={enabled ? undefined : status.data?.message}>
          <Icon name="sparkle" />{busy ? 'Consultando a la IA…' : label}
        </button>
        {busy && <span className="muted" role="status">Puede tardar hasta 3 min.</span>}
        {!enabled && !busy && status.data && (
          <span className="muted">La IA está desactivada. <button type="button" className="link-btn" onClick={openSettings}>Configurar IA</button></span>
        )}
        {err && <span className="error-box" role="alert">No se pudo completar con IA: {err}</span>}
      </div>
    </section>
  )
}

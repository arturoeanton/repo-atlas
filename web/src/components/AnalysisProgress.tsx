import type { Analysis } from '../api/types'

/** Progress per stage while an analysis runs. The previous result stays visible. */
export function AnalysisProgress({ analysis }: { analysis?: Analysis }) {
  if (!analysis || !['queued', 'running', 'failed'].includes(analysis.status)) return null
  const done = analysis.stages.filter((s) => s.status === 'done').length
  const pct = Math.round((done / Math.max(1, analysis.stages.length)) * 100)
  const current = analysis.stages.find((s) => s.status === 'running') ?? analysis.stages.find((s) => s.status === 'failed')
  return (
    <div className="card card-pad" role="status" aria-live="polite" style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
      <div style={{ display: 'flex', justifyContent: 'space-between', gap: 12, fontSize: 14 }}>
        <strong>{analysis.status === 'failed' ? 'El análisis falló' : analysis.status === 'queued' ? 'Análisis en cola…' : `Analizando · ${current?.label ?? ''}`}</strong>
        <span className="muted">{pct} %</span>
      </div>
      <div className="progress"><span style={{ width: `${pct}%`, background: analysis.status === 'failed' ? 'var(--danger)' : undefined }} /></div>
      <ol style={{ display: 'flex', flexWrap: 'wrap', gap: 6, margin: 0, padding: 0, listStyle: 'none' }}>
        {analysis.stages.map((s) => (
          <li key={s.key} className={`chip ${s.status === 'done' ? 'badge-ok' : s.status === 'failed' ? 'badge-alto' : s.status === 'running' ? 'badge-info' : ''}`}>
            {s.label}{s.status === 'running' && s.detail ? ` · ${s.detail}` : ''}
          </li>
        ))}
      </ol>
      {analysis.error && <div className="error-box">{analysis.error}</div>}
    </div>
  )
}

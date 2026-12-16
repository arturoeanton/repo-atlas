import { useState, type FormEvent } from 'react'
import { Link } from 'react-router-dom'
import { troubleshoot } from '../../api/client'
import type { Diagnosis, Hypothesis } from '../../api/types'
import { CodeRef } from '../../components/FileViewer'
import { Icon } from '../../components/Icon'
import { shortPath } from '../../lib'
import { esList, Pill, Section, type PillTone } from '../theory/ui'

const PROB: Record<Hypothesis['probability'], { label: string; tone: PillTone }> = {
  alta: { label: 'Probabilidad alta', tone: 'danger' },
  media: { label: 'Probabilidad media', tone: 'warn' },
  baja: { label: 'Probabilidad baja', tone: 'neutral' },
}

/** Route for a hypothesis link ({view, id}) returned by the API. */
export function linkRoute(ws: string, link: NonNullable<Hypothesis['link']>): string {
  const id = link.id ? `/${encodeURIComponent(link.id)}` : ''
  switch (link.view) {
    case 'sequence': return `/w/${ws}/sequence${id}`
    case 'states': return `/w/${ws}/states${id}`
    case 'theory': return `/w/${ws}/theory`
    case 'use-cases': return `/w/${ws}/use-cases${link.id ? `?uc=${encodeURIComponent(link.id)}` : ''}`
    default: return `/w/${ws}/topology`
  }
}

export function Troubleshooting({ ws }: { ws: string }) {
  const [symptom, setSymptom] = useState('')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const [dx, setDx] = useState<Diagnosis | null>(null)
  const run = async (e: FormEvent) => {
    e.preventDefault()
    const s = symptom.trim()
    if (!s || busy) return
    setBusy(true)
    setErr('')
    try {
      setDx(await troubleshoot(ws, s))
    } catch (x) {
      setErr((x as Error).message)
    } finally {
      setBusy(false)
    }
  }
  const steps = dx ? [...new Set(dx.steps)].sort((a, b) => a - b) : []
  return (
    <>
      <Section title="Troubleshooting" aside="basado en el mapa, el historial de cambios y los puntos de falla">
        <form onSubmit={run} style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
          <label htmlFor="sym" style={{ fontSize: 13, fontWeight: 600 }}>Describe el síntoma, pega un error o un trace id</label>
          <div style={{ display: 'flex', flexWrap: 'wrap', gap: 8, alignItems: 'flex-start' }}>
            <textarea
              id="sym" className="ra-input" rows={2} value={symptom} onChange={(e) => setSymptom(e.target.value)}
              onKeyDown={(e) => { if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) run(e) }}
              style={{ flex: '1 1 480px', minWidth: 0 }}
            />
            <button type="submit" className="btn btn-primary" disabled={!symptom.trim() || busy}>{busy ? 'Diagnosticando…' : 'Diagnosticar'}</button>
          </div>
        </form>
        {busy && <p className="ra-note" role="status">Cruzando el síntoma con el mapa y los puntos de falla… si la IA está activa puede tardar alrededor de un minuto.</p>}
        {err && <div className="error-box" role="alert">{err}</div>}
        {dx && (
          <>
            <div style={{ display: 'flex', flexWrap: 'wrap', alignItems: 'center', justifyContent: 'space-between', gap: 8 }}>
              <span style={{ fontSize: 14, fontWeight: 600 }} role="status">
                {dx.hypotheses.length === 0 ? 'Sin hipótesis para este síntoma' : `${dx.hypotheses.length} ${dx.hypotheses.length === 1 ? 'hipótesis' : 'hipótesis, ordenadas por probabilidad'}`}
              </span>
              {dx.flow_name && (
                <span style={{ fontSize: 13, color: 'var(--text-2)' }}>
                  Flujo afectado: {dx.flow_name}{steps.length ? `, ${steps.length === 1 ? 'paso' : 'pasos'} ${esList(steps)}` : ''}
                </span>
              )}
            </div>
            {dx.hypotheses.length === 0 && (
              <p className="muted" style={{ margin: 0, fontSize: 14 }}>No hay puntos de falla del mapa que expliquen el síntoma. Prueba con más detalle: el endpoint, el evento o el mensaje de error.</p>
            )}
            <ol style={{ listStyle: 'none', margin: 0, padding: 0, display: 'flex', flexDirection: 'column', gap: 12 }}>
              {dx.hypotheses.map((h, i) => <HypothesisCard key={`${h.title}-${i}`} ws={ws} h={h} n={i + 1} />)}
            </ol>
            <p className="ra-note">
              {dx.generated_by === 'reglas' ? 'Generado por reglas sobre el mapa.' : `Generado con ${dx.generated_by}.`}
              {!dx.verified && <> <Pill tone="warn">no verificado</Pill></>}
              {dx.provider_note && <> Nota: {dx.provider_note}.</>}
            </p>
          </>
        )}
      </Section>
      {dx && <WhereToLook dx={dx} />}
    </>
  )
}

function HypothesisCard({ ws, h, n }: { ws: string; h: Hypothesis; n: number }) {
  const p = PROB[h.probability] ?? PROB.baja
  const [copied, setCopied] = useState(false)
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(h.verify)
      setCopied(true)
      setTimeout(() => setCopied(false), 1500)
    } catch { /* clipboard unavailable */ }
  }
  return (
    <li style={{ display: 'flex', gap: 16, padding: 16, border: '1px solid var(--border)', borderRadius: 10 }}>
      <span className="ra-num" aria-hidden="true" style={{ background: n === 1 ? 'var(--text)' : 'var(--text-2)', color: '#fff' }}>{n}</span>
      <div style={{ flex: 1, minWidth: 0, display: 'flex', flexDirection: 'column', gap: 10 }}>
        <div style={{ display: 'flex', flexWrap: 'wrap', alignItems: 'center', gap: 8 }}>
          <b style={{ fontSize: 15, lineHeight: '21px' }}>{h.title}</b>
          <Pill tone={p.tone}>{p.label}</Pill>
        </div>
        {h.why && <span style={{ fontSize: 14, lineHeight: '21px', color: 'var(--text-2)' }}>{h.why}</span>}
        <div style={{ display: 'flex', flexWrap: 'wrap', gap: '12px 24px' }}>
          {h.verify && (
            <div style={{ display: 'flex', flexDirection: 'column', gap: 4, flex: '1 1 320px', minWidth: 0 }}>
              <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-2)' }}>Cómo verificar</span>
              <div style={{ display: 'flex', alignItems: 'flex-start', gap: 8, padding: '8px 10px', borderRadius: 6, background: 'var(--text)' }}>
                <code style={{ flex: 1, fontSize: 12, color: '#E6EAF0', wordBreak: 'break-all' }}>{h.verify}</code>
                <button
                  type="button" onClick={copy} aria-label={copied ? 'Comando copiado' : 'Copiar comando'} title="Copiar"
                  style={{ flex: 'none', display: 'inline-flex', alignItems: 'center', gap: 4, border: 0, background: 'transparent', color: '#E6EAF0', cursor: 'pointer', padding: 0, fontSize: 12 }}
                >
                  {copied ? <Icon name="check" size={14} /> : <Icon name="copy" size={14} />}
                </button>
              </div>
            </div>
          )}
          {(h.code || h.link) && (
            <div style={{ display: 'flex', flexDirection: 'column', gap: 4, flex: '1 1 220px', minWidth: 0 }}>
              <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-2)' }}>Código</span>
              {h.code && (
                <span className="ra-path-sm">
                  <CodeRef repo={h.code.repo} path={h.code.path} line={h.code.line} label={`${shortPath(`${h.code.repo}/${h.code.path}`, 4)}${h.code.line ? `:${h.code.line}` : ''}`} />
                </span>
              )}
              {h.link && <Link to={linkRoute(ws, h.link)} style={{ fontSize: 13 }}>{h.link.label}</Link>}
            </div>
          )}
        </div>
      </div>
    </li>
  )
}

function WhereToLook({ dx }: { dx: Diagnosis }) {
  const all: [string, string | undefined][] = [['Logs', dx.where_to_look.logs], ['Métrica', dx.where_to_look.metric], ['Configuración', dx.where_to_look.config]]
  const items = all.filter((x): x is [string, string] => !!x[1])
  if (items.length === 0) return null
  return (
    <Section title="Dónde mirar">
      <div style={{ display: 'flex', flexWrap: 'wrap', gap: 12 }}>
        {items.map(([label, v]) => (
          <div key={label} style={{ display: 'flex', flexDirection: 'column', gap: 6, flex: '1 1 240px', minWidth: 0, padding: 12, borderRadius: 8, background: 'var(--bg)' }}>
            <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-2)' }}>{label}</span>
            <code style={{ fontSize: 12, color: 'var(--text)', wordBreak: 'break-all' }}>{v}</code>
          </div>
        ))}
      </div>
    </Section>
  )
}

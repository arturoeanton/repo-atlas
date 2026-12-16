import { useState } from 'react'
import { Link } from 'react-router-dom'
import type { Finding, Severity, UseCaseRow, UseCaseStep } from '../../api/types'
import { CodeRef } from '../../components/FileViewer'
import { langColor } from '../../lib'
import { Dot, Pill, Section, type PillTone } from '../theory/ui'

const RANK: Record<Severity, number> = { alto: 3, medio: 2, bajo: 1 }
const TONE: Record<Severity, PillTone> = { alto: 'danger', medio: 'warn', bajo: 'blue' }
const SEV_LABEL: Record<Severity, string> = { alto: 'Severidad alta', medio: 'Severidad media', bajo: 'Severidad baja' }

const worst = (fs: Finding[]): Severity => fs.reduce<Severity>((w, f) => (RANK[f.severity] > RANK[w] ? f.severity : w), 'bajo')

function testsText(n: number | null): string {
  if (n === null) return 'tests que lo cubren: —'
  if (n === 0) return 'ningún test lo cubre'
  return `${n} ${n === 1 ? 'test lo cubre' : 'tests lo cubren'}`
}

export function UseCaseDetail({ ws, row }: { ws: string; row: UseCaseRow }) {
  const uc = row.use_case
  const [open, setOpen] = useState<number | null>(null)
  const openStep = uc.steps.find((s) => s.n === open)
  const cols = Math.min(Math.max(uc.steps.length, 4), 6)
  return (
    <Section
      title={row.name || uc.name}
      labelledBy="uc-title"
      aside={
        <>
          {row.actor && <>Actor: {row.actor} · </>}
          Entrada: <code style={{ fontSize: 12 }}>{uc.trigger}</code> · {testsText(uc.tests)}
        </>
      }
    >
      {row.summary && <p style={{ margin: 0, fontSize: 15, lineHeight: '23px', maxWidth: 860 }}>{row.summary}</p>}
      <span style={{ fontSize: 13, color: 'var(--text-2)', display: 'flex', flexWrap: 'wrap', gap: '4px 12px', alignItems: 'baseline' }}>
        <span>Definido en <CodeRef repo={uc.evidence.repo} path={uc.evidence.path} line={uc.evidence.line} full /></span>
        {uc.flow_id && <Link to={`/w/${ws}/sequence/${encodeURIComponent(uc.flow_id)}`}>Ver diagrama de secuencia</Link>}
      </span>
      {uc.steps.length === 0
        ? <p className="muted" style={{ margin: 0, fontSize: 14 }}>Sin pasos detectados para este caso de uso.</p>
        : (
          <ol aria-label="Pasos" style={{ listStyle: 'none', margin: 0, padding: 0, display: 'grid', gridTemplateColumns: `repeat(${cols}, minmax(0, 1fr))`, gap: 8 }}>
            {uc.steps.map((s) => <StepCard key={s.n} step={s} open={open === s.n} onToggle={() => setOpen(open === s.n ? null : s.n)} />)}
          </ol>
        )}
      {openStep && openStep.failures.length > 0 && (
        <div id={`failures-${openStep.n}`} role="region" aria-label={`Puntos de falla del paso ${openStep.n}`} style={{ display: 'flex', flexDirection: 'column', gap: 8, padding: 12, borderRadius: 10, background: 'var(--bg)' }}>
          <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-2)' }}>PUNTOS DE FALLA · PASO {openStep.n}</span>
          {openStep.failures.map((f) => (
            <div key={f.id} style={{ display: 'flex', flexDirection: 'column', gap: 4, padding: '8px 0', borderTop: '1px solid var(--border)' }}>
              <div style={{ display: 'flex', flexWrap: 'wrap', alignItems: 'center', gap: 8 }}>
                <Pill tone={TONE[f.severity]}>{SEV_LABEL[f.severity]}</Pill>
                <span style={{ fontSize: 14, lineHeight: '20px' }}>{f.title}</span>
              </div>
              <span><CodeRef repo={f.evidence.repo} path={f.evidence.path} line={f.evidence.line} lineEnd={f.evidence.line_end} full /></span>
            </div>
          ))}
        </div>
      )}
      <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
        <div style={{ display: 'flex', gap: 10, alignItems: 'baseline', fontSize: 14, lineHeight: '21px' }}>
          <Pill tone="ok">Éxito</Pill>
          <span>{uc.success.length ? uc.success.join(' · ') : <span className="muted">— sin respuestas detectadas</span>}</span>
        </div>
        <div style={{ display: 'flex', gap: 10, alignItems: 'baseline', fontSize: 14, lineHeight: '21px' }}>
          <Pill tone="danger">Error</Pill>
          <span>{uc.errors.length ? uc.errors.join(' · ') : <span className="muted">— sin respuestas de error detectadas</span>}</span>
        </div>
      </div>
    </Section>
  )
}

function StepCard({ step, open, onToggle }: { step: UseCaseStep; open: boolean; onToggle: () => void }) {
  const n = step.failures.length
  const sev = n ? worst(step.failures) : null
  const infra = step.kind !== 'repo'
  return (
    <li style={{ display: 'flex', flexDirection: 'column', gap: 8, padding: 12, border: `1px solid ${sev === 'alto' ? '#F1B5AE' : 'var(--border)'}`, borderRadius: 10, background: 'var(--surface)', minWidth: 0 }}>
      <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--text-2)' }}>PASO {step.n}</span>
      <b style={{ fontSize: 14, lineHeight: '19px', wordBreak: 'break-word' }}>{step.title}</b>
      <span style={{ display: 'flex', alignItems: 'center', gap: 6, fontSize: 12, color: 'var(--text-2)', minWidth: 0 }}>
        <Dot color={infra ? '#98A2B3' : langColor(step.lang)} />
        <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }} title={step.label}>{step.label}</span>
      </span>
      <span>
        {sev
          ? (
            <button type="button" className={`ra-pill ra-pill-${TONE[sev]}`} aria-expanded={open} aria-controls={open ? `failures-${step.n}` : undefined} onClick={onToggle}>
              {n} {n === 1 ? 'punto de falla' : 'puntos de falla'}
            </button>
          )
          : <Pill tone="neutral">sin fallas conocidas</Pill>}
      </span>
    </li>
  )
}

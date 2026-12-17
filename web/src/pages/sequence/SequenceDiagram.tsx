// Custom SVG sequence diagram: lifelines per participant and one arrow per step (mock/Sequence.dc.html).
import '../../components/ai-completion.css'
import { useEffect, useRef } from 'react'
import type { Finding, Flow, FlowStep, Participant } from '../../api/types'
import { useHighlights } from '../../components/Highlight'
import { langColor } from '../../lib'
import { monoWidth } from './ui'

// Geometry taken from the mock: 160×56 header boxes every 208px, first arrow at y=128, then every 60px.
const COL = 208
const BOX_W = 160
const BOX_H = 56
const PAD = 24
const TOP = 24
const FIRST = 128
const ROW = 60

const COLORS = { call: '#6B7380', return: '#6B7380', event: '#2F5BEA', error: '#B42318' } as const
const LABEL_COLORS = { call: 'var(--text)', return: 'var(--text-2)', event: 'var(--accent)', error: '#B42318' } as const
const VERB = { call: 'llama a', return: 'responde a', event: 'envía un evento a', error: 'responde con error a' } as const

export const cx = (i: number) => PAD + BOX_W / 2 + COL * i
export const stepY = (k: number) => FIRST + k * ROW

export function stepAria(step: FlowStep, byId: Map<string, Participant>): string {
  const from = byId.get(step.from)?.label ?? step.from
  const to = byId.get(step.to)?.label ?? step.to
  return `Paso ${step.n}: ${from} ${VERB[step.kind] ?? 'llama a'} ${to}, ${step.label || 'sin etiqueta'}`
}

const worst = (fs?: Finding[]) => (fs?.some((f) => f.severity === 'alto') ? 'alto' : fs?.some((f) => f.severity === 'medio') ? 'medio' : fs?.length ? 'bajo' : undefined)

interface Props {
  flow: Flow
  findings: Record<string, Finding[]>
  selected: number | null
  onSelect: (n: number) => void
  /** the selected step was picked by the reader (not chosen by the page): keep it in view */
  follow?: boolean
}

export function SequenceDiagram({ flow, findings, selected, onSelect, follow = true }: Props) {
  const { roleOf: roleOfId } = useHighlights()
  // A component lifeline is highlighted when the agent highlights its repo.
  const roleOf = (id: string) => {
    const r = roleOfId(id)
    if (r) return r
    const p = (flow.participants ?? []).find((x) => x.id === id)
    return p?.kind === 'component' && p.repo ? roleOfId(`repo:${p.repo}`) : undefined
  }
  const parts = flow.participants ?? []
  const steps = flow.steps ?? []
  const index = new Map(parts.map((p, i) => [p.id, i]))
  const firstError = steps.findIndex((s) => s.kind === 'error')
  const byId = new Map(parts.map((p) => [p.id, p]))
  const width = PAD * 2 + BOX_W + COL * Math.max(0, parts.length - 1)
  const height = FIRST + Math.max(0, steps.length - 1) * ROW + 52
  const ref = useRef<HTMLDivElement>(null)
  // Keep the step the reader picks visible when the diagram is wider than its
  // column. A flow that has just been opened starts at its origin: the caller
  // and the trigger are what is read first.
  const opened = useRef('')
  useEffect(() => {
    const k = steps.findIndex((s) => s.n === selected)
    const box = ref.current?.parentElement
    const first = opened.current !== flow.id
    opened.current = flow.id
    // The step the page chose by itself (the first one with findings) does
    // not move the diagram: only one the reader picked, or came to by a link.
    if (!follow) {
      if (first && box) box.scrollLeft = 0
      return
    }
    if (k < 0 || !box || box.scrollWidth <= box.clientWidth) return
    const a = index.get(steps[k].from) ?? 0
    const b = index.get(steps[k].to) ?? 0
    const mid = (cx(a) + cx(b)) / 2
    if (mid < box.scrollLeft + 60 || mid > box.scrollLeft + box.clientWidth - 60) box.scrollLeft = Math.max(0, mid - box.clientWidth / 2)
  }, [selected, flow.id, follow])
  const errors = steps.filter((s) => s.kind === 'error').length
  const body = steps.length - errors
  const summary = `Diagrama de secuencia de ${flow.name}: ${body} ${body === 1 ? 'paso' : 'pasos'}${errors ? ` y ${errors} ${errors === 1 ? 'final de error' : 'finales de error'}` : ''} entre ${parts.map((p) => p.label).join(', ')}`

  return (
    <div ref={ref} style={{ position: 'relative', width, height }}>
      <svg role="img" aria-label={summary} width={width} height={height} style={{ position: 'absolute', inset: 0, overflow: 'visible' }}>
        <title>{summary}</title>
        <defs>
          {(['call', 'return', 'event', 'error'] as const).map((k) => (
            <marker key={k} id={`seq-head-${k}`} orient="auto" markerWidth="5" markerHeight="5" refX="2" refY="2" overflow="visible" markerUnits="strokeWidth">
              <path d="M0 0 L4 2 L0 4 Z" fill={COLORS[k]} />
            </marker>
          ))}
          <marker id="seq-head-sel" orient="auto" markerWidth="5" markerHeight="5" refX="2" refY="2" overflow="visible" markerUnits="strokeWidth">
            <path d="M0 0 L4 2 L0 4 Z" fill="var(--accent)" />
          </marker>
        </defs>
        {steps.map((s, k) => s.n === selected && (
          <rect key={`band-${s.n}`} x={0} y={stepY(k) - 36} width={width} height={52} fill="var(--accent-soft)" opacity={0.6} />
        ))}
        {parts.map((p, i) => {
          const role = roleOf(p.id)
          return (
            <path key={p.id} d={`M ${cx(i)} ${TOP + BOX_H} V ${height - 20}`} fill="none"
              stroke={role === 'source' ? 'var(--accent)' : role === 'affected' ? '#D9822B' : '#C3CAD4'} strokeWidth={1.5} strokeDasharray="4 6" />
          )
        })}
        {firstError >= 0 && (
          // The error endings are alternatives to the flow above, not what happens after it.
          <g aria-hidden="true">
            <path d={`M ${PAD} ${stepY(firstError) - ROW / 2} H ${width - PAD}`} stroke="#E4B4AE" strokeWidth={1} strokeDasharray="2 5" />
            <text x={PAD} y={stepY(firstError) - ROW / 2 - 6} fontSize={11} fill="#B42318" style={{ letterSpacing: '0.04em' }}>FINALES DE ERROR · ALTERNATIVAS</text>
          </g>
        )}
        {steps.map((s, k) => {
          const a = index.get(s.from)
          const b = index.get(s.to)
          if (a === undefined || b === undefined) return null
          const y = stepY(k)
          const sel = s.n === selected
          const color = sel ? 'var(--accent)' : COLORS[s.kind] ?? COLORS.call
          const head = sel ? 'url(#seq-head-sel)' : `url(#seq-head-${s.kind in COLORS ? s.kind : 'call'})`
          const dash = s.kind === 'return' || s.kind === 'error' ? '6 6' : undefined
          let d: string
          if (a === b) {
            const x = cx(a)
            d = `M ${x} ${y - 10} H ${x + 40} V ${y + 10} H ${x + 6}`
          } else {
            const dir = b > a ? 1 : -1
            d = `M ${cx(a) + dir} ${y} L ${cx(b) - dir * 5} ${y}`
          }
          return (
            <g key={s.n} onClick={() => onSelect(s.n)} style={{ cursor: 'pointer' }}>
              <path d={d} fill="none" stroke="transparent" strokeWidth={14} />
              <path d={d} fill="none" stroke={color} strokeWidth={sel ? 2.5 : 2} strokeLinecap="round" strokeLinejoin="round" strokeDasharray={dash} markerEnd={head} />
            </g>
          )
        })}
      </svg>

      {parts.map((p, i) => <ParticipantBox key={p.id} p={p} left={PAD + COL * i} role={roleOf(p.id)} />)}

      {steps.map((s, k) => {
        const a = index.get(s.from)
        const b = index.get(s.to)
        if (a === undefined || b === undefined) return null
        const y = stepY(k)
        const self = a === b
        const span = Math.abs(cx(b) - cx(a)) - 24
        const mid = (cx(a) + cx(b)) / 2
        const sel = s.n === selected
        const sev = worst(findings[String(s.n)])
        const maxW = self ? COL - 56 : Math.max(96, span)
        const textW = Math.min(maxW - 26, monoWidth(s.label || '—'))
        return (
          <button key={s.n} type="button" onClick={() => onSelect(s.n)} aria-pressed={sel}
            // Starts with the visible text ("3 POST /x") so the name contains the label (WCAG 2.5.3).
            aria-label={`${s.n} ${s.label || '—'}. ${stepAria(s, byId)}${sev ? `, con hallazgos (${sev})` : ''}`}
            title={s.label}
            style={{
              position: 'absolute', top: y - 30, left: self ? cx(a) + 48 : mid, transform: self ? undefined : 'translateX(-50%)',
              display: 'inline-flex', alignItems: 'center', gap: 6, maxWidth: maxW, padding: '1px 6px 1px 2px',
              background: sel ? 'var(--accent-soft)' : 'var(--surface)', border: `1px solid ${sel ? 'var(--accent)' : 'transparent'}`, borderRadius: 999,
              fontFamily: 'var(--mono)', fontSize: 12, lineHeight: '16px', color: LABEL_COLORS[s.kind] ?? 'var(--text)', cursor: 'pointer', whiteSpace: 'nowrap',
            }}>
            <span style={{
              flex: 'none', width: 18, height: 18, borderRadius: '50%', display: 'inline-flex', alignItems: 'center', justifyContent: 'center',
              fontFamily: 'var(--font)', fontSize: 11, fontWeight: 600,
              background: sev === 'alto' ? 'var(--danger)' : sev === 'medio' ? 'var(--warn)' : sel ? 'var(--accent)' : 'var(--surface-2)',
              color: sev || sel ? '#fff' : 'var(--text-2)',
            }}>{s.n}</span>{' '}
            <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', width: textW, textAlign: 'center' }}>{s.label || '—'}</span>
          </button>
        )
      })}
    </div>
  )
}

const KIND_SUB: Record<string, string> = { infra: 'infraestructura', ext: 'API externa', actor: 'actor', component: 'componente' }

function ParticipantBox({ p, left, role }: { p: Participant; left: number; role?: 'source' | 'affected' }) {
  const infra = p.kind === 'infra' || p.kind === 'ext'
  const actor = p.kind === 'actor'
  const border = role === 'source' ? '2px solid var(--accent)' : role === 'affected' ? '2px solid #D9822B' : p.ai ? '1px dashed #9E77ED' : infra ? '1px dashed #B8C0CC' : actor ? '1px solid #D5DAE1' : '1px solid var(--border-strong)'
  const bg = role === 'source' ? 'var(--accent-soft)' : role === 'affected' ? 'var(--warn-soft)' : p.ai ? '#FAF8FF' : infra || actor ? '#F8F9FB' : 'var(--surface)'
  const sub = p.subtitle || p.lang || KIND_SUB[p.kind] || '—'
  return (
    <div data-participant={p.id} data-highlight={role} style={{
      position: 'absolute', left, top: TOP, width: BOX_W, height: BOX_H, padding: '8px 12px', display: 'flex', alignItems: 'center', gap: 8,
      background: bg, border, borderRadius: 10, fontSize: 14, lineHeight: '18px', color: 'var(--text)', boxShadow: '0 1px 2px rgba(14,17,22,0.06)',
    }}>
      {actor ? (
        <svg aria-hidden="true" width="12" height="12" viewBox="0 0 24 24" fill="none" stroke="#6B7380" strokeWidth="2.2" strokeLinecap="round" style={{ flex: 'none' }}>
          <circle cx="12" cy="7" r="4" /><path d="M4 21c0-4.4 3.6-8 8-8s8 3.6 8 8" />
        </svg>
      ) : (
        <svg aria-hidden="true" width="10" height="10" viewBox="0 0 10 10" style={{ flex: 'none' }}>
          {p.kind === 'component'
            ? <rect x="0.5" y="0.5" width="9" height="9" rx="2" fill={langColor(p.lang)} />
            : <circle cx="5" cy="5" r="5" fill={infra ? '#98A2B3' : langColor(p.lang)} />}
        </svg>
      )}
      <span style={{ minWidth: 0 }}>
        <b style={{ display: 'flex', alignItems: 'center', gap: 5, minWidth: 0 }} title={p.ai && p.evidence ? `${p.label} — inferido por IA de ${p.evidence.path}:${p.evidence.line}` : p.label}>
          <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>{p.label}</span>
          {p.ai && <span className="aic-badge" aria-label="inferido por IA">IA</span>}
        </b>
        <span style={{ display: 'block', fontSize: 12, color: 'var(--text-2)', overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }} title={sub}>{sub}</span>
      </span>
      {role && <span className="sr-only">{role === 'source' ? '(resaltado por el agente: origen)' : '(resaltado por el agente: afectado)'}</span>}
    </div>
  )
}

import { useState, type ReactNode } from 'react'
import type { Evidence, Finding, Severity } from '../../api/types'
import { CodeRef } from '../FileViewer'

const SEV_LABEL: Record<Severity, string> = { alto: 'Alto', medio: 'Medio', bajo: 'Bajo' }
const SEV_RANK: Record<Severity, number> = { alto: 0, medio: 1, bajo: 2 }

export const sortFindings = (fs: Finding[]) => [...fs].sort((a, b) => SEV_RANK[a.severity] - SEV_RANK[b.severity])

export function SeverityBadge({ severity }: { severity: Severity }) {
  return <span className={`gv-sev badge-${severity}`}>{SEV_LABEL[severity] ?? severity}</span>
}

/** Finding card: severity, title and the clickable code location. */
export function FindingCard({ f }: { f: Finding }) {
  return (
    <div className="gv-finding">
      <SeverityBadge severity={f.severity} />
      <div className="gv-finding-title">{f.title}</div>
      {f.evidence?.path && <span><CodeRef repo={f.evidence.repo || f.repo} path={f.evidence.path} line={f.evidence.line} lineEnd={f.evidence.line_end} /></span>}
    </div>
  )
}

/** Label + value; empty values are shown as "—". */
export function Field({ label, children }: { label: string; children?: ReactNode }) {
  const empty = children === undefined || children === null || children === '' || (Array.isArray(children) && children.length === 0)
  return (
    <div className="gv-field">
      <span className="gv-field-label">{label}</span>
      <span className="gv-field-value">{empty ? '—' : children}</span>
    </div>
  )
}

/** "Kafka · factura.emitida" → Kafka · <code>factura.emitida</code>, one entry per line. */
export function FlowLines({ items }: { items?: string[] }) {
  if (!items?.length) return null
  return (
    <>
      {items.map((s, i) => {
        const k = s.indexOf(' · ')
        return (
          <span key={i} style={{ display: 'block' }}>
            {k < 0 ? s : <>{s.slice(0, k)} · <code>{s.slice(k + 3)}</code></>}
          </span>
        )
      })}
    </>
  )
}

/** Evidence list with clickable citations, truncated with a "ver más" toggle. */
export function EvidenceList({ items, max = 6 }: { items: Evidence[]; max?: number }) {
  const [all, setAll] = useState(false)
  if (!items.length) return <span className="muted" style={{ fontSize: 13 }}>—</span>
  const shown = all ? items : items.slice(0, max)
  return (
    <>
      <ul className="gv-list">
        {shown.map((e, i) => (
          <li key={`${e.repo}/${e.path}:${e.line ?? ''}:${i}`}>
            <CodeRef repo={e.repo} path={e.path} line={e.line} lineEnd={e.line_end} label={e.line ? undefined : e.path} />
          </li>
        ))}
      </ul>
      {items.length > max && (
        <button type="button" className="gv-link-btn" style={{ alignSelf: 'flex-start' }} aria-expanded={all} onClick={() => setAll(!all)}>
          {all ? 'Ver menos' : `Ver ${items.length - max} más`}
        </button>
      )}
    </>
  )
}

/** Findings list ("Hallazgos (n)"), truncated with a toggle. */
export function FindingList({ findings, max = 3 }: { findings: Finding[]; max?: number }) {
  const [all, setAll] = useState(false)
  const sorted = sortFindings(findings)
  const shown = all ? sorted : sorted.slice(0, max)
  return (
    <>
      {shown.map((f) => <FindingCard key={f.id} f={f} />)}
      {sorted.length > max && (
        <button type="button" className="gv-link-btn" style={{ alignSelf: 'flex-start' }} aria-expanded={all} onClick={() => setAll(!all)}>
          {all ? 'Ver menos' : `Ver ${sorted.length - max} hallazgos más`}
        </button>
      )}
    </>
  )
}

/** Legend for agent highlights ("Origen del cambio" / "Afectado"). */
export function HighlightLegend({ onClear }: { onClear?: () => void }) {
  return (
    <div className="gv-legend">
      <span className="gv-legend-item"><span className="gv-legend-box" />Origen del cambio</span>
      <span className="gv-legend-item"><span className="gv-legend-box" style={{ borderColor: '#D97706' }} />Afectado</span>
      {onClear && <button type="button" className="gv-link-btn" onClick={onClear}>Quitar resaltado</button>}
    </div>
  )
}

export function LineLegend({ color, dashed, children }: { color: string; dashed?: boolean; children: ReactNode }) {
  return (
    <span className="gv-legend-item">
      <svg aria-hidden="true" width="24" height="8"><path d="M0 4h24" stroke={color} strokeWidth="2" strokeDasharray={dashed ? '4 4' : undefined} /></svg>
      {children}
    </span>
  )
}

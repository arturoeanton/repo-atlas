// Small presentational pieces shared by the Secuencia and Estados screens (mock/Sequence.dc.html, mock/State.dc.html).
import { useEffect, useRef, useState, type CSSProperties, type ReactNode } from 'react'
import type { Severity } from '../../api/types'

export const sideLabel: CSSProperties = { fontSize: 12, fontWeight: 600, letterSpacing: '0.06em', textTransform: 'uppercase', color: 'var(--text-2)' }

/** Uppercase section label used in the side panels ("Flujos detectados (4)"). */
export function SideLabel({ children, id }: { children: ReactNode; id?: string }) {
  return <div id={id} style={sideLabel}>{children}</div>
}

export const Divider = () => <div role="separator" style={{ height: 1, background: 'var(--border)' }} />

/** Diagram card (white, 12px radius) with the mock header: h2 + muted caption on the left, legend on the right. */
export function DiagramCard({ label, title, caption, legend, toolbar, children }: {
  label: string; title: string; caption?: ReactNode; legend?: ReactNode; toolbar?: ReactNode; children: ReactNode
}) {
  return (
    <section aria-label={label} style={{ flex: '999 1 640px', minWidth: 0, background: 'var(--surface)', border: '1px solid var(--border)', borderRadius: 12, overflow: 'hidden' }}>
      <div style={{ display: 'flex', flexWrap: 'wrap', alignItems: 'center', justifyContent: 'space-between', gap: 12, padding: '14px 18px', borderBottom: '1px solid var(--border)' }}>
        <div style={{ display: 'flex', alignItems: 'baseline', gap: 10, minWidth: 0 }}>
          <h2 style={{ margin: 0, fontSize: 15, fontWeight: 600 }}>{title}</h2>
          {caption && <span style={{ fontSize: 13, color: 'var(--text-2)' }}>{caption}</span>}
        </div>
        {legend && <div style={{ display: 'flex', flexWrap: 'wrap', gap: 16 }}>{legend}</div>}
      </div>
      {toolbar}
      <ScrollArea>{children}</ScrollArea>
    </section>
  )
}

// A diagram wider than its card scrolls sideways. The scroll bar is often
// hidden, so each edge that has more beyond it is shaded and says so:
// a diagram that opens cut off must not look complete.
function ScrollArea({ children }: { children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null)
  const [more, setMore] = useState({ left: false, right: false })
  useEffect(() => {
    const box = ref.current
    if (!box) return
    const check = () => {
      const left = box.scrollLeft > 4
      const right = box.scrollLeft + box.clientWidth < box.scrollWidth - 4
      setMore((m) => (m.left === left && m.right === right ? m : { left, right }))
    }
    check()
    box.addEventListener('scroll', check, { passive: true })
    const ro = typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(check)
    ro?.observe(box)
    if (box.firstElementChild) ro?.observe(box.firstElementChild)
    return () => { box.removeEventListener('scroll', check); ro?.disconnect() }
  }, [children])
  const edge = (side: 'left' | 'right'): CSSProperties => ({
    position: 'absolute', top: 0, bottom: 0, [side]: 0, width: 56, pointerEvents: 'none',
    background: `linear-gradient(to ${side}, rgba(255,255,255,0), var(--surface))`,
    display: 'flex', alignItems: 'flex-end', justifyContent: side === 'right' ? 'flex-end' : 'flex-start', padding: 8,
  })
  const tag: CSSProperties = { fontSize: 11, color: 'var(--text-2)', background: 'var(--surface)', border: '1px solid var(--border)', borderRadius: 999, padding: '2px 8px', whiteSpace: 'nowrap' }
  return (
    <div style={{ position: 'relative' }}>
      <div ref={ref} style={{ overflowX: 'auto', backgroundImage: 'radial-gradient(#E6E9EE 1px, transparent 1px)', backgroundSize: '16px 16px' }}>
        {children}
      </div>
      {more.left && <div aria-hidden="true" style={edge('left')}><span style={tag}>← sigue</span></div>}
      {more.right && <div aria-hidden="true" data-more="right" style={edge('right')}><span style={tag}>sigue →</span></div>}
    </div>
  )
}

export function LegendLine({ color, dashed, children }: { color: string; dashed?: boolean; children: ReactNode }) {
  return (
    <span style={{ display: 'inline-flex', alignItems: 'center', gap: 8, fontSize: 13, color: 'var(--text-2)' }}>
      <svg aria-hidden="true" width="24" height="8"><path d="M0 4h24" stroke={color} strokeWidth="2" strokeDasharray={dashed ? '4 4' : undefined} /></svg>
      {children}
    </span>
  )
}

export function LegendItem({ swatch, children }: { swatch: ReactNode; children: ReactNode }) {
  return <span style={{ display: 'inline-flex', alignItems: 'center', gap: 8, fontSize: 13, color: 'var(--text-2)' }}>{swatch}{children}</span>
}

/** Side panel (aside) of the mock: white card, 20px padding, 16px gap. */
export function SidePanel({ label, children }: { label: string; children: ReactNode }) {
  return (
    <aside aria-label={label} style={{ flex: '1 1 280px', minWidth: 0, display: 'flex', flexDirection: 'column', gap: 16, background: 'var(--surface)', border: '1px solid var(--border)', borderRadius: 12, padding: 20 }}>
      {children}
    </aside>
  )
}

const SEV_LABEL: Record<Severity, string> = { alto: 'Alto', medio: 'Medio', bajo: 'Bajo' }

/** Severity pill: Alto (red) / Medio (amber) / Bajo (blue). */
export function SeverityBadge({ severity }: { severity: Severity }) {
  return (
    <span className={`badge-${severity}`} style={{ fontSize: 12, fontWeight: 600, padding: '2px 8px', borderRadius: 999, whiteSpace: 'nowrap' }}>
      {SEV_LABEL[severity] ?? severity}
    </span>
  )
}

/** Confidence (alta/media/baja) → text color with ≥ 4.5:1 contrast on white. */
export function confidenceColor(c?: string): string {
  if (c === 'alta') return 'var(--ok)'
  if (c === 'media') return 'var(--warn)'
  if (c === 'baja') return 'var(--danger)'
  return 'var(--text-2)'
}

export function Pill({ children, tone = 'neutral', title }: { children: ReactNode; tone?: 'neutral' | 'danger' | 'warn' | 'ok' | 'accent'; title?: string }) {
  const tones = {
    neutral: { background: '#F1F3F6', color: 'var(--text-2)' },
    danger: { background: 'var(--danger-soft)', color: 'var(--danger)' },
    warn: { background: 'var(--warn-soft)', color: 'var(--warn)' },
    ok: { background: 'var(--ok-soft)', color: 'var(--ok)' },
    accent: { background: 'var(--accent-soft)', color: 'var(--accent)' },
  }[tone]
  return <span title={title} style={{ ...tones, fontSize: 11, fontWeight: 600, padding: '1px 6px', borderRadius: 999, whiteSpace: 'nowrap', lineHeight: '16px' }}>{children}</span>
}

/** Approximate rendered width of 12px JetBrains Mono text (used for layout before paint). */
export const monoWidth = (text: string, px = 12) => Math.ceil(text.length * px * 0.6)

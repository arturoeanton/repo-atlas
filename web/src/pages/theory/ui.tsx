// Small presentational pieces shared by Teoría, Casos de uso and Métricas.
import type { CSSProperties, ReactNode } from 'react'
import { es1 } from '../../lib'
import './ui.css'

export type PillTone = 'blue' | 'warn' | 'danger' | 'ok' | 'neutral'

export function Pill({ tone, children, title }: { tone: PillTone; children: ReactNode; title?: string }) {
  return <span className={`ra-pill ra-pill-${tone}`} title={title}>{children}</span>
}

export function Section({ title, aside, children, style, labelledBy }: { title: ReactNode; aside?: ReactNode; children?: ReactNode; style?: CSSProperties; labelledBy?: string }) {
  return (
    <section className="ra-section" style={style} aria-labelledby={labelledBy}>
      <div className="ra-section-head">
        <h2 id={labelledBy}>{title}</h2>
        {aside !== undefined && <span>{aside}</span>}
      </div>
      {children}
    </section>
  )
}

/** 8px coloured dot used for languages / infra. */
export function Dot({ color }: { color: string }) {
  return (
    <svg aria-hidden="true" width="8" height="8" viewBox="0 0 10 10" style={{ flex: 'none' }}>
      <circle cx="5" cy="5" r="5" fill={color} />
    </svg>
  )
}

export function Chevron() {
  return (
    <svg aria-hidden="true" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="#98A2B3" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
      <path d="m9 6 6 6-6 6" />
    </svg>
  )
}

/** Integer as is, otherwise one decimal with Spanish comma. */
export const esNum = (v: number) => (Number.isInteger(v) ? String(v) : es1(v))

/** ["3","7"] → "3 y 7"; ["1","2","3"] → "1, 2 y 3". */
export function esList(items: (string | number)[]): string {
  const s = items.map(String)
  if (s.length <= 1) return s.join('')
  return `${s.slice(0, -1).join(', ')} y ${s[s.length - 1]}`
}

const escapeRe = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')

/**
 * Renders generated text: `code` and **bold** markers, plus the given terms
 * (repo names) as inline code, as the mock does.
 */
export function RichText({ text, terms = [], codeStyle }: { text: string; terms?: string[]; codeStyle?: CSSProperties }) {
  const sorted = [...new Set(terms.filter(Boolean))].sort((a, b) => b.length - a.length)
  const termRe = sorted.length ? `|(?<![\\w-])(?:${sorted.map(escapeRe).join('|')})(?![\\w-])` : ''
  const re = new RegExp(`\`([^\`]+)\`|\\*\\*([^*]+)\\*\\*${termRe}`, 'g')
  const out: ReactNode[] = []
  let last = 0
  let m: RegExpExecArray | null
  let k = 0
  while ((m = re.exec(text))) {
    if (m.index > last) out.push(text.slice(last, m.index))
    if (m[1] !== undefined) out.push(<code key={k++} style={codeStyle}>{m[1]}</code>)
    else if (m[2] !== undefined) out.push(<b key={k++}>{m[2]}</b>)
    else out.push(<code key={k++} style={codeStyle}>{m[0]}</code>)
    last = m.index + m[0].length
  }
  if (last < text.length) out.push(text.slice(last))
  return <>{out}</>
}

export { Loading } from '../../components/Status'

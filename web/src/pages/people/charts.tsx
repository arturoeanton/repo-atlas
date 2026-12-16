// GitHub-like activity charts in plain SVG, in the app palette: weekly
// commits, a contributions calendar and small multiples per person.
import { useState, type ReactNode } from 'react'
import type { PeoplePerson, PeopleRepo } from '../../api/types'
import { Avatar, displayName, longDate } from './ui'

type Tip = { x: number; y: number; text: ReactNode } | null

function Tooltip({ tip }: { tip: Tip }) {
  if (!tip) return null
  return <div className="pp-tip" role="tooltip" style={{ left: tip.x, top: tip.y }}>{tip.text}</div>
}

const commitsLabel = (n: number) => `${n} ${n === 1 ? 'commit' : 'commits'}`

/** Weekly commits: thin bars anchored to the baseline, hover per week. */
export function WeeklyBars({ weeks }: { weeks: PeopleRepo['activity_weekly'] }) {
  const [tip, setTip] = useState<Tip>(null)
  const W = 720
  const H = 132
  const top = 8
  const base = H - 22
  const maxV = Math.max(1, ...weeks.map((w) => w.commits))
  const step = W / Math.max(1, weeks.length)
  const bw = Math.max(3, step - 4)
  const ticks = weeks.map((w, i) => ({ i, w })).filter(({ w, i }) => i > 1 && w.week.slice(8, 10) <= '07')
  return (
    <div className="pp-chart" onMouseLeave={() => setTip(null)}>
      <svg viewBox={`0 0 ${W} ${H}`} width="100%" style={{ display: 'block', height: 'auto' }} role="img" aria-label={`Commits por semana: ${weeks.reduce((a, w) => a + w.commits, 0)} en ${weeks.length} semanas`}>
        {[0.5, 1].map((f) => <line key={f} x1={0} x2={W} y1={base - (base - top) * f} y2={base - (base - top) * f} className="pp-grid" />)}
        <line x1={0} x2={W} y1={base} y2={base} className="pp-axis" />
        {weeks.map((w, i) => {
          const h = w.commits ? Math.max(3, ((base - top) * w.commits) / maxV) : 0
          const x = i * step + (step - bw) / 2
          return (
            <g key={w.week}
              onMouseEnter={(e) => {
                const r = (e.currentTarget.ownerSVGElement as SVGSVGElement).getBoundingClientRect()
                setTip({ x: ((x + bw / 2) / W) * r.width, y: Math.max(0, ((base - h) / H) * r.height - 8), text: <><b>{commitsLabel(w.commits)}</b> · {w.authors} {w.authors === 1 ? 'persona' : 'personas'}<br /><span>semana del {longDate(w.week)}</span></> })
              }}>
              <rect x={i * step} y={top} width={step} height={base - top} fill="transparent" />
              {h > 0 && <rect x={x} y={base - h} width={bw} height={h} rx={Math.min(3, bw / 2)} className="pp-bar" />}
            </g>
          )
        })}
        {ticks.map(({ i, w }) => (
          <text key={w.week} x={i * step + 2} y={H - 6} className="pp-tick">{['ene', 'feb', 'mar', 'abr', 'may', 'jun', 'jul', 'ago', 'sept', 'oct', 'nov', 'dic'][Number(w.week.slice(5, 7)) - 1]}</text>
        ))}
        <text x={W - 2} y={top + 10} textAnchor="end" className="pp-tick">{maxV}</text>
      </svg>
      <Tooltip tip={tip} />
    </div>
  )
}

const LEVELS = ['var(--pp-c0)', 'var(--pp-c1)', 'var(--pp-c2)', 'var(--pp-c3)', 'var(--pp-c4)']

/** Contributions calendar: one cell per day, weeks as columns (Mon–Sun). */
export function Calendar({ weeks, days }: { weeks: PeopleRepo['activity_weekly']; days: PeopleRepo['calendar'] }) {
  const [tip, setTip] = useState<Tip>(null)
  const counts = new Map(days.map((d) => [d.date, d.commits]))
  const maxV = Math.max(1, ...days.map((d) => d.commits))
  const level = (n: number) => (n <= 0 ? 0 : Math.min(4, Math.ceil((n / maxV) * 4)))
  const cell = 11
  const gap = 3
  const left = 26
  const W = left + weeks.length * (cell + gap)
  const H = 7 * (cell + gap) + 16
  const today = new Date().toISOString().slice(0, 10)
  return (
    <div className="pp-chart" onMouseLeave={() => setTip(null)}>
      <div style={{ overflowX: 'auto', position: 'relative' }}>
        <svg width={W} height={H} role="img" aria-label={`Calendario de contribuciones: ${days.length} días con commits`}>
          {['lun', 'mié', 'vie'].map((d, i) => <text key={d} x={0} y={16 + (i * 2) * (cell + gap) + cell - 2} className="pp-tick">{d}</text>)}
          {weeks.map((w, wi) => {
            const monday = new Date(`${w.week}T12:00:00Z`)
            return Array.from({ length: 7 }, (_, di) => {
              const dt = new Date(monday.getTime() + di * 86_400_000).toISOString().slice(0, 10)
              if (dt > today) return null
              const n = counts.get(dt) ?? 0
              const x = left + wi * (cell + gap)
              const y = 16 + di * (cell + gap)
              return (
                <rect key={dt} x={x} y={y} width={cell} height={cell} rx={2.5} fill={LEVELS[level(n)]} className="pp-cell"
                  onMouseEnter={() => setTip({ x: x + cell / 2, y: y - 6, text: <><b>{n ? commitsLabel(n) : 'Sin commits'}</b><br /><span>{longDate(dt)}</span></> })} />
              )
            })
          })}
          {weeks.map((w, wi) => (wi > 1 && w.week.slice(8, 10) <= '07' ? <text key={w.week} x={left + wi * (cell + gap)} y={10} className="pp-tick">{['ene', 'feb', 'mar', 'abr', 'may', 'jun', 'jul', 'ago', 'sept', 'oct', 'nov', 'dic'][Number(w.week.slice(5, 7)) - 1]}</text> : null))}
        </svg>
      </div>
      <div className="pp-legend" aria-hidden="true">
        <span>Menos</span>{LEVELS.map((c) => <i key={c} style={{ background: c }} />)}<span>Más</span>
      </div>
      <Tooltip tip={tip} />
    </div>
  )
}

/** Small multiple: one person's weekly commits (same scale for everyone). */
export function Sparkline({ values, maxV, label }: { values: number[]; maxV: number; label: string }) {
  const W = 220
  const H = 34
  const step = W / Math.max(1, values.length)
  const bw = Math.max(1.5, step - 1.5)
  return (
    <svg viewBox={`0 0 ${W} ${H}`} width="100%" height={H} preserveAspectRatio="none" role="img" aria-label={label}>
      <line x1={0} x2={W} y1={H - 1} y2={H - 1} className="pp-axis" />
      {values.map((v, i) => (v > 0 ? <rect key={i} x={i * step} y={H - 1 - Math.max(2, ((H - 4) * v) / maxV)} width={bw} height={Math.max(2, ((H - 4) * v) / maxV)} rx={1} className="pp-bar" /> : null))}
    </svg>
  )
}

/** Contributors over time: small multiples, most recently active first. */
export function ContributorMultiples({ people }: { people: PeoplePerson[] }) {
  const shown = people.filter((p) => !p.bot && p.weekly.some((v) => v > 0)).slice(0, 6)
  const maxV = Math.max(1, ...shown.flatMap((p) => p.weekly))
  if (shown.length === 0) return <p className="ra-note">Nadie hizo commits en estas semanas.</p>
  return (
    <ul className="pp-multiples">
      {shown.map((p) => (
        <li key={p.id}>
          <div className="pp-multiples-head"><Avatar person={p} size={20} /><span>{displayName(p)}</span></div>
          <Sparkline values={p.weekly} maxV={maxV} label={`Actividad semanal de ${displayName(p)}`} />
        </li>
      ))}
    </ul>
  )
}

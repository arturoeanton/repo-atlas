// State machine diagram: grid layout rendered as SVG edges + HTML state pills (mock/State.dc.html).
import { useMemo } from 'react'
import type { MachineState, StateMachine, Transition } from '../../api/types'
import { Pill } from '../sequence/ui'
import { ANY_STATE, STATE_H, STATE_W, layoutMachine, stateLabel, triggerLabel, type Pt } from './layout'

const EDGE = '#6B7380'
const OFF = '#B42318'
export const AI_EDGE = '#6941C6'

export function transitionAria(t: Transition): string {
  return `De ${stateLabel(t.from)} a ${t.to} al ${triggerLabel(t.trigger)}${t.dominant ? '' : ' (fuera del patrón dominante)'}${t.guarded ? '' : ', sin guardia'}${t.ai ? ', inferida por IA' : ''}`
}

const pathOf = (pts: Pt[]) => pts.map((p, i) => `${i ? 'L' : 'M'} ${p.x} ${p.y}`).join(' ')

interface Props {
  machine: StateMachine
  selected: number | null
  onSelect: (index: number) => void
}

export function StateDiagram({ machine, selected, onSelect }: Props) {
  const layout = useMemo(() => layoutMachine(machine), [machine])

  const transitions = machine.transitions ?? []
  const summary = `Máquina de estados ${machine.name}: ${(machine.states ?? []).length} estados y ${transitions.length} transiciones` +
    (transitions.some((t) => !t.dominant) ? `; ${transitions.filter((t) => !t.dominant).length} fuera del patrón dominante` : '')
  const init = layout.initial

  return (
    <div style={{ position: 'relative', width: layout.width, height: layout.height, minWidth: '100%' }}>
      <svg role="img" aria-label={summary} width={layout.width} height={layout.height} style={{ position: 'absolute', inset: 0, overflow: 'visible' }}>
        <title>{summary}</title>
        <defs>
          {[['n', EDGE], ['off', OFF], ['sel', 'var(--accent)'], ['ai', AI_EDGE]].map(([k, c]) => (
            <marker key={k} id={`st-head-${k}`} orient="auto" markerWidth="5" markerHeight="5" refX="2" refY="2" overflow="visible">
              <path d="M0 0 L4 2 L0 4 Z" fill={c} />
            </marker>
          ))}
        </defs>
        {init && <path d={`M ${init.x + 16} ${init.y + 8} H ${init.x + 43}`} stroke={EDGE} strokeWidth={2} strokeLinecap="round" markerEnd="url(#st-head-n)" />}
        {layout.edges.map((e) => {
          if (e.points.length < 2) return null
          const t = transitions[e.index]
          const off = t && !t.dominant
          const sel = t && e.index === selected
          // Shorten the last segment so the arrow head ends at the border.
          const pts = e.points.slice()
          const a = pts[pts.length - 2]
          const b = pts[pts.length - 1]
          const len = Math.hypot(b.x - a.x, b.y - a.y) || 1
          pts[pts.length - 1] = { x: b.x - ((b.x - a.x) / len) * 5, y: b.y - ((b.y - a.y) / len) * 5 }
          const color = sel ? 'var(--accent)' : off ? OFF : t.ai ? AI_EDGE : EDGE
          return (
            <g key={e.index} data-transition={`${t.from}->${t.to}`} onClick={() => onSelect(e.index)} style={{ cursor: 'pointer' }}>
              <path d={pathOf(pts)} fill="none" stroke="transparent" strokeWidth={14} />
              <path d={pathOf(pts)} fill="none" stroke={color} strokeWidth={sel ? 2.5 : 2} strokeLinecap="round" strokeLinejoin="round"
                strokeDasharray={t.ai ? '2 4' : !t.guarded ? '6 5' : undefined} markerEnd={`url(#st-head-${sel ? 'sel' : off ? 'off' : t.ai ? 'ai' : 'n'})`} />
            </g>
          )
        })}
      </svg>

      {init && <div role="img" aria-label="Estado inicial" style={{ position: 'absolute', left: init.x, top: init.y, width: 16, height: 16, borderRadius: '50%', background: 'var(--text)' }} />}

      {(machine.states ?? []).map((s) => {
        const n = layout.states[s.name]
        return n ? <StateBox key={s.name} s={s} x={n.x} y={n.y} w={STATE_W} h={STATE_H} /> : null
      })}
      {layout.states[ANY_STATE] && (
        <div data-state={ANY_STATE} title="El código escribe el estado sin comprobar cuál tenía antes" style={{
          position: 'absolute', left: layout.states[ANY_STATE].x, top: layout.states[ANY_STATE].y, width: STATE_W, height: STATE_H,
          display: 'flex', alignItems: 'center', justifyContent: 'center', textAlign: 'center', padding: '8px 16px',
          border: '1px dashed var(--border-strong)', borderRadius: 32, background: 'var(--surface-2, #F7F8FA)', color: 'var(--text-2)', fontSize: 13, fontStyle: 'italic',
        }}>cualquier estado</div>
      )}

      {layout.edges.map((e) => {
        const t = transitions[e.index]
        const off = !t.dominant
        const sel = e.index === selected
        return (
          <button key={`l-${e.index}`} type="button" aria-pressed={sel} aria-label={transitionAria(t)} title={transitionAria(t)} onClick={() => onSelect(e.index)}
            style={{
              position: 'absolute', left: e.label.x, top: e.label.y, width: e.label.w, height: 18, padding: '0 6px',
              display: 'inline-flex', alignItems: 'center', justifyContent: e.label.align === 'center' ? 'center' : e.label.align === 'left' ? 'flex-start' : 'flex-end', whiteSpace: 'nowrap',
              fontFamily: 'var(--mono)', fontSize: 12, lineHeight: '16px', cursor: 'pointer', borderRadius: 999,
              color: sel ? 'var(--accent)' : off ? OFF : t.ai ? AI_EDGE : 'var(--text)', fontWeight: off || sel ? 600 : 400,
              background: sel ? 'var(--accent-soft)' : off ? '#FEF3F2' : 'var(--surface)',
              border: `1px solid ${sel ? 'var(--accent)' : off ? '#F1B5AE' : 'transparent'}`,
            }}>
            {t.ai && <span aria-hidden="true" style={{ fontFamily: 'var(--font)', fontSize: 10, fontWeight: 700, marginRight: 4 }}>IA</span>}{triggerLabel(t.trigger)}
          </button>
        )
      })}
    </div>
  )
}

function StateBox({ s, x, y, w, h }: { s: MachineState; x: number; y: number; w: number; h: number }) {
  const untested = !s.tested
  return (
    <div data-state={s.name} style={{
      position: 'absolute', left: x, top: y, width: w, height: h, padding: '8px 16px', display: 'flex', alignItems: 'center', justifyContent: 'center', textAlign: 'center',
      background: untested ? '#FEF3F2' : 'var(--surface)', border: s.final ? '2px solid var(--text)' : `1px solid ${untested ? '#F1B5AE' : 'var(--border-strong)'}`,
      borderRadius: 32, fontSize: 14, lineHeight: '20px', color: 'var(--text)',
    }}>
      <span style={{ minWidth: 0 }}>
        <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6, maxWidth: '100%' }}>
          <b style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }} title={s.name}>{s.name}</b>
          {s.final && <Pill>final</Pill>}
          {s.initial && <Pill>inicial</Pill>}
        </span>
        <br />
        {untested
          ? <span style={{ fontSize: 12, fontWeight: 600, color: 'var(--danger)' }}>sin tests</span>
          : <span style={{ fontSize: 12, color: 'var(--text-2)' }}>con tests</span>}
      </span>
    </div>
  )
}

// Estados: detected state machines, their transitions and alerts (mock/State.dc.html).
import { useEffect } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { useNavigate, useParams } from 'react-router-dom'
import { api, completeStates, useMachine, useMachines, useStatesAI, useTopology, useWorkspace } from '../api/client'
import { AICompletion } from '../components/AICompletion'
import type { Finding, MachineDetail, MachineSummary, Transition } from '../api/types'
import { CodeRef } from '../components/FileViewer'
import { useHighlights } from '../components/Highlight'
import { WorkspaceLayout } from '../components/WorkspaceLayout'
import { baseName, langColor } from '../lib'
import { DiagramCard, Divider, LegendItem, LegendLine, Pill, SeverityBadge, SidePanel, SideLabel, confidenceColor } from './sequence/ui'
import { StateDiagram } from './states/StateDiagram'
import { ANY_STATE, stateLabel, triggerLabel } from './states/layout'
import { AI_EDGE } from './states/StateDiagram'
import { QueryError } from '../components/Status'
import { useUrlParam } from '../components/useUrlParam'

export default function StatesPage() {
  const { workspace = 'acme', machine: machineParam } = useParams()
  const navigate = useNavigate()
  const ws = useWorkspace(workspace)
  const rid = ws.data?.result_id
  const machines = useMachines(workspace, rid)
  const machineId = machineParam ?? ''
  const detail = useMachine(workspace, rid, machineId)

  // Default machine: the first of the list.
  const fallback = machines.data?.[0]?.id ?? ws.data?.machines?.[0]?.id
  useEffect(() => {
    if (!machineParam && fallback) navigate(`/w/${workspace}/states/${encodeURIComponent(fallback)}`, { replace: true })
  }, [machineParam, fallback, workspace, navigate])

  const m = detail.data?.machine
  const origin = m?.source === 'sql' ? `columna ${m.name} (SQL)` : m?.source === 'ia' ? `${m.name} (inferida por IA)` : `enum ${m?.name}`
  const subtitle = m ? `Entidad «${m.entity || m.name}» · ${origin} en ${m.repo || detail.data?.repo || '—'}` : undefined

  return (
    <WorkspaceLayout title="Mapa de arquitectura" subtitle={subtitle}
      exportView={{ view: 'states', params: { id: machineId } }} agent={{ view: 'states', machine: machineId }}>
      {() => (
        <StatesBody key={machineId} workspace={workspace} rid={rid} machineId={machineId} machines={machines.data} machinesError={machines.error as Error | null}
          detail={detail.data} loading={detail.isLoading || !machineParam} error={detail.error as Error | null} />
      )}
    </WorkspaceLayout>
  )
}

interface BodyProps {
  workspace: string; rid?: number; machineId: string; machines?: MachineSummary[]; machinesError: Error | null
  detail?: MachineDetail; loading: boolean; error: Error | null
}

function StatesBody({ workspace, rid, machineId, machines, machinesError, detail, loading, error }: BodyProps) {
  const navigate = useNavigate()
  const { roleOf } = useHighlights()
  const topo = useTopology(workspace, rid)
  // ?t=<index>: the selected transition is linkable.
  const [tParam, setT] = useUrlParam('t')
  const selected = tParam !== undefined && /^\d+$/.test(tParam) ? Number(tParam) : null
  const setSelected = (i: number | null) => setT(i === null ? undefined : String(i))
  const m = detail?.machine
  const states = m?.states ?? []
  const transitions = m?.transitions ?? []
  const alerts = m?.alerts ?? []
  const untested = states.filter((s) => !s.tested)
  const offPattern = transitions.filter((t) => !t.dominant).length
  const langOf = (repo: string) => (detail?.repo === repo && detail.lang) || topo.data?.nodes.find((n) => n.id === `repo:${repo}`)?.lang

  if (machinesError) return <QueryError error={machinesError} what="las máquinas de estado" />
  const completion = <StatesCompletion workspace={workspace} rid={rid} machineId={machineId} empty={machines?.length === 0} />
  if (machines && machines.length === 0) return (
    <>
      <div className="card empty">
        No se detectaron máquinas de estado: el código no declara enums de estado (<code>*Status</code>, <code>*State</code>…) ni cambia estados en SQL (<code>UPDATE … SET status = '…'</code>).
      </div>
      {completion}
    </>
  )

  return (
    <>
      {completion}
      <div style={{ display: 'flex', flexWrap: 'wrap', gap: 20, alignItems: 'flex-start' }}>
        <DiagramCard label="Diagrama de estados" title="Diagrama de estados"
          caption={m ? `${states.length} ${states.length === 1 ? 'estado' : 'estados'} · ${transitions.length} ${transitions.length === 1 ? 'transición' : 'transiciones'}` : undefined}
          legend={<>
            <LegendLine color="#6B7380">Transición</LegendLine>
            {offPattern > 0 && <LegendLine color="#B42318">Fuera de patrón</LegendLine>}
            {transitions.some((t) => !t.guarded) && <LegendLine color="#6B7380" dashed>Sin guardia</LegendLine>}
            {transitions.some((t) => t.ai) && <LegendLine color={AI_EDGE} dashed>Inferida por IA</LegendLine>}
            <LegendItem swatch={<span style={{ width: 14, height: 14, border: '2px solid var(--text)', borderRadius: '50%' }} />}>Estado final</LegendItem>
            {untested.length > 0 && <LegendItem swatch={<span style={{ width: 14, height: 14, background: '#FEF3F2', border: '1px solid #F1B5AE', borderRadius: '50%' }} />}>Sin tests</LegendItem>}
          </>}>
          {error ? <div className="error-box" style={{ margin: 16 }}>{error.message}</div>
            : !m ? <div className="empty">{loading ? 'Cargando máquina de estados…' : 'Selecciona una máquina de estados.'}</div>
            : states.length === 0 ? <div className="empty">Esta máquina no tiene estados detectados.</div>
            : <StateDiagram machine={m} selected={selected} onSelect={setSelected} />}
        </DiagramCard>

        <SidePanel label="Máquinas de estado y alertas">
          <SideLabel id="machines-label">Máquinas de estado detectadas ({machines?.length ?? '—'})</SideLabel>
          <div role="group" aria-labelledby="machines-label" style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
            {!machines && <div className="muted" style={{ fontSize: 13 }}>Cargando…</div>}
            {machines?.map((x) => {
              const active = x.id === machineId
              const role = roleOf(`repo:${x.repo}`)
              return (
                <button key={x.id} type="button" aria-pressed={active} onClick={() => navigate(`/w/${workspace}/states/${encodeURIComponent(x.id)}`)}
                  data-highlight={role}
                  style={{
                    display: 'flex', alignItems: 'center', gap: 10, width: '100%', padding: '10px 12px', borderRadius: 8, cursor: 'pointer', textAlign: 'left', color: 'var(--text)',
                    border: `1px solid ${active ? 'var(--accent)' : role ? '#D9822B' : 'var(--border)'}`,
                    background: active ? 'var(--accent-soft)' : role ? 'var(--warn-soft)' : 'var(--surface)',
                    boxShadow: role && !active ? 'inset 3px 0 0 #D9822B' : undefined,
                  }}>
                  <svg aria-hidden="true" width="8" height="8" viewBox="0 0 10 10" style={{ flex: 'none' }}><circle cx="5" cy="5" r="5" fill={langColor(langOf(x.repo))} /></svg>
                  <span style={{ flex: 1, minWidth: 0, display: 'flex', flexDirection: 'column', gap: 2 }}>
                    <span style={{ fontSize: 14, fontWeight: 600 }}>{x.entity || x.name}</span>
                    <code style={{ fontSize: 12, color: 'var(--text-2)', overflowWrap: 'anywhere' }}>{x.name} · {x.repo}</code>
                  </span>
                  <span style={{ display: 'flex', flexDirection: 'column', alignItems: 'flex-end', gap: 2, flex: 'none' }}>
                    <span style={{ fontSize: 12, color: 'var(--text-2)' }}>{x.states} {x.states === 1 ? 'estado' : 'estados'}</span>
                    {x.alerts > 0 && <Pill tone="danger">{x.alerts} {x.alerts === 1 ? 'alerta' : 'alertas'}</Pill>}
                  </span>
                  {role && <span className="sr-only">(resaltada por el agente)</span>}
                </button>
              )
            })}
          </div>
          <Divider />
          <SideLabel>Alertas</SideLabel>
          {!m ? <div className="muted" style={{ fontSize: 13 }}>—</div>
            : alerts.length === 0 ? <div className="muted" style={{ fontSize: 13 }}>Sin alertas para esta máquina.</div>
            : <ul aria-label="Alertas" style={{ listStyle: 'none', margin: 0, padding: 0, display: 'flex', flexDirection: 'column', gap: 8 }}>
                {alerts.map((a) => <AlertCard key={a.id} a={a} />)}
              </ul>}
        </SidePanel>
      </div>

      {m && transitions.length > 0 && (
        <TransitionsTable transitions={transitions} selected={selected} onSelect={setSelected} dominantFile={m.dominant_file} />
      )}
      {m && untested.length > 0 && (
        <div className="card" style={{ padding: '14px 18px', fontSize: 13, color: 'var(--text-2)', display: 'flex', flexWrap: 'wrap', gap: 8, alignItems: 'center' }}>
          <span>Estados sin pruebas ({untested.length}):</span>
          {untested.map((s) => <code key={s.name} className="chip" style={{ fontFamily: 'var(--mono)', background: '#FEF3F2', color: 'var(--danger)' }}>{s.name}</code>)}
        </div>
      )}
    </>
  )
}

function AlertCard({ a }: { a: Finding }) {
  return (
    <li style={{ display: 'flex', flexDirection: 'column', gap: 6, padding: 12, border: '1px solid var(--border)', borderRadius: 8 }}>
      <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}><SeverityBadge severity={a.severity} /></div>
      <div style={{ fontSize: 13, lineHeight: '19px', overflowWrap: 'anywhere' }}>{a.title}</div>
      {a.evidence?.path
        ? <CodeRef repo={a.evidence.repo} path={a.evidence.path} line={a.evidence.line} lineEnd={a.evidence.line_end} />
        : <span className="muted" style={{ fontSize: 12 }}>—</span>}
    </li>
  )
}

function TransitionsTable({ transitions, selected, onSelect, dominantFile }: { transitions: Transition[]; selected: number | null; onSelect: (i: number) => void; dominantFile?: string }) {
  return (
    <section aria-label="Transiciones" className="card" style={{ overflow: 'hidden' }}>
      <div style={{ display: 'flex', flexWrap: 'wrap', alignItems: 'baseline', gap: 10, padding: '14px 18px', borderBottom: '1px solid var(--border)' }}>
        <h2 style={{ margin: 0, fontSize: 15, fontWeight: 600 }}>Transiciones</h2>
        <span style={{ fontSize: 13, color: 'var(--text-2)' }}>
          {transitions.length} detectadas{dominantFile ? <> · patrón dominante en <code>{baseName(dominantFile)}</code></> : null}
        </span>
      </div>
      <div style={{ overflowX: 'auto', position: 'relative' }}>
        <table className="table">
          <thead>
            <tr><th scope="col">Desde</th><th scope="col">Hacia</th><th scope="col">Disparador</th><th scope="col">Guardia</th><th scope="col">Patrón</th><th scope="col">Confianza</th><th scope="col">Evidencia</th></tr>
          </thead>
          <tbody>
            {transitions.map((t, i) => {
              const sel = i === selected
              const off = !t.dominant
              return (
                <tr key={i} data-selected={sel || undefined} style={{ background: sel ? 'var(--accent-soft)' : off ? '#FEF3F2' : undefined, boxShadow: off ? 'inset 3px 0 0 #B42318' : undefined }}>
                  <td>{t.from === ANY_STATE ? <span className="muted" style={{ fontSize: 12, fontStyle: 'italic' }}>{stateLabel(t.from)}</span> : <code style={{ fontSize: 12 }}>{t.from}</code>}</td>
                  <td><code style={{ fontSize: 12 }}>{t.to}</code></td>
                  <td>
                    <button type="button" onClick={() => onSelect(i)} aria-pressed={sel} aria-label={`Ver en el diagrama: ${stateLabel(t.from)} → ${t.to}, ${triggerLabel(t.trigger)}`}
                      style={{ border: 0, background: 'none', padding: 0, cursor: 'pointer', fontFamily: 'var(--mono)', fontSize: 12, color: off ? 'var(--danger)' : 'var(--text)', fontWeight: off ? 600 : 400, textDecoration: 'underline dotted' }}>
                      {triggerLabel(t.trigger)}
                    </button>
                  </td>
                  <td style={{ fontSize: 13 }}>{t.guarded ? 'Sí' : <span style={{ color: 'var(--danger)', fontWeight: 600 }}>No</span>}</td>
                  <td>{t.ai ? <span title={t.note} style={{ display: 'inline-flex', gap: 6, alignItems: 'center' }}><span className="aic-badge">IA</span>{t.note && <span style={{ fontSize: 12, color: 'var(--text-2)' }}>{t.note}</span>}</span> : off ? <Pill tone="danger">fuera de patrón</Pill> : <Pill>dominante</Pill>}</td>
                  <td style={{ fontSize: 13, color: confidenceColor(t.confidence), fontWeight: 600 }}>{t.confidence || '—'}</td>
                  <td>{t.evidence?.path ? <CodeRef repo={t.evidence.repo} path={t.evidence.path} line={t.evidence.line} lineEnd={t.evidence.line_end} /> : '—'}</td>
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>
    </section>
  )
}

/** «Completar con IA»: state writes the detector could not follow (literals in code, SET status = $1). */
function StatesCompletion({ workspace, rid, machineId, empty }: { workspace: string; rid?: number; machineId: string; empty: boolean }) {
  const st = useStatesAI(workspace, rid)
  const qc = useQueryClient()
  const navigate = useNavigate()
  const d = st.data
  if (!d) return null
  if (d.ai) {
    return <AICompletion title="" onRun={async () => undefined} done={{ added: d.ai.added, rejected: d.ai.rejected, provider: d.ai.provider, model: d.ai.model, noun: ['transición', 'transiciones'] }} />
  }
  if (d.gap_files === 0) return null
  const parts = [
    d.gap_files > 0 && `${d.gap_files} ${d.gap_files === 1 ? 'archivo cambia' : 'archivos cambian'} estados con texto en el código`,
    d.dynamic > 0 && `${d.dynamic} ${d.dynamic === 1 ? 'UPDATE escribe' : 'UPDATE escriben'} un estado que llega por parámetro`,
  ].filter(Boolean)
  const run = async () => {
    await completeStates(workspace)
    await qc.invalidateQueries({ queryKey: ['ws', workspace, rid] })
    if (empty) {
      const list = await api<MachineSummary[]>(`/api/workspaces/${encodeURIComponent(workspace)}/state-machines`)
      if (list?.[0]) navigate(`/w/${workspace}/states/${encodeURIComponent(list[0].id)}`, { replace: true })
    } else if (machineId) {
      await qc.invalidateQueries({ queryKey: ['ws', workspace, rid, `state-machines/${encodeURIComponent(machineId)}`] })
    }
  }
  return (
    <AICompletion title={empty ? 'El código cambia estados que el análisis no pudo seguir' : 'Hay cambios de estado que el análisis no pudo seguir'} gaps={d.gaps} onRun={run}>
      {parts.join(' y ')}.
    </AICompletion>
  )
}

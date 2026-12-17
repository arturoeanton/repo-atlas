// Secuencia: every endpoint (HTTP, gRPC, consumers, crons) with its reconstructed sequence diagram (mock/Sequence.dc.html).
import { SqlBlock, SqlExplain } from '../components/SqlExplain'
import { useEffect, useMemo, useState } from 'react'
import { useNavigate, useParams, useSearchParams } from 'react-router-dom'
import { completeURLs, useFlow, useFlows, useTopology, useURLsAI, useWorkspace } from '../api/client'
import { ClientEntry } from './topology/ClientEntry'
import { useQueryClient } from '@tanstack/react-query'
import { AICompletion } from '../components/AICompletion'
import type { DbQuery, Finding, Flow, FlowDetail, FlowStep, FlowSummary, Participant } from '../api/types'
import { CodeRef } from '../components/FileViewer'
import { WorkspaceLayout } from '../components/WorkspaceLayout'
import { shortPath } from '../lib'
import { EndpointExplorer } from './sequence/EndpointExplorer'
import { SequenceDiagram } from './sequence/SequenceDiagram'
import { LEVELS, nativeLevel, project, remap, type Level } from './sequence/levels'
import '../components/graph/graph.css'
import { DiagramCard, LegendLine, Pill, SeverityBadge, SidePanel, SideLabel, confidenceColor } from './sequence/ui'

const KIND_LABEL: Record<string, string> = { call: 'Llamada', return: 'Respuesta', event: 'Evento', error: 'Final de error' }

export default function SequencePage() {
  const { workspace = 'acme', flow: flowParam } = useParams()
  const [search] = useSearchParams()
  const navigate = useNavigate()
  const ws = useWorkspace(workspace)
  const rid = ws.data?.result_id
  const flows = useFlows(workspace, rid)
  const flowId = flowParam ?? ''
  const detail = useFlow(workspace, rid, flowId)

  // Default flow: the critical one (else the first).
  const fallback = ws.data?.flows?.find((f) => f.critical)?.id ?? flows.data?.find((f) => f.critical)?.id ?? flows.data?.[0]?.id ?? ws.data?.flows?.[0]?.id
  useEffect(() => {
    if (!flowParam && fallback) navigate(`/w/${workspace}/sequence/${encodeURIComponent(fallback)}`, { replace: true })
  }, [flowParam, fallback, workspace, navigate])

  const flow = detail.data?.flow
  const subtitle = flow ? flowSubtitle(flow) : undefined

  return (
    <WorkspaceLayout title="Mapa de arquitectura" subtitle={subtitle}
      exportView={{ view: 'sequence', params: { id: flowId } }} agent={{ view: 'sequence', flow: flowId }}>
      {() => (
        <SequenceBody key={flowId} workspace={workspace} flowId={flowId} flows={flows.data} flowsError={flows.error as Error | null}
          detail={detail.data} loading={detail.isLoading || (!flowParam && !flows.isError)} error={detail.error as Error | null}
          initialStep={Number(search.get('step')) || null} />
      )}
    </WorkspaceLayout>
  )
}

const LEVEL_KEY = 'repoatlas.sequence.level'

function storedLevel(): Level | null {
  try {
    const v = localStorage.getItem(LEVEL_KEY)
    return LEVELS.some((l) => l.value === v) ? (v as Level) : null
  } catch { return null }
}

function flowSubtitle(flow: Flow): string {
  const parts = flow.participants ?? []
  const repos = flow.repos?.length || parts.filter((p) => p.kind === 'repo').length
  const comps = parts.filter((p) => p.kind === 'component').length
  const infra = parts.filter((p) => p.kind === 'infra')
  const ext = parts.filter((p) => p.kind === 'ext')
  const infraTxt = (infra.length ? ` y ${infra.length} ${infra.length === 1 ? 'componente' : 'componentes'} de infraestructura (${infra.map((p) => p.label).join(', ')})` : '')
    + (ext.length ? ` · ${ext.length} ${ext.length === 1 ? 'API externa' : 'APIs externas'}` : '')
  const compTxt = comps ? ` · ${comps} ${comps === 1 ? 'componente interno' : 'componentes internos'}` : ''
  const verb = repos > 1 ? 'cruza' : 'en'
  return `Flujo «${flow.name}» · ${verb} ${repos} ${repos === 1 ? 'repositorio' : 'repositorios'}${compTxt}${infraTxt}`
}

interface BodyProps {
  workspace: string; flowId: string; flows?: FlowSummary[]; flowsError: Error | null
  detail?: FlowDetail; loading: boolean; error: Error | null; initialStep: number | null
}

function SequenceBody({ workspace, flowId, flows, flowsError, detail, loading, error, initialStep }: BodyProps) {
  const navigate = useNavigate()
  const analyzed = detail?.flow
  // The level the reader chose stays for the next flows; a link to a step
  // opens at the level the analysis numbers its steps in.
  const [chosen, setChosen] = useState<Level | null>(() => (initialStep ? null : storedLevel()))
  const level = chosen ?? (analyzed ? nativeLevel(analyzed) : 'class')
  const view = useMemo(() => (analyzed ? project(analyzed, level) : null), [analyzed, level])
  const flow = view?.flow
  const findings = useMemo(() => (view ? remap(detail?.findings, view.origin) : {}), [detail, view])
  const queries = useMemo(() => (view ? remap(detail?.queries, view.origin) : {}), [detail, view])
  const [picked, setPicked] = useState<number | null>(initialStep)
  const pickLevel = (l: Level) => {
    setChosen(l)
    setPicked(null)
    try { localStorage.setItem(LEVEL_KEY, l) } catch { /* private mode: the choice lasts this page */ }
  }
  // Until the user picks one, focus the first step that has findings.
  const firstWithFindings = flow?.steps?.find((s) => (findings[String(s.n)]?.length ?? 0) > 0)?.n ?? null
  const selected = picked ?? firstWithFindings
  const steps = flow?.steps ?? []
  const errorEnds = steps.filter((s) => s.kind === 'error').length
  const bodySteps = steps.length - errorEnds
  const step = steps.find((s) => s.n === selected)
  const byId = new Map((flow?.participants ?? []).map((p) => [p.id, p]))

  if (flowsError) return <div className="error-box">{flowsError.message}</div>
  if (flows && flows.length === 0) return <div className="card empty">No se detectaron endpoints ni flujos en este análisis.</div>

  return (
    <div style={{ display: 'flex', gap: 20, alignItems: 'flex-start', flexWrap: 'wrap' }}>
      <EndpointExplorer flows={flows} activeId={flowId} onSelect={(id) => navigate(`/w/${workspace}/sequence/${encodeURIComponent(id)}`)} />

      <div style={{ flex: '999 1 560px', minWidth: 0, display: 'flex', flexDirection: 'column', gap: 20 }}>
        {flow && <URLCompletion workspace={workspace} flow={flow} />}
        {analyzed && <FlowCorrections workspace={workspace} flow={analyzed} flows={flows} />}
        {/* Wrapper: the card's flex basis is a width, not a height, in this column. */}
        <div style={{ minWidth: 0, display: 'flex' }}>
        <DiagramCard label="Diagrama de secuencia" title="Diagrama de secuencia"
          caption={flow ? `${flow.name} · ${bodySteps} ${bodySteps === 1 ? 'paso' : 'pasos'}${errorEnds ? ` · ${errorEnds} ${errorEnds === 1 ? 'final de error' : 'finales de error'}` : ''}` : undefined}
          legend={<>
            <LegendLine color="#6B7380">Llamada</LegendLine>
            <LegendLine color="#98A2B3" dashed>Respuesta</LegendLine>
            <LegendLine color="#2F5BEA">Evento</LegendLine>
            {errorEnds > 0 && <LegendLine color="#B42318" dashed>Final de error</LegendLine>}
          </>}
          toolbar={flow && <>
            <div style={{ display: 'flex', flexWrap: 'wrap', alignItems: 'center', gap: 12, padding: '10px 18px', borderBottom: '1px solid var(--border)', fontSize: 13, color: 'var(--text-2)' }}>
              <span id="seq-level">Nivel</span>
              <div className="gv-seg" role="group" aria-labelledby="seq-level">
                {LEVELS.map((l) => <button key={l.value} type="button" aria-pressed={level === l.value} title={l.title} onClick={() => pickLevel(l.value)}>{l.label}</button>)}
              </div>
              {view?.same && <span>{level === 'method' ? 'Este flujo no tiene métodos identificados: se muestra por clases.' : 'Este análisis no guarda el detalle por clases de este flujo: vuelve a analizar para verlo.'}</span>}
            </div>
            <FlowMeta detail={detail!} />
          </>}>
          {error ? <div className="error-box" style={{ margin: 16 }}>{error.message}</div>
            : !flow ? <div className="empty">{loading ? 'Cargando flujo…' : 'Selecciona un endpoint.'}</div>
            : steps.length === 0 ? <div className="empty">Este flujo no tiene pasos reconstruidos.</div>
            : <SequenceDiagram flow={flow} findings={findings} selected={selected} onSelect={setPicked} follow={picked !== null} />}
        </DiagramCard>
        </div>

        {flow && steps.length > 0 && (
          <div style={{ display: 'flex', flexWrap: 'wrap', gap: 20, alignItems: 'flex-start' }}>
            <div style={{ flex: '999 1 420px', minWidth: 0 }}>
              <StepPanel step={step} byId={byId} findings={step ? findings[String(step.n)] ?? [] : []} query={step ? queries[String(step.n)] : undefined} />
            </div>
            <SidePanel label="Evidencia por paso">
              <SideLabel id="evidence-label">Evidencia por paso</SideLabel>
              <ol aria-labelledby="evidence-label" style={{ listStyle: 'none', margin: 0, padding: 0, display: 'flex', flexDirection: 'column', gap: 8, maxHeight: 420, overflowY: 'auto' }}>
                {steps.map((s) => (
                  <li key={s.n} style={{ display: 'flex', gap: 10, alignItems: 'flex-start', margin: '0 -6px', padding: '2px 6px', borderRadius: 6, background: s.n === selected ? 'var(--accent-soft)' : undefined }}>
                    <button type="button" onClick={() => setPicked(s.n)} aria-label={`Ver paso ${s.n}`} aria-pressed={s.n === selected}
                      style={{ border: 0, background: 'none', padding: 0, cursor: 'pointer', fontSize: 12, lineHeight: '18px', fontWeight: 600, color: s.n === selected ? 'var(--accent)' : 'var(--text-2)', width: 18, flex: 'none', textAlign: 'left' }}>
                      {s.n}
                    </button>
                    <span style={{ fontSize: 12, lineHeight: '18px', wordBreak: 'break-all', minWidth: 0 }}>
                      {s.evidence?.path ? <EvidenceRef s={s} /> : <span className="muted">—</span>}
                    </span>
                  </li>
                ))}
              </ol>
              <div style={{ display: 'flex', gap: 10, padding: 12, borderRadius: 8, background: 'var(--bg)', fontSize: 13, lineHeight: '19px', color: 'var(--text-2)' }}>
                <svg aria-hidden="true" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke={confidenceColor(flow.confidence)} strokeWidth="2" strokeLinecap="round" strokeLinejoin="round" style={{ flex: 'none', marginTop: 2 }}>
                  <path d={flow.confidence === 'alta' ? 'm5 12 4.5 4.5L19 7' : 'M12 8v5 M12 16.5v.5'} />
                </svg>
                <span>
                  Reconstruido desde rutas, llamadas internas, tipos declarados, clientes HTTP/gRPC y tópicos. Confianza {flow.confidence || '—'}.
                  {flow.truncated && ' El flujo es largo: se muestran las primeras llamadas internas y el resto queda fuera (con lo que ellas llaman).'}
                </span>
              </div>
            </SidePanel>
          </div>
        )}
      </div>
    </div>
  )
}

function EvidenceRef({ s }: { s: FlowStep }) {
  const e = s.evidence
  return <CodeRef repo={e.repo} path={e.path} line={e.line} lineEnd={e.line_end} label={`${e.repo}/${shortPath(e.path)}${e.line ? `:${e.line}` : ''}`} />
}

/** Trigger, repos, confidence, critical and AI name of the selected flow. */
function FlowMeta({ detail }: { detail: FlowDetail }) {
  const f = detail.flow
  return (
    <div style={{ display: 'flex', flexWrap: 'wrap', alignItems: 'center', gap: 8, padding: '10px 18px', borderBottom: '1px solid var(--border)', fontSize: 13, color: 'var(--text-2)' }}>
      <span>Disparador</span>
      <code className="chip" style={{ color: 'var(--text)', fontFamily: 'var(--mono)' }}>{f.trigger || '—'}</code>
      {f.handler && <><span aria-hidden="true">·</span><span>handler <code style={{ color: 'var(--text)' }}>{f.handler}</code></span></>}
      {f.framework && <><span aria-hidden="true">·</span><span>{f.framework}</span></>}
      <span aria-hidden="true">·</span>
      <span>{f.repos?.length ?? '—'} {f.repos?.length === 1 ? 'repositorio' : 'repositorios'}</span>
      <span aria-hidden="true">·</span>
      <span>Confianza <b style={{ color: confidenceColor(f.confidence), fontWeight: 600 }}>{f.confidence || '—'}</b></span>
      {f.critical && <><span aria-hidden="true">·</span><Pill tone="danger">Flujo crítico</Pill></>}
      {detail.ai_named && f.detected_name && f.detected_name !== f.name && (
        <><span aria-hidden="true">·</span><span>Nombre sugerido por IA · detectado como <code style={{ color: 'var(--text)' }}>{f.detected_name}</code></span></>
      )}
    </div>
  )
}

function StepPanel({ step, byId, findings, query }: { step?: FlowStep; byId: Map<string, Participant>; findings: Finding[]; query?: DbQuery }) {
  if (!step) {
    return <section aria-label="Evidencia del paso" className="card empty">Selecciona un paso del diagrama para ver su evidencia.</section>
  }
  const from = byId.get(step.from)?.label ?? step.from
  const to = byId.get(step.to)?.label ?? step.to
  const e = step.evidence
  return (
    <section aria-label={`Evidencia del paso ${step.n}`} aria-live="polite" className="card" style={{ padding: 20, display: 'flex', flexDirection: 'column', gap: 14 }}>
      <div style={{ display: 'flex', flexWrap: 'wrap', alignItems: 'baseline', justifyContent: 'space-between', gap: 12 }}>
        <div style={{ display: 'flex', flexDirection: 'column', gap: 4, minWidth: 0 }}>
          <SideLabel>Paso {step.n} · {KIND_LABEL[step.kind] ?? step.kind}</SideLabel>
          <h3 style={{ margin: 0, fontSize: 16, fontWeight: 600, fontFamily: 'var(--mono)', wordBreak: 'break-word' }}>{step.label || '—'}</h3>
          <div style={{ fontSize: 13, color: 'var(--text-2)' }}>
            {from} → {to}{step.handler && <> · handler <code style={{ color: 'var(--text)' }}>{step.handler}</code></>}
          </div>
        </div>
        <span style={{ fontSize: 13, color: 'var(--text-2)' }}>Confianza <b style={{ color: confidenceColor(step.confidence), fontWeight: 600 }}>{step.confidence || '—'}</b></span>
      </div>
      <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
        <div style={{ fontSize: 13, color: 'var(--text-2)' }}>Evidencia</div>
        {e?.path ? <CodeRef repo={e.repo} path={e.path} line={e.line} lineEnd={e.line_end} full /> : <span>—</span>}
        {e?.snippet && (
          <pre style={{ margin: 0, padding: '10px 12px', borderRadius: 8, background: '#FBFBFC', border: '1px solid var(--border)', fontFamily: 'var(--mono)', fontSize: 12.5, lineHeight: '20px', overflowX: 'auto' }}>
            {e.line ? <span style={{ color: 'var(--text-3)', userSelect: 'none', marginRight: 12 }}>{e.line}</span> : null}{e.snippet}
          </pre>
        )}
      </div>
      {query?.explain && (
        <div style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
          <div style={{ fontSize: 13, color: 'var(--text-2)' }}>Qué hace la consulta</div>
          <SqlExplain q={query} />
          <SqlBlock sql={query.sql} />
        </div>
      )}
      {[byId.get(step.to), byId.get(step.from)].filter((x): x is Participant => !!x?.ai && !!x.evidence).slice(0, 1).map((x) => (
        <div key={x.id} style={{ display: 'flex', flexDirection: 'column', gap: 6, padding: 12, borderRadius: 8, background: '#FAF8FF', border: '1px solid #E4DBFB' }}>
          <div style={{ fontSize: 13, display: 'flex', alignItems: 'center', gap: 8 }}>
            <span className="aic-badge">IA</span>
            <span>La URL de este paso es dinámica; la IA la resolvió a <b>{x.label}</b> con esta línea:</span>
          </div>
          <CodeRef repo={x.evidence!.repo} path={x.evidence!.path} line={x.evidence!.line} full />
          {x.evidence!.snippet && <code style={{ fontSize: 12, whiteSpace: 'pre-wrap', wordBreak: 'break-word' }}>{x.evidence!.snippet}</code>}
          {x.note && <span style={{ fontSize: 12, color: 'var(--text-2)' }}>{x.note}</span>}
        </div>
      ))}
      <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
        <div style={{ fontSize: 13, color: 'var(--text-2)' }}>Hallazgos en este paso ({findings.length})</div>
        {findings.length === 0 ? <div style={{ fontSize: 13, color: 'var(--text-2)' }}>Sin hallazgos en este paso.</div> : (
          <ul style={{ listStyle: 'none', margin: 0, padding: 0, display: 'flex', flexDirection: 'column', gap: 8 }}>
            {findings.map((f) => (
              <li key={f.id} style={{ display: 'flex', flexDirection: 'column', gap: 6, padding: 12, border: '1px solid var(--border)', borderRadius: 8 }}>
                <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                  <SeverityBadge severity={f.severity} />
                  <code style={{ fontSize: 12, color: 'var(--text-2)' }}>{f.rule}</code>
                </div>
                <div style={{ fontSize: 13, lineHeight: '19px' }}>{f.title}</div>
                {f.evidence?.path && <CodeRef repo={f.evidence.repo} path={f.evidence.path} line={f.evidence.line} lineEnd={f.evidence.line_end} full />}
              </li>
            ))}
          </ul>
        )}
      </div>
    </section>
  )
}

/**
 * What a person can correct in this flow: where the calls made through a
 * package client arrive. The code of the package is not in the workspace,
 * so the flow stops at the service until someone says the endpoint.
 */
function FlowCorrections({ workspace, flow, flows }: { workspace: string; flow: Flow; flows: FlowSummary[] | undefined }) {
  const ws = useWorkspace(workspace)
  const topo = useTopology(workspace, ws.data?.result_id)
  const types = new Set([...(flow.detail?.steps ?? []), ...flow.steps].map((s) => s.client).filter(Boolean))
  if (!types.size) return null
  const repos = new Set(flow.repos ?? [])
  const clients = (topo.data?.clients ?? []).filter((c) => types.has(c.type) && c.target && (repos.has(c.repo) || c.repo === flow.repo))
  if (!clients.length) return null
  return (
    <section className="card" aria-label="Corregir este flujo" style={{ padding: 16, display: 'flex', flexDirection: 'column', gap: 10 }}>
      <p className="gv-eyebrow" style={{ margin: 0 }}>Corregir este flujo</p>
      {clients.map((c) => (
        <div key={c.repo + c.type} style={{ display: 'flex', flexDirection: 'column', gap: 6, fontSize: 13 }}>
          <span><strong>{c.repo}</strong> llama a <strong>{c.target}</strong> con <code>{c.type}</code>, un cliente de paquete.</span>
          <ClientEntry slug={workspace} c={c} flows={flows} canEdit={!!ws.data?.can_edit} />
        </div>
      ))}
    </section>
  )
}

const DYNAMIC = 'API externa (URL dinámica)'

/** «Completar con IA» for the calls of this flow whose URL is built from a variable. */
function URLCompletion({ workspace, flow }: { workspace: string; flow: Flow }) {
  const ws = useWorkspace(workspace)
  const rid = ws.data?.result_id
  const st = useURLsAI(workspace, rid)
  const qc = useQueryClient()
  const dynamic = (flow.participants ?? []).filter((p) => p.label === DYNAMIC)
  const resolved = (flow.participants ?? []).filter((p) => p.ai).length
  const d = st.data
  if (!d) return null
  if (d.ai) {
    if (!resolved && !dynamic.length) return null
    return <AICompletion title="" onRun={async () => undefined} done={{ added: d.ai.added, rejected: d.ai.rejected, provider: d.ai.provider, model: d.ai.model, noun: ['URL', 'URLs'] }} />
  }
  if (!dynamic.length || d.gaps === 0) return null
  const run = async () => {
    await completeURLs(workspace)
    await qc.invalidateQueries({ queryKey: ['ws', workspace, rid] })
  }
  const vars = [...new Set(dynamic.map((p) => (p.subtitle ?? '').match(/`([^`]+)`/)?.[1]).filter(Boolean))]
  return (
    <AICompletion title="Este flujo llama a APIs con la URL armada en una variable" onRun={run} gaps={d.sample} label="Resolver URLs con IA">
      {vars.length ? <>Aquí: {vars.map((v, i) => <span key={v}>{i ? ', ' : ''}<code>{v}</code></span>)}. </> : null}
      En todo el workspace hay {d.calls} {d.calls === 1 ? 'llamada' : 'llamadas'} HTTP así. La IA busca de dónde sale la URL (una URL fija o una variable de entorno) y solo se acepta si la línea citada la contiene.
    </AICompletion>
  )
}

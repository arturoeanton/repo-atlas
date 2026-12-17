import type { ReactNode } from 'react'
import { Link } from 'react-router-dom'
import type { FlowSummary, GraphEdge, GraphNode, TopologyClient, WorkspaceInfo } from '../../api/types'
import { ClientLinks } from './ClientLinks'
import { EvidenceList, Field, FindingList, FlowLines } from '../../components/graph/parts'
import { langColor } from '../../lib'

const KIND_LABEL: Record<GraphEdge['kind'], string> = { sync: 'Síncrono', async: 'Asíncrono', dep: 'Dependencia de código' }

/** Flow to open from a node/edge: the critical one involving all the repos, else the longest. */
function pickFlow(flows: FlowSummary[] | undefined, repos: string[]): FlowSummary | undefined {
  if (!repos.length) return undefined
  const cands = (flows ?? []).filter((f) => repos.every((r) => f.repos.includes(r)))
  return cands.sort((a, b) => Number(b.critical) - Number(a.critical) || b.steps - a.steps)[0]
}

function Actions({ slug, ws, flows, repos, children }: { slug: string; ws: WorkspaceInfo; flows?: FlowSummary[]; repos: string[]; children?: ReactNode }) {
  const flow = pickFlow(flows, repos)
  const machine = repos.length === 1 ? ws.machines?.find((m) => m.id.startsWith(`${repos[0]}:`)) : undefined
  return (
    <div className="gv-actions gv-wide">
      {children}
      <Link className="btn" to={flow ? `/w/${slug}/sequence/${encodeURIComponent(flow.id)}` : `/w/${slug}/sequence`} title={flow ? `Flujo ${flow.name}` : undefined}>
        <span>Ver secuencia</span>
      </Link>
      <Link className="btn" to={machine ? `/w/${slug}/states/${encodeURIComponent(machine.id)}` : `/w/${slug}/states`} title={machine ? `Máquina ${machine.name}` : undefined}>
        <span>Ver estados</span>
      </Link>
    </div>
  )
}

/** "Java 21 · Spring" from runtime "Java 21" and subtitle "Java · Spring". */
function metaLine(n: GraphNode): string {
  if (n.kind === 'external') return 'Sistema externo · fuera del workspace'
  if (n.kind === 'infra') return n.subtitle || 'Infraestructura'
  const base = n.runtime || n.lang || ''
  let rest = n.subtitle || ''
  if (n.lang && rest.startsWith(`${n.lang} · `)) rest = rest.slice(n.lang.length + 3)
  else if (rest === n.lang) rest = ''
  if (rest && base && (rest === base || rest.split(' · ').includes(base))) return rest
  return [base, rest].filter(Boolean).join(' · ') || '—'
}

export function NodeInspector({ node, slug, ws, flows, clients = [], repos = [] }: { node: GraphNode; slug: string; ws: WorkspaceInfo; flows?: FlowSummary[]; clients?: TopologyClient[]; repos?: GraphNode[] }) {
  const findings = node.findings ?? []
  return (
    <aside className="gv-aside" aria-label={`Detalle de ${node.label}`}>
      <div className="gv-aside-body">
        <div className="gv-wide" style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
          <p className="gv-eyebrow">Seleccionado</p>
          <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
            <h2 className="gv-title">{node.label}</h2>
            <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6, fontSize: 13 }}>
              <span aria-hidden="true" className="lang-dot" style={{ background: node.kind === 'infra' ? '#98A2B3' : node.kind === 'external' ? '#D97706' : langColor(node.lang) }} />
              {metaLine(node)}
            </span>
          </div>
        </div>
        <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
          <Field label="Entradas"><FlowLines items={node.inputs} /></Field>
          <Field label="Salidas"><FlowLines items={node.outputs} /></Field>
          {node.kind !== 'repo'
            ? <Field label="Tópicos">{node.topics?.length ? node.topics.map((t, i) => <span key={t}>{i > 0 && ', '}<code>{t}</code></span>) : undefined}</Field>
            : <Field label="Propietario (CODEOWNERS)">{node.owners?.length ? node.owners.join(', ') : undefined}</Field>}
        </div>
        {!!node.units?.length && <>
          <div className="gv-sep" />
          <div className="gv-wide" style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
            <p className="gv-eyebrow">Desplegables ({node.units.length})</p>
            <ul style={{ listStyle: 'none', margin: 0, padding: 0, display: 'flex', flexDirection: 'column', gap: 10 }}>
              {node.units.map((u) => (
                <li key={u.dir + u.name} style={{ fontSize: 13, display: 'flex', flexDirection: 'column', gap: 2 }}>
                  <span><strong>{u.name}</strong> · {u.label}</span>
                  <span className="muted">{[u.exposes, u.uses?.length ? `usa ${u.uses.join(', ')}` : ''].filter(Boolean).join(' · ') || 'sin puntos de entrada'}</span>
                  <span className="muted"><code>{u.dir || '/'}</code> · {u.runs}</span>
                </li>
              ))}
            </ul>
          </div>
        </>}
        {clients.length > 0 && <>
          <div className="gv-sep" />
          <ClientLinks slug={slug} clients={clients} repos={repos} canEdit={!!ws.can_edit} flows={flows} />
        </>}
        <div className="gv-sep" />
        <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
          <p className="gv-eyebrow">Evidencia</p>
          <EvidenceList items={node.evidence ?? []} />
        </div>
        <div className="gv-sep" />
        <div className="gv-wide" style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
          <p className="gv-eyebrow">Hallazgos ({findings.length})</p>
          {findings.length ? <FindingList findings={findings} /> : <span className="muted" style={{ fontSize: 13 }}>Sin hallazgos en este nodo.</span>}
        </div>
        <Actions slug={slug} ws={ws} flows={flows} repos={node.repo ? [node.repo] : []} />
      </div>
    </aside>
  )
}

export function EdgeInspector({ edge, nodes, slug, ws, flows, onBack }: { edge: GraphEdge; nodes: Map<string, GraphNode>; slug: string; ws: WorkspaceInfo; flows?: FlowSummary[]; onBack: () => void }) {
  const from = nodes.get(edge.from)
  const to = nodes.get(edge.to)
  const repos = [from?.repo, to?.repo].filter((r): r is string => !!r)
  return (
    <aside className="gv-aside" aria-label={`Conexión de ${from?.label ?? edge.from} a ${to?.label ?? edge.to}`}>
      <div className="gv-aside-body">
        <div className="gv-wide" style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
          <p className="gv-eyebrow">Conexión seleccionada</p>
          <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
            <h2 className="gv-title">{from?.label ?? edge.from} → {to?.label ?? edge.to}</h2>
            <span style={{ fontSize: 13 }}>{[KIND_LABEL[edge.kind], edge.protocol].filter(Boolean).join(' · ')}</span>
          </div>
        </div>
        <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
          <Field label="Etiqueta">{edge.label}</Field>
          {!!edge.topics?.length && <Field label="Tópicos">{edge.topics.map((t, i) => <span key={t}>{i > 0 && ', '}<code>{t}</code></span>)}</Field>}
          {!!edge.routes?.length && <Field label="Rutas">{edge.routes.map((r) => <code key={r} style={{ display: 'block' }}>{r}</code>)}</Field>}
          <Field label="Confianza">{edge.confidence === 'declarada'
            ? 'Declarada por una persona: el código muestra las llamadas al cliente, no a qué servicio van'
            : edge.confidence ? <>{edge.confidence[0]!.toUpperCase() + edge.confidence.slice(1)}{edge.notes?.map((n) => <span key={n} className="muted" style={{ display: 'block', fontSize: 12.5 }}>{n}</span>)}</> : undefined}</Field>
        </div>
        <div className="gv-sep" />
        <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
          <p className="gv-eyebrow">Evidencia</p>
          <EvidenceList items={edge.evidence ?? []} />
        </div>
        <Actions slug={slug} ws={ws} flows={flows} repos={repos}>
          <button type="button" className="btn" onClick={onBack}>Volver al nodo</button>
        </Actions>
      </div>
    </aside>
  )
}

import { useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { errorMessage, setClientLink } from '../../api/client'
import type { FlowSummary, GraphNode, TopologyClient } from '../../api/types'
import { ClientEntry } from './ClientEntry'
import { EvidenceList } from '../../components/graph/parts'

/**
 * Package clients of a repo (C#, resolved by Roslyn): the code shows the calls
 * but not where they go. The owner declares the target (or confirms the one
 * the configuration suggests); the edge then shows as «declarada».
 */
export function ClientLinks({ slug, clients, repos, canEdit, flows }: { slug: string; clients: TopologyClient[]; repos: GraphNode[]; canEdit: boolean; flows?: FlowSummary[] }) {
  if (!clients.length) return null
  return (
    <div className="gv-wide" style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
      <p className="gv-eyebrow">Clientes de paquetes ({clients.length})</p>
      {clients.map((c) => <ClientCard key={c.type} slug={slug} c={c} repos={repos.filter((r) => r.repo && r.repo !== c.repo)} canEdit={canEdit} flows={flows} />)}
    </div>
  )
}

function ClientCard({ slug, c, repos, canEdit, flows }: { slug: string; c: TopologyClient; repos: GraphNode[]; canEdit: boolean; flows?: FlowSummary[] }) {
  const qc = useQueryClient()
  const [picking, setPicking] = useState(false)
  const [choice, setChoice] = useState(c.target ?? c.suggest?.repo ?? '')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const save = async (to: string) => {
    setBusy(true); setErr('')
    try {
      // The entry a person named belongs to the service it was named for.
      await setClientLink(slug, c.repo, c.type, to, to === c.target ? c.target_entry ?? '' : '')
      setPicking(false)
      await qc.invalidateQueries({ queryKey: ['ws', slug] })
    } catch (e) {
      setErr(errorMessage(e))
    } finally {
      setBusy(false)
    }
  }
  const byCode = c.target_by === 'código'
  const from = c.package ? `del paquete ${c.package}` : c.namespace ? `de ${c.namespace}` : 'de un paquete'
  return (
    <div className="gv-client" aria-label={`Cliente ${c.type}`}>
      <div className="gv-client-head">
        <code>{c.type}</code>
        <span className="muted">{c.calls} {c.calls === 1 ? 'llamada' : 'llamadas'} · {c.methods.join(', ')}</span>
      </div>
      <p className="gv-client-why">
        {byCode
          ? <>Tipo {from}: no es un acceso a una base de datos. La dirección a la que llama sale de una configuración que el propio código usa.</>
          : <>Tipo {from}: el código no muestra a qué servicio llama, así que no se dibuja como acceso a una base de datos.</>}
      </p>
      {c.target && !picking ? (
        <div className="gv-client-row">
          <span>Va a <strong>{c.target}</strong>{byCode
            ? <span className="muted"> · detectado en el código</span>
            : c.learned_from
              ? <span className="muted"> · aprendido: {c.target_by || 'alguien'} declaró lo mismo para {c.learned_from}</span>
              : c.target_by && <span className="muted"> · declarado por {c.target_by}</span>}</span>
          {canEdit && <>
            <button type="button" className="btn btn-sm" disabled={busy} onClick={() => setPicking(true)}>Cambiar</button>
            {!byCode && !c.learned_from && <button type="button" className="btn btn-sm" disabled={busy} onClick={() => void save('')}>Quitar</button>}
          </>}
        </div>
      ) : c.suggest && !picking ? (
        <div className="gv-client-sug">
          <span>Sugerido: <strong>{c.suggest.repo}</strong></span>
          <span className="muted">por <code>{c.suggest.evidence.snippet ?? c.suggest.key}</code>{c.suggest.evidence.path && <> en {c.suggest.evidence.path}</>}</span>
          {canEdit
            ? <div className="gv-client-row">
                <button type="button" className="btn btn-primary btn-sm" disabled={busy} onClick={() => void save(c.suggest!.repo)}>Confirmar</button>
                <button type="button" className="btn btn-sm" disabled={busy} onClick={() => setPicking(true)}>Elegir otro</button>
              </div>
            : <span className="muted">Solo el dueño del workspace puede confirmarlo.</span>}
        </div>
      ) : canEdit ? (
        <div className="gv-client-row">
          <label className="sr-only" htmlFor={`cl-${c.repo}-${c.type}`}>Servicio al que llama {c.type}</label>
          <select id={`cl-${c.repo}-${c.type}`} value={choice} onChange={(e) => setChoice(e.target.value)} disabled={busy}>
            <option value="">Elegir servicio…</option>
            {repos.map((r) => <option key={r.id} value={r.repo}>{r.label}</option>)}
          </select>
          <button type="button" className="btn btn-primary btn-sm" disabled={busy || !choice} onClick={() => void save(choice)}>Declarar</button>
          {picking && <button type="button" className="btn btn-sm" disabled={busy} onClick={() => setPicking(false)}>Cancelar</button>}
        </div>
      ) : <span className="muted" style={{ fontSize: 13 }}>Sin destino declarado.</span>}
      {c.target && !picking && <ClientEntry slug={slug} c={c} flows={flows} canEdit={canEdit} />}
      {err && <span role="alert" className="gv-client-err">{err}</span>}
      <EvidenceList items={c.evidence.slice(0, 3)} />
    </div>
  )
}

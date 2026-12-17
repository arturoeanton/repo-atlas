import { useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { errorMessage, setClientLink } from '../../api/client'
import type { FlowSummary, TopologyClient } from '../../api/types'

/**
 * Which entry of the target service receives the calls of a package client.
 * The package's code is not in the workspace, so a person says it; the
 * sequences then go on inside that service.
 */
export function ClientEntry({ slug, c, flows, canEdit }: { slug: string; c: TopologyClient; flows: FlowSummary[] | undefined; canEdit: boolean }) {
  const qc = useQueryClient()
  const [picking, setPicking] = useState(false)
  const [choice, setChoice] = useState(c.target_entry ?? '')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  if (!c.target) return null
  const entries = [...new Set((flows ?? []).filter((f) => f.repo === c.target).map((f) => f.trigger))].sort()
  const save = async (entry: string) => {
    setBusy(true); setErr('')
    try {
      await setClientLink(slug, c.repo, c.type, c.target!, entry)
      setPicking(false)
      await qc.invalidateQueries({ queryKey: ['ws', slug] })
    } catch (e) {
      setErr(errorMessage(e))
    } finally {
      setBusy(false)
    }
  }
  const id = `ce-${c.repo}-${c.type}`
  return (
    <div className="gv-client-row" aria-label={`Entrada de ${c.type} en ${c.target}`}>
      {c.target_entry && !picking ? (
        <>
          <span>Entra a <strong>{c.target}</strong> por <code>{c.target_entry}</code>
            <span className="muted"> · {c.learned_from ? `aprendido de ${c.learned_from}` : 'declarado por una persona'}</span></span>
          {canEdit && <button type="button" className="btn btn-sm" disabled={busy} onClick={() => setPicking(true)}>Cambiar</button>}
          {canEdit && !c.learned_from && <button type="button" className="btn btn-sm" disabled={busy} onClick={() => void save('')}>Quitar</button>}
        </>
      ) : !canEdit ? (
        <span className="muted">El código no muestra por qué endpoint de {c.target} entra: la secuencia se corta en ese servicio. Solo el dueño del workspace puede indicarlo.</span>
      ) : entries.length === 0 ? (
        <span className="muted">El código no muestra por qué endpoint de {c.target} entra, y el análisis no encontró endpoints en ese servicio.</span>
      ) : (
        <>
          <label htmlFor={id}>{c.target_entry ? 'Entra por' : <>El código no muestra por qué endpoint de <strong>{c.target}</strong> entra. Indícalo y la secuencia sigue dentro de ese servicio:</>}</label>
          <select id={id} value={choice} onChange={(e) => setChoice(e.target.value)} disabled={busy} style={{ maxWidth: '100%' }}>
            <option value="">Elegir endpoint…</option>
            {entries.map((t) => <option key={t} value={t}>{t}</option>)}
          </select>
          <button type="button" className="btn btn-primary btn-sm" disabled={busy || !choice} onClick={() => void save(choice)}>Guardar</button>
          {picking && <button type="button" className="btn btn-sm" disabled={busy} onClick={() => setPicking(false)}>Cancelar</button>}
        </>
      )}
      {err && <span role="alert" className="gv-client-err">{err}</span>}
    </div>
  )
}

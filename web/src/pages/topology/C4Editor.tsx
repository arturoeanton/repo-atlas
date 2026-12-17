import { useEffect, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { errorMessage, setC4Edit } from '../../api/client'
import type { C4Edit, GraphNode } from '../../api/types'

/**
 * Corrections made by hand to the C4 model: the name of the selected element
 * and relations the code does not show. The owner of the workspace makes
 * them; everyone sees them listed with who made each one.
 */
export function C4Editor({ slug, edits, canEdit, node, nodes, level }: {
  slug: string; edits: C4Edit[]; canEdit: boolean; node?: GraphNode; nodes: GraphNode[]; level: string
}) {
  const qc = useQueryClient()
  const renamed = node ? edits.find((e) => e.kind === 'name' && e.target === node.id) : undefined
  const [name, setName] = useState(node?.label ?? '')
  const [to, setTo] = useState('')
  const [label, setLabel] = useState('')
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  useEffect(() => { setName(node?.label ?? ''); setTo(''); setLabel(''); setErr('') }, [node?.id, node?.label])
  if (!canEdit && !edits.length) return null

  const send = async (e: { kind: 'name' | 'rel'; target: string; to?: string; text?: string; remove?: boolean }) => {
    setBusy(true); setErr('')
    try {
      await setC4Edit(slug, e)
      await qc.invalidateQueries({ queryKey: ['ws', slug] })
      return true
    } catch (x) {
      setErr(errorMessage(x))
      return false
    } finally {
      setBusy(false)
    }
  }
  const nameOf = (id: string) => nodes.find((n) => n.id === id)?.label ?? id.replace(/^[a-z]+:/, '')
  const others = nodes.filter((n) => n.id !== node?.id && n.id !== 'system')
  // the context level draws the system as one box: nothing of it is edited there
  const editable = canEdit && node && node.id !== 'system'

  return (
    <div className="gv-wide gv-c4-edits" aria-label="Correcciones a mano">
      <p className="gv-eyebrow">Correcciones a mano{edits.length > 0 && ` (${edits.length})`}</p>
      <p className="muted" style={{ margin: 0 }}>
        Lo que el código no dice se puede corregir aquí. Queda marcado como hecho a mano en el diagrama y en las exportaciones, con quién lo hizo.
      </p>
      {editable && (
        <form className="gv-client-row" onSubmit={(e) => { e.preventDefault(); if (name.trim() && name.trim() !== node.label) void send({ kind: 'name', target: node.id, text: name }) }}>
          <label htmlFor="c4-name">Nombre</label>
          <input id="c4-name" className="input" value={name} maxLength={120} onChange={(e) => setName(e.target.value)} />
          <button type="submit" className="btn btn-sm" disabled={busy || !name.trim() || name.trim() === node.label}>Renombrar</button>
          {renamed && <button type="button" className="btn btn-sm" disabled={busy} onClick={() => void send({ kind: 'name', target: node.id, remove: true })}>Volver al nombre del código</button>}
        </form>
      )}
      {editable && level === 'containers' && others.length > 0 && (
        <form className="gv-client-row" onSubmit={(e) => { e.preventDefault(); if (to) void send({ kind: 'rel', target: node.id, to, text: label }).then((ok) => { if (ok) { setTo(''); setLabel('') } }) }}>
          <label htmlFor="c4-to">{node.label} se relaciona con</label>
          <select id="c4-to" className="gv-select" value={to} onChange={(e) => setTo(e.target.value)}>
            <option value="">Elegir…</option>
            {others.map((n) => <option key={n.id} value={n.id}>{n.label}</option>)}
          </select>
          <input className="input" aria-label="Qué hace" placeholder="qué hace (p. ej. concilia pagos)" value={label} maxLength={120} onChange={(e) => setLabel(e.target.value)} />
          <button type="submit" className="btn btn-sm" disabled={busy || !to}>Declarar relación</button>
        </form>
      )}
      {canEdit && !editable && <p className="muted" style={{ margin: 0 }}>Elige un elemento del diagrama para renombrarlo o declarar una relación.</p>}
      {err && <div className="error-box" role="alert">{err}</div>}
      {edits.length > 0 && (
        <ul className="gv-c4-edit-list">
          {edits.map((e) => (
            <li key={`${e.kind}|${e.target}|${e.to ?? ''}`}>
              <span>
                {e.kind === 'name'
                  ? <><strong>{e.text}</strong> <span className="muted">· renombrado</span></>
                  : <><strong>{nameOf(e.target)}</strong> → <strong>{nameOf(e.to ?? '')}</strong>{e.text && <> · {e.text}</>} <span className="muted">· relación declarada</span></>}
                {e.by && <span className="muted"> por {e.by}</span>}
              </span>
              {canEdit && <button type="button" className="btn btn-sm" disabled={busy} onClick={() => void send({ kind: e.kind, target: e.target, to: e.to, remove: true })}>Quitar</button>}
            </li>
          ))}
        </ul>
      )}
    </div>
  )
}

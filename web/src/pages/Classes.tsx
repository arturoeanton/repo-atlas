import { useCallback, useEffect, useId, useMemo, useState, type KeyboardEvent } from 'react'
import { useSearchParams } from 'react-router-dom'
import { useClasses } from '../api/client'
import type { ClassView, WorkspaceInfo } from '../api/types'
import { WorkspaceLayout } from '../components/WorkspaceLayout'
import { QueryError } from '../components/Status'
import { Loading } from './theory/ui'
import { ClassDiagram } from './classes/ClassDiagram'
import { ClassInspector } from './classes/ClassInspector'
import { KIND_NOUN, pkgLabel } from './classes/labels'
import './classes/classes.css'

export default function ClassesPage() {
  const [sp, setSp] = useSearchParams()
  const selected = sp.get('class') ?? undefined
  // Selecting a type of another package opens that package (one history entry).
  const go = useCallback((patch: Record<string, string | undefined>, replace = false) => {
    setSp((p) => {
      const n = new URLSearchParams(p)
      for (const [k, v] of Object.entries(patch)) { if (v) n.set(k, v); else n.delete(k) }
      return n
    }, { replace })
  }, [setSp])
  return (
    <WorkspaceLayout title="Diagrama de clases" agent={{ view: 'classes', node: selected, onSelectNode: (id) => go({ class: id }) }}>
      {(info) => <ClassesBody key={info.result_id} ws={info} sp={sp} go={go} />}
    </WorkspaceLayout>
  )
}

function ClassesBody({ ws, sp, go }: { ws: WorkspaceInfo & { result_id: number }; sp: URLSearchParams; go: (p: Record<string, string | undefined>, replace?: boolean) => void }) {
  const pkg = sp.get('pkg') ?? ''
  const sel = sp.get('class') ?? ''
  const focus = sp.get('focus') === '1' && !!sel
  // The selected type is sent only when the loaded drawing lacks it (deep
  // link into a trimmed package): clicking inside the drawing refetches nothing.
  const [pin, setPin] = useState(sel)
  const q = useClasses(ws.slug, ws.result_id, pkg, focus ? sel : '', pin)
  const v = q.data
  useEffect(() => {
    if (!v || q.isPlaceholderData) return
    if (!pkg && !focus && v.package) go({ pkg: v.package }, true)
    if (sel && !v.classes.some((c) => c.id === sel) && !v.ghosts.some((c) => c.id === sel) && pin !== sel) setPin(sel)
  }, [v, q.isPlaceholderData, pkg, focus, sel, pin, go])
  // Default selection: the most connected type of the drawing.
  useEffect(() => {
    if (!v || q.isPlaceholderData || sel || !v.classes.length) return
    const deg = new Map<string, number>()
    for (const r of v.relations) { deg.set(r.from, (deg.get(r.from) ?? 0) + 1); deg.set(r.to, (deg.get(r.to) ?? 0) + 1) }
    const best = [...v.classes].sort((a, b) => (deg.get(b.id) ?? 0) - (deg.get(a.id) ?? 0))[0]
    if (best) go({ class: best.id }, true)
  }, [v, q.isPlaceholderData, sel, go])

  const onSelect = useCallback((id: string) => {
    if (!v) return
    const inView = v.classes.some((c) => c.id === id)
    if (inView || focus) { go({ class: id }); return }
    const target = v.index.find((x) => x.id === id) ?? v.ghosts.find((g) => g.id === id)
    if (target) { setPin(id); go({ pkg: target.package, class: id, focus: undefined }) }
  }, [v, focus, go])

  if (q.isPending) return <Loading label="Leyendo las clases del código…" />
  if (q.isError) return <QueryError error={q.error} onRetry={() => void q.refetch()} what="el diagrama de clases" />
  if (!v || !v.packages.length) {
    return (
      <div className="card card-pad">
        <h2 className="card-title">No se encontraron tipos</h2>
        <p className="card-sub" style={{ margin: 0, fontSize: 14, lineHeight: '20px', maxWidth: 760 }}>
          El diagrama de clases se arma con las clases, interfaces, structs, enums y records declarados en Go, Java, Kotlin, C#, TypeScript, JavaScript y Python
          (sin tests, código generado ni librerías copiadas). Este workspace no declara ninguno.
        </p>
      </div>
    )
  }
  const current = [...v.classes, ...v.ghosts].find((c) => c.id === sel)
  return (
    <>
      <Toolbar v={v} sel={sel} focus={focus} selName={current?.name} onPackage={(p) => go({ pkg: p, class: undefined, focus: undefined })}
        onPick={onSelect} onFocus={(on) => go({ focus: on ? '1' : undefined })} />
      <div className="gv-split" style={{ opacity: q.isPlaceholderData ? 0.7 : 1, transition: 'opacity 120ms' }}>
        <ClassDiagram v={v} selected={sel || undefined} onSelect={onSelect} />
        {current && <ClassInspector v={v} c={current} onSelect={onSelect} />}
      </div>
    </>
  )
}

function Toolbar({ v, sel, focus, selName, onPackage, onPick, onFocus }: {
  v: ClassView; sel: string; focus: boolean; selName?: string
  onPackage: (id: string) => void; onPick: (id: string) => void; onFocus: (on: boolean) => void
}) {
  const repos = useMemo(() => [...new Set(v.packages.map((p) => p.repo))], [v.packages])
  const pkgOf = (id: string) => v.packages.find((p) => p.id === id)
  const cur = pkgOf(v.package)
  return (
    <section className="card uml-tools" aria-label="Elegir qué ver">
      <label className="uml-field">
        <span>Paquete</span>
        <select className="ra-input" value={focus ? '' : v.package} onChange={(e) => onPackage(e.target.value)}>
          {focus && <option value="">— {selName} y relacionadas —</option>}
          {repos.map((r) => (
            <optgroup key={r} label={r}>
              {v.packages.filter((p) => p.repo === r).map((p) => (
                <option key={p.id} value={p.id}>{pkgLabel(p.id)} · {p.classes} {p.classes === 1 ? 'tipo' : 'tipos'}</option>
              ))}
            </optgroup>
          ))}
        </select>
      </label>
      <TypeSearch v={v} onPick={onPick} />
      {selName && (
        <button type="button" className="uml-chip" aria-pressed={focus} onClick={() => onFocus(!focus)}
          title="Muestra solo el tipo seleccionado y los tipos con los que se relaciona, de cualquier paquete">
          Solo <span className="mono">{selName}</span> y relacionadas
        </button>
      )}
      <div className="uml-status" role="status">
        {focus ? <span>{v.classes.length} {v.classes.length === 1 ? 'tipo' : 'tipos'} alrededor de <span className="mono">{selName}</span></span>
          : cur && <span>{cur.lang} · {cur.classes} {cur.classes === 1 ? 'tipo' : 'tipos'}{cur.interfaces ? ` (${cur.interfaces} ${cur.interfaces === 1 ? 'interfaz' : 'interfaces'})` : ''}</span>}
        {!!v.trimmed && <span>Se dibujan los {v.classes.length} más conectados de {v.total}{sel ? ' (y el elegido)' : ''}: busca un tipo para ver otro.</span>}
        {(v.no_fields ?? []).length > 0 && <span>Sin atributos en {v.no_fields!.join(', ')}: solo métodos y relaciones.</span>}
        {(v.notes ?? []).map((n) => <span key={n}>{n}</span>)}
      </div>
    </section>
  )
}

/** Search across every package of the workspace (name, then package). */
function TypeSearch({ v, onPick }: { v: ClassView; onPick: (id: string) => void }) {
  const [text, setText] = useState('')
  const [active, setActive] = useState(0)
  const [open, setOpen] = useState(false)
  const listId = useId()
  const q = text.trim().toLowerCase()
  const hits = useMemo(() => {
    if (!q) return []
    const scored = v.index.map((x) => {
      const n = x.name.toLowerCase()
      const s = n === q ? 3 : n.startsWith(q) ? 2 : n.includes(q) ? 1 : 0
      return { x, s }
    }).filter((h) => h.s > 0)
    scored.sort((a, b) => b.s - a.s || a.x.name.length - b.x.name.length || a.x.name.localeCompare(b.x.name))
    return scored.slice(0, 8).map((h) => h.x)
  }, [v.index, q])
  const pick = (id: string) => { onPick(id); setText(''); setOpen(false) }
  const onKey = (e: KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'ArrowDown') { e.preventDefault(); setActive((a) => Math.min(a + 1, hits.length - 1)) }
    if (e.key === 'ArrowUp') { e.preventDefault(); setActive((a) => Math.max(a - 1, 0)) }
    if (e.key === 'Enter' && hits[active]) { e.preventDefault(); pick(hits[active]!.id) }
    if (e.key === 'Escape') { setText(''); setOpen(false) }
  }
  const show = open && q.length > 0
  return (
    <div className="uml-search">
      <input className="ra-input" type="search" placeholder={`Buscar entre ${v.index.length} tipos`} aria-label="Buscar un tipo"
        role="combobox" aria-expanded={show} aria-controls={listId} aria-autocomplete="list"
        aria-activedescendant={show && hits[active] ? `${listId}-${active}` : undefined}
        value={text} onChange={(e) => { setText(e.target.value); setActive(0); setOpen(true) }} onKeyDown={onKey}
        onFocus={() => setOpen(true)} onBlur={() => setTimeout(() => setOpen(false), 150)} />
      {show && (
        <ul id={listId} role="listbox" aria-label="Tipos" className="uml-hits">
          {hits.map((h, i) => (
            <li key={h.id} id={`${listId}-${i}`} role="option" aria-selected={i === active} onMouseDown={(e) => e.preventDefault()} onClick={() => pick(h.id)} onMouseEnter={() => setActive(i)}>
              <span className="mono">{h.name}</span>
              <span className="muted">{KIND_NOUN[h.kind]} · {pkgLabel(h.package)}</span>
            </li>
          ))}
          {!hits.length && <li role="option" aria-selected={false} aria-disabled="true" className="muted">Ningún tipo se llama así</li>}
        </ul>
      )}
    </div>
  )
}

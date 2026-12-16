// Endpoint explorer of «Secuencia»: an API catalog of every flow, grouped by repo → controller/file.
import { useEffect, useMemo, useRef, useState } from 'react'
import type { FlowSummary } from '../../api/types'
import { KIND_LABEL, emptyFilters, endpointOf, facets, filterEndpoints, groupEndpoints, methodTone, type Endpoint, type EndpointFilters } from './explorer'
import { Pill, SideLabel } from './ui'

/** Rows rendered at most; past it the user refines the search. */
export const MAX_ROWS = 300

interface Props {
  flows?: FlowSummary[]
  activeId: string
  onSelect: (id: string) => void
}

export function EndpointExplorer({ flows, activeId, onSelect }: Props) {
  const [filters, setFilters] = useState<EndpointFilters>(emptyFilters)
  const [collapsed, setCollapsed] = useState<Set<string>>(new Set())
  const all = useMemo(() => (flows ?? []).map(endpointOf), [flows])
  const fc = useMemo(() => facets(all), [all])
  const shown = useMemo(() => filterEndpoints(all, filters), [all, filters])
  const groups = useMemo(() => groupEndpoints(shown), [shown])
  const set = (p: Partial<EndpointFilters>) => setFilters((f) => ({ ...f, ...p }))
  const toggle = (k: string) => setCollapsed((s) => { const n = new Set(s); if (n.has(k)) n.delete(k); else n.add(k); return n })
  const filtered = shown.length !== all.length
  const listRef = useRef<HTMLDivElement>(null)
  // Keep the selected endpoint visible (e.g. when opened from a link).
  useEffect(() => {
    const el = listRef.current?.querySelector<HTMLElement>(`[data-endpoint="${activeId.replace(/["\\]/g, '\\$&')}"]`)
    const box = listRef.current
    if (!el || !box) return
    // Scroll only the list (scrollIntoView would also scroll the page).
    const top = el.offsetTop
    if (top < box.scrollTop || top + el.offsetHeight > box.scrollTop + box.clientHeight) box.scrollTop = Math.max(0, top - box.clientHeight / 3)
  }, [activeId, flows])

  let budget = MAX_ROWS
  return (
    <aside aria-label="Explorador de endpoints" style={{
      flex: '0 1 360px', minWidth: 280, alignSelf: 'stretch', display: 'flex', flexDirection: 'column', gap: 12,
      background: 'var(--surface)', border: '1px solid var(--border)', borderRadius: 12, padding: 16, maxHeight: 'calc(100vh - 140px)', position: 'sticky', top: 16,
    }}>
      <div style={{ flex: 'none', display: 'flex', justifyContent: 'space-between', alignItems: 'baseline', gap: 8 }}>
        <SideLabel id="endpoints-label">Endpoints</SideLabel>
        <span aria-live="polite" style={{ fontSize: 12, color: 'var(--text-2)' }}>
          {flows ? (filtered ? `${shown.length} de ${all.length} endpoints` : `${all.length} ${all.length === 1 ? 'endpoint' : 'endpoints'}`) : '—'}
        </span>
      </div>
      <input type="search" aria-label="Buscar endpoint" placeholder="Buscar ruta, handler o método…" value={filters.q}
        onChange={(e) => set({ q: e.target.value })}
        style={{ flex: 'none', height: 34, padding: '0 10px', borderRadius: 8, border: '1px solid var(--border-strong)', fontSize: 13, background: 'var(--surface)', color: 'var(--text)' }} />
      <div style={{ flex: 'none', display: 'flex', flexWrap: 'wrap', gap: 6 }}>
        <FilterSelect label="Repositorio" value={filters.repo} onChange={(v) => set({ repo: v })} options={fc.repos} all="Todos los repos" />
        <FilterSelect label="Método" value={filters.method} onChange={(v) => set({ method: v })} options={fc.methods} all="Todos los métodos" />
        <FilterSelect label="Tipo" value={filters.kind} onChange={(v) => set({ kind: v })} options={fc.kinds} all="Todos los tipos" format={(k) => KIND_LABEL[k] ?? k} />
        <label style={{ display: 'inline-flex', alignItems: 'center', gap: 6, fontSize: 12, color: 'var(--text-2)', cursor: 'pointer' }}>
          <input type="checkbox" checked={filters.crossOnly} onChange={(e) => set({ crossOnly: e.target.checked })} />
          Solo cruzan repos
        </label>
      </div>
      <div ref={listRef} role="group" aria-labelledby="endpoints-label" style={{ position: 'relative', overflowY: 'auto', minHeight: 120, margin: '0 -6px', padding: '0 6px' }}>
        {!flows && <div className="muted" style={{ fontSize: 13 }}>Cargando…</div>}
        {flows && shown.length === 0 && <div className="muted" style={{ fontSize: 13, padding: '8px 0' }}>Ningún endpoint coincide con los filtros.</div>}
        {groups.map((rg) => {
          const rk = `repo:${rg.repo}`
          const rOpen = !collapsed.has(rk)
          return (
            <div key={rk} role="group" aria-label={`${rg.repo}, ${rg.count} endpoints`} style={{ marginBottom: 6 }}>
              <button type="button" onClick={() => toggle(rk)} aria-expanded={rOpen} style={groupBtn(13, 600)}>
                <Chevron open={rOpen} />
                <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>{rg.repo}</span>
                <span style={{ marginLeft: 'auto', fontSize: 12, color: 'var(--text-2)', fontWeight: 500 }}>{rg.count}</span>
              </button>
              {rOpen && rg.groups.map((g) => {
                const open = !collapsed.has(g.key)
                return (
                  <div key={g.key} role="group" aria-label={`${g.label} (${rg.repo})`} style={{ marginLeft: 10 }}>
                    <button type="button" onClick={() => toggle(g.key)} aria-expanded={open} style={groupBtn(12.5, 500)}>
                      <Chevron open={open} />
                      <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap', fontFamily: 'var(--mono)' }}>{g.label}</span>
                      <span style={{ marginLeft: 'auto', fontSize: 12, color: 'var(--text-2)' }}>{g.items.length}</span>
                    </button>
                    {open && g.items.map((e) => {
                      if (budget <= 0) return null
                      budget--
                      return <Row key={e.id} e={e} active={e.id === activeId} onSelect={onSelect} />
                    })}
                  </div>
                )
              })}
            </div>
          )
        })}
        {shown.length > MAX_ROWS && budget <= 0 && (
          <div role="note" className="muted" style={{ fontSize: 12, padding: '8px 4px' }}>
            Se muestran {MAX_ROWS} de {shown.length}. Refina la búsqueda o los filtros para ver el resto.
          </div>
        )}
      </div>
    </aside>
  )
}

function Row({ e, active, onSelect }: { e: Endpoint; active: boolean; onSelect: (id: string) => void }) {
  const tone = methodTone(e.method)
  // The accessible name is exactly the visible text (WCAG 2.5.3 label in name):
  // the whitespace nodes between flex items don't render but do separate words.
  const label = [e.method, e.path, e.handler || '—', '·', `${e.steps} ${e.steps === 1 ? 'paso' : 'pasos'}`,
    e.crossRepos > 1 ? `cruza ${e.crossRepos} repos` : '', e.critical ? 'crítico' : ''].filter(Boolean).join(' ')
  return (
    <button type="button" onClick={() => onSelect(e.id)} aria-pressed={active} aria-label={label} title={e.name !== e.handler ? e.name : e.path}
      data-endpoint={e.id}
      style={{
        display: 'flex', flexDirection: 'column', gap: 2, width: '100%', padding: '6px 8px', margin: '2px 0 2px 12px', maxWidth: 'calc(100% - 12px)',
        borderRadius: 8, cursor: 'pointer', textAlign: 'left', color: 'var(--text)',
        border: `1px solid ${active ? 'var(--accent)' : 'transparent'}`, background: active ? 'var(--accent-soft)' : 'transparent',
      }}>
      <span style={{ display: 'flex', alignItems: 'center', gap: 6, minWidth: 0 }}>
        <span style={{ flex: 'none', minWidth: 44, textAlign: 'center', fontSize: 10.5, fontWeight: 700, letterSpacing: '0.02em', padding: '1px 5px', borderRadius: 4, background: tone.bg, color: tone.fg }}>{e.method}</span>{' '}
        <span style={{ fontFamily: 'var(--mono)', fontSize: 12.5, overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap', fontWeight: active ? 600 : 500 }}>{e.path}</span>
      </span>{' '}
      <span style={{ display: 'flex', alignItems: 'center', gap: 6, fontSize: 11.5, color: 'var(--text-2)', paddingLeft: 50, minWidth: 0 }}>
        <span style={{ overflow: 'hidden', textOverflow: 'ellipsis', whiteSpace: 'nowrap' }}>{e.handler || '—'}</span>{' '}
        <span style={{ flex: 'none' }}>· {e.steps} {e.steps === 1 ? 'paso' : 'pasos'}</span>
        {e.crossRepos > 1 && <>{' '}<Pill tone="accent">cruza {e.crossRepos} repos</Pill></>}
        {e.critical && <>{' '}<Pill tone="danger">crítico</Pill></>}
      </span>
    </button>
  )
}

function FilterSelect({ label, value, onChange, options, all, format }: {
  label: string; value: string; onChange: (v: string) => void; options: string[]; all: string; format?: (v: string) => string
}) {
  return (
    <select aria-label={label} value={value} onChange={(e) => onChange(e.target.value)}
      style={{ height: 28, maxWidth: 150, padding: '0 6px', borderRadius: 6, border: '1px solid var(--border-strong)', fontSize: 12, background: 'var(--surface)', color: 'var(--text)' }}>
      <option value="">{all}</option>
      {options.map((o) => <option key={o} value={o}>{format ? format(o) : o}</option>)}
    </select>
  )
}

const groupBtn = (size: number, weight: number) => ({
  display: 'flex', alignItems: 'center', gap: 6, width: '100%', padding: '4px 4px', border: 0, background: 'none', cursor: 'pointer',
  fontSize: size, fontWeight: weight, color: 'var(--text)', textAlign: 'left' as const, minWidth: 0,
})

function Chevron({ open }: { open: boolean }) {
  return (
    <svg aria-hidden="true" width="10" height="10" viewBox="0 0 10 10" style={{ flex: 'none', transform: open ? 'rotate(90deg)' : undefined, transition: 'transform .12s' }}>
      <path d="M3 1.5 6.5 5 3 8.5" fill="none" stroke="currentColor" strokeWidth="1.5" strokeLinecap="round" strokeLinejoin="round" />
    </svg>
  )
}

import { useMemo, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { useUseCases } from '../api/client'
import type { UseCaseRow, WorkspaceInfo } from '../api/types'
import { WorkspaceLayout } from '../components/WorkspaceLayout'
import { Loading } from './theory/ui'
import { UseCaseDetail } from './usecases/UseCaseDetail'
import { Troubleshooting } from './usecases/Troubleshooting'
import { QueryError } from '../components/Status'

export default function UseCasesPage() {
  return (
    <WorkspaceLayout title="Casos de uso y troubleshooting" subtitle="Entiende qué hace el sistema por caso de uso y diagnostica fallas sobre el mapa">
      {(ws) => <UseCasesBody ws={ws} />}
    </WorkspaceLayout>
  )
}

function UseCasesBody({ ws }: { ws: WorkspaceInfo & { result_id: number } }) {
  const q = useUseCases(ws.slug, ws.result_id)
  const [params, setParams] = useSearchParams()
  const [filter, setFilter] = useState('')
  const rows = q.data ?? []
  const visible = useMemo(() => {
    const f = filter.trim().toLowerCase()
    if (!f) return rows
    return rows.filter((r) => `${r.name} ${r.use_case.name} ${r.use_case.trigger} ${r.use_case.repo}`.toLowerCase().includes(f))
  }, [rows, filter])
  const selectedId = params.get('uc') ?? rows[0]?.use_case.id
  const selected = rows.find((r) => r.use_case.id === selectedId) ?? rows[0]
  const select = (r: UseCaseRow) => setParams((p) => { p.set('uc', r.use_case.id); return p })

  return (
    <div className="ra-split">
      <aside className="ra-aside" aria-label="Casos de uso" style={{ gap: 12 }}>
        <div className="ra-overline">Casos de uso ({rows.length})</div>
        <label style={{ display: 'flex', alignItems: 'center', gap: 8, height: 38, padding: '0 12px', border: '1px solid var(--border-strong)', borderRadius: 8, color: 'var(--text-2)' }}>
          <svg aria-hidden="true" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round"><circle cx="11" cy="11" r="7" /><path d="m20 20-3.5-3.5" /></svg>
          <span className="sr-only">Filtrar casos de uso</span>
          <input type="search" placeholder="Filtrar" value={filter} onChange={(e) => setFilter(e.target.value)} style={{ border: 0, outline: 0, font: 'inherit', fontSize: 14, flex: 1, minWidth: 0, background: 'transparent', color: 'var(--text)' }} />
        </label>
        {q.isPending && <span className="muted" role="status" style={{ fontSize: 13 }}>Cargando…</span>}
        {q.isError && <QueryError error={q.error} onRetry={() => void q.refetch()} what="los casos de uso" />}
        {q.data && rows.length === 0 && <span className="muted" style={{ fontSize: 13 }}>No se detectaron casos de uso.</span>}
        {q.data && rows.length > 0 && visible.length === 0 && <span className="muted" style={{ fontSize: 13 }}>Ningún caso de uso coincide con «{filter}».</span>}
        <ul style={{ listStyle: 'none', margin: 0, padding: 0, display: 'flex', flexDirection: 'column', gap: 8, maxHeight: 'calc(100vh - 220px)', overflowY: 'auto' }}>
          {visible.map((r) => {
            const active = r.use_case.id === selected?.use_case.id
            return (
              <li key={r.use_case.id}>
                <button
                  type="button" aria-pressed={active} onClick={() => select(r)}
                  style={{
                    display: 'flex', flexDirection: 'column', alignItems: 'flex-start', gap: 4, width: '100%', padding: '10px 12px', borderRadius: 8, cursor: 'pointer', textAlign: 'left',
                    border: `1px solid ${active ? 'var(--accent)' : 'var(--border)'}`, background: active ? 'var(--accent-soft)' : 'var(--surface)', color: 'var(--text)',
                  }}
                >
                  <span style={{ display: 'flex', width: '100%', justifyContent: 'space-between', gap: 8 }}>
                    <span style={{ fontSize: 14, fontWeight: 600, wordBreak: 'break-word' }}>{r.name || r.use_case.name}</span>
                    <span style={{ fontSize: 12, color: 'var(--text-2)', whiteSpace: 'nowrap' }}>{r.use_case.repos} {r.use_case.repos === 1 ? 'repo' : 'repos'}</span>
                  </span>
                  <code style={{ fontSize: 12, color: 'var(--text-2)', wordBreak: 'break-all' }}>{r.use_case.trigger}</code>
                </button>
              </li>
            )
          })}
        </ul>
        <p className="ra-note">Detectados desde rutas HTTP, handlers gRPC, consumidores de eventos y crons.</p>
      </aside>
      <div className="ra-main">
        {q.isPending && <Loading />}
        {selected && <UseCaseDetail ws={ws.slug} row={selected} key={selected.use_case.id} />}
        {q.data && rows.length === 0 && (
          <section className="ra-section"><p className="muted" style={{ margin: 0 }}>El análisis no encontró puntos de entrada (rutas HTTP, handlers gRPC, consumidores ni crons).</p></section>
        )}
        <Troubleshooting ws={ws.slug} />
      </div>
    </div>
  )
}

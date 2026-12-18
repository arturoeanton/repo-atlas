import { useEffect, useMemo, useRef, useState } from 'react'
import { useNavigate, useSearchParams } from 'react-router-dom'
import { useQueryClient } from '@tanstack/react-query'
import { ApiError, api, post, startAnalysis, useMe, useRepos } from '../api/client'
import type { ReposResponse } from '../api/types'
import { AppHeader } from '../components/AppHeader'
import { Icon } from '../components/Icon'
import { ago } from '../lib'
import { RepoRowView } from './repos/RepoRowView'
import { ImportDialog } from './repos/ImportDialog'
import { matchRepoList } from './repos/importList'
import './repos/repos.css'

const PAGE = 8
// Same limit as the server (internal/api/repos.go, createAnalysis).
const MAX_ANALYSIS = 50
const KINDS: [string, string][] = [['monorepo', 'Monorepo'], ['service', 'Servicio'], ['frontend', 'Frontend'], ['library', 'Librería'], ['application', 'Aplicación']]
const VIS: [string, string][] = [['', 'Todos'], ['private', 'Privados'], ['public', 'Públicos']]

const plural = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`
const errMsg = (e: unknown) => (e instanceof ApiError ? e.message : 'No se pudo conectar con el servidor.')

export default function ReposPage() {
  const [params, setParams] = useSearchParams()
  const nav = useNavigate()
  const qc = useQueryClient()
  const me = useMe()
  const filters = { org: params.get('org') ?? '', lang: params.get('lang') ?? '', visibility: params.get('visibility') ?? '', type: params.get('type') ?? '', q: params.get('q') ?? '' }
  const repos = useRepos(filters)

  // Keep showing the previous result while a new filter combination loads.
  const last = useRef<ReposResponse | undefined>(undefined)
  if (repos.data) last.current = repos.data
  const data = repos.data ?? last.current

  const setFilter = (key: string, value: string) => {
    const p = new URLSearchParams(params)
    if (value) p.set(key, value)
    else p.delete(key)
    setParams(p, { replace: true })
  }

  // Text filter: local state, debounced into ?q= (the header search also navigates to ?q=).
  const [text, setText] = useState(filters.q)
  useEffect(() => { setText(filters.q) }, [filters.q])
  useEffect(() => {
    if (text.trim() === filters.q) return
    const t = setTimeout(() => setFilter('q', text.trim()), 250)
    return () => clearTimeout(t)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [text])

  const [shown, setShown] = useState(PAGE)
  const paramKey = params.toString()
  useEffect(() => { setShown(PAGE) }, [paramKey])

  const [selected, setSelected] = useState<Set<number>>(new Set())
  const [busy, setBusy] = useState<'sync' | 'analyze' | 'import' | number | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [synced, setSynced] = useState<number | null>(null)

  const rows = data?.repos ?? []
  const visible = rows.slice(0, shown)
  const allChecked = visible.length > 0 && visible.every((r) => selected.has(r.id))
  const someChecked = visible.some((r) => selected.has(r.id))
  const allRef = useRef<HTMLInputElement>(null)
  useEffect(() => { if (allRef.current) allRef.current.indeterminate = someChecked && !allChecked }, [someChecked, allChecked])

  // Selection survives filter changes, so it can include rows not currently shown.
  const selectedIds = useMemo(() => [...selected], [selected])

  const toggle = (id: number) => setSelected((s) => {
    const n = new Set(s)
    if (n.has(id)) n.delete(id)
    else n.add(id)
    return n
  })
  const toggleAll = () => setSelected((s) => {
    const n = new Set(s)
    for (const r of visible) {
      if (allChecked) n.delete(r.id)
      else n.add(r.id)
    }
    return n
  })

  const analyze = async (ids: number[], key: 'analyze' | number) => {
    if (!ids.length) return
    setBusy(key)
    setError(null)
    try {
      const res = await startAnalysis({ repo_ids: ids })
      localStorage.setItem('ra:lastWorkspace', res.workspace)
      await qc.invalidateQueries({ queryKey: ['workspaces'] })
      nav(`/w/${encodeURIComponent(res.workspace)}/topology`)
    } catch (e) {
      setError(errMsg(e))
      setBusy(null)
    }
  }

  const canSync = !me.data || me.data.has_token
  const sync = async () => {
    setBusy('sync')
    setError(null)
    setSynced(null)
    try {
      const res = await post<{ synced: number }>('/api/repos/sync')
      setSynced(res.synced)
      await qc.invalidateQueries({ queryKey: ['repos'] })
    } catch (e) {
      setError(errMsg(e))
    } finally {
      setBusy(null)
    }
  }

  // Import: matches a .txt/.csv list against every synced repo (not just the
  // filtered rows) and replaces the selection with what it found.
  const fileRef = useRef<HTMLInputElement>(null)
  const [imported, setImported] = useState<{ file: string; found: number; missing: string[] } | null>(null)
  const importFile = async (file: File | undefined) => {
    if (!file) return
    setBusy('import')
    setError(null)
    try {
      const [text, all] = await Promise.all([file.text(), api<ReposResponse>('/api/repos')])
      const res = matchRepoList(text, all.repos)
      setSelected(new Set(res.ids))
      setImported({ file: file.name, found: res.ids.length, missing: res.missing })
    } catch (e) {
      setError(errMsg(e))
    } finally {
      setBusy(null)
      if (fileRef.current) fileRef.current.value = '' // the same file can be imported again
    }
  }

  const subtitle = data
    ? [me.data?.login, `${plural(data.total, 'repo', 'repos')} en ${plural(data.orgs.length, 'organización', 'organizaciones')}`,
      data.synced_at ? `sincronizado ${ago(data.synced_at)}` : 'sin sincronizar'].filter(Boolean).join(' · ')
    : ' '

  return (
    <div style={{ minHeight: '100vh', background: 'var(--bg)' }}>
      <AppHeader />
      <main className="repos-main">
        <div className="repos-head">
          <div style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
            <h1>Repositorios</h1>
            <p>{subtitle}{data && !canSync && <span id="sync-hint"> · sincronización no disponible: la sesión no tiene token de GitHub</span>}</p>
          </div>
          <div className="repos-actions">
            <button type="button" className="btn" onClick={sync} disabled={busy !== null || !canSync}
              aria-describedby={canSync ? undefined : 'sync-hint'} title={canSync ? undefined : 'Necesitas iniciar sesión con un token de GitHub para sincronizar'}>
              <Icon name="refresh" /><span>{busy === 'sync' ? 'Sincronizando…' : 'Sincronizar'}</span>
            </button>
            <button type="button" className="btn" onClick={() => fileRef.current?.click()} disabled={busy !== null}
              title="Carga un .txt o .csv con un repositorio por línea (owner/repo, URL de GitHub o nombre) y los selecciona">
              <Icon name="upload" /><span>{busy === 'import' ? 'Importando…' : 'Importar'}</span>
            </button>
            <input ref={fileRef} type="file" accept=".txt,.csv,text/plain,text/csv" hidden aria-label="Archivo con la lista de repositorios"
              onChange={(e) => void importFile(e.target.files?.[0])} />
            <button type="button" className="btn btn-primary" disabled={!selectedIds.length || busy !== null} onClick={() => void analyze(selectedIds, 'analyze')}>
              <span>{busy === 'analyze' ? 'Iniciando análisis…' : `Analizar seleccionados (${selectedIds.length})`}</span>
            </button>
          </div>
        </div>

        {error && <div className="error-box" role="alert">{error}</div>}
        {imported && <ImportDialog {...imported} limit={MAX_ANALYSIS} onClose={() => setImported(null)} />}
        {synced !== null && <div role="status" className="repos-foot">Sincronización completa: {plural(synced, 'repositorio', 'repositorios')}.</div>}

        {repos.isError && !data ? (
          <div className="error-box" role="alert">No se pudieron cargar los repositorios: {errMsg(repos.error)}</div>
        ) : !data ? (
          <div className="empty" role="status">Cargando repositorios…</div>
        ) : (
          <>
            <dl className="repos-stats">
              <div className="repos-stat">
                <dt>Repos analizados</dt>
                <dd>{data.analyzed} / {data.total}</dd>
                <dd className="sub">{plural(Math.max(0, data.total - data.analyzed), 'pendiente', 'pendientes')}</dd>
              </div>
              <div className="repos-stat">
                <dt>Monorepos detectados</dt>
                <dd>{data.monorepos}</dd>
                <dd className="sub">{data.monorepo_tools.length ? data.monorepo_tools.join(', ') : '—'}</dd>
              </div>
              <div className="repos-stat">
                <dt>Lenguajes</dt>
                <dd>{data.languages.length}</dd>
                <dd className="sub">{data.languages.length ? data.languages.join(', ') : '—'}</dd>
              </div>
              <div className="repos-stat">
                <dt>Hallazgos críticos</dt>
                <dd>{data.critical_findings}</dd>
                <dd className="sub">{data.critical_findings ? `en ${plural(data.critical_repos, 'repositorio', 'repositorios')}` : 'sin hallazgos de severidad alta'}</dd>
              </div>
            </dl>

            <div className="repos-filters">
              <label className="repos-filter-text">
                <Icon name="search" />
                <span className="sr-only">Filtrar repositorios</span>
                <input type="search" placeholder="Filtrar por nombre o descripción" value={text} onChange={(e) => setText(e.target.value)} />
              </label>
              <div role="group" aria-label="Visibilidad" className="repos-seg">
                {VIS.map(([v, label]) => (
                  <button key={v} type="button" aria-pressed={filters.visibility === v} onClick={() => setFilter('visibility', v)}>{label}</button>
                ))}
              </div>
              <label className="repos-select">Organización
                <select value={filters.org} onChange={(e) => setFilter('org', e.target.value)}>
                  <option value="">Todas</option>
                  {data.orgs.map((o) => <option key={o} value={o}>{o}</option>)}
                </select>
              </label>
              <label className="repos-select">Lenguaje
                <select value={filters.lang} onChange={(e) => setFilter('lang', e.target.value)}>
                  <option value="">Todos</option>
                  {data.languages.map((l) => <option key={l} value={l}>{l}</option>)}
                </select>
              </label>
              <label className="repos-select">Tipo
                <select value={filters.type} onChange={(e) => setFilter('type', e.target.value)}>
                  <option value="">Todos</option>
                  {KINDS.map(([v, l]) => <option key={v} value={v}>{l}</option>)}
                </select>
              </label>
            </div>

            <div className="repos-table-wrap">
              <table className="repos-t" aria-busy={repos.isFetching}>
                <thead>
                  <tr>
                    <th scope="col" style={{ width: '4%' }}>
                      <input ref={allRef} type="checkbox" aria-label="Seleccionar todos" checked={allChecked} onChange={toggleAll} disabled={!visible.length} />
                    </th>
                    <th scope="col" style={{ width: '26%' }}>Repositorio</th>
                    <th scope="col" style={{ width: '10%' }}>Visibilidad</th>
                    <th scope="col" style={{ width: '17%' }}>Lenguajes</th>
                    <th scope="col" style={{ width: '15%' }}>Tipo detectado</th>
                    <th scope="col" style={{ width: '12%' }}>Último análisis</th>
                    <th scope="col" style={{ width: '8%' }}>Salud</th>
                    <th scope="col" style={{ width: '8%' }}><span className="sr-only">Acciones</span></th>
                  </tr>
                </thead>
                <tbody>
                  {visible.map((r) => (
                    <RepoRowView key={r.id} repo={r} checked={selected.has(r.id)} onToggle={() => toggle(r.id)}
                      busy={busy === r.id} onAnalyze={() => void analyze([r.id], r.id)} />
                  ))}
                  {!visible.length && (
                    <tr><td colSpan={8} className="empty">
                      {data.total ? 'Ningún repositorio coincide con los filtros.' : 'Aún no hay repositorios. Sincroniza tu cuenta de GitHub para listarlos.'}
                    </td></tr>
                  )}
                </tbody>
              </table>
            </div>

            {rows.length > 0 && (
              <p className="repos-foot">
                Mostrando {visible.length} de {rows.length}
                {visible.length < rows.length && <> · <button type="button" className="repos-more" onClick={() => setShown((n) => n + PAGE)}>Cargar más</button></>}
              </p>
            )}
          </>
        )}
      </main>
    </div>
  )
}

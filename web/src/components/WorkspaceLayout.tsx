import { useEffect, useRef, useState, type KeyboardEvent, type ReactNode } from 'react'
import { Link, NavLink, useLocation, useParams } from 'react-router-dom'
import { useQueryClient } from '@tanstack/react-query'
import { ApiError, errorMessage, startAnalysis, useWorkspace } from '../api/client'
import type { Analysis, WorkspaceInfo } from '../api/types'
import { prefetchRoute, type RouteKey } from '../routes'
import { Loading, QueryError } from './Status'
import { ago } from '../lib'
import { AppHeader } from './AppHeader'
import { AnalysisProgress } from './AnalysisProgress'
import { ExportMenu } from './ExportMenu'
import { ReportMenu } from './ReportMenu'
import { Icon } from './Icon'
import { AgentPanel, type AgentPanelProps } from './agent/AgentPanel'
import { useAgentBusy, useAgentDock, useDockShortcut } from './agent/session'

export interface WorkspaceLayoutProps {
  /** e.g. "Mapa de arquitectura" → "Mapa de arquitectura · acme" */
  title: string
  /** subtitle; default: "7 repositorios · Go, .NET… · análisis de hace 2 h" */
  subtitle?: ReactNode
  /** export target; omit to hide "Exportar" */
  exportView?: { view: string; params?: Record<string, string> }
  /** screen context for the agent (selected node, flow, machine); the agent dock is on every view */
  agent?: Omit<AgentPanelProps, 'workspace' | 'onClose'>
  /** full h1 text, replacing "{title} · {workspace}" (monorepo view) */
  heading?: string
  /** extra breadcrumb segment after the workspace */
  crumb?: string
  /** workspace slug when the route has none (monorepo view) */
  workspaceSlug?: string
  children: (ws: WorkspaceInfo & { result_id: number }) => ReactNode
}

/** Header, breadcrumb, title, Exportar/Reanalizar, view tabs, analysis progress and agent panel. */
export function WorkspaceLayout({ title, subtitle, exportView, agent, heading, crumb, workspaceSlug, children }: WorkspaceLayoutProps) {
  const params = useParams()
  const slug = params.workspace ?? workspaceSlug ?? localStorage.getItem('ra:lastWorkspace') ?? 'acme'
  const ws = useWorkspace(slug)
  const qc = useQueryClient()
  const [agentOpen, setAgentOpen] = useAgentDock()
  const agentBusy = useAgentBusy(slug)
  useDockShortcut()
  const [reErr, setReErr] = useState('')
  useEffect(() => { if (ws.data) localStorage.setItem('ra:lastWorkspace', slug) }, [slug, ws.data])
  const reanalyze = async () => {
    setReErr('')
    try {
      await startAnalysis({ workspace: slug })
      await qc.invalidateQueries({ queryKey: ['ws', slug] })
    } catch (e) { setReErr(errorMessage(e)) }
  }
  const loc = useLocation()
  // «Pregúntale al código» (?ask=…) opens the agent.
  const asking = new URLSearchParams(loc.search).has('ask')
  useEffect(() => { if (asking) setAgentOpen(true) }, [asking, setAgentOpen])
  const viewKey = loc.pathname.split('/')[3] || 'summary'
  const tabsRef = useRef<HTMLElement>(null)
  // Keep the active tab visible when the row scrolls (narrow screens).
  useEffect(() => {
    const el = tabsRef.current?.querySelector<HTMLElement>('[aria-current="page"]')
    if (el && typeof el.scrollIntoView === 'function') el.scrollIntoView({ block: 'nearest', inline: 'center' })
  }, [loc.pathname])
  const notFound = ws.error instanceof ApiError && ws.error.status === 404
  useEffect(() => { if (notFound && localStorage.getItem('ra:lastWorkspace') === slug) localStorage.removeItem('ra:lastWorkspace') }, [notFound, slug])
  const info = ws.data
  const running = info?.analysis && ['queued', 'running'].includes(info.analysis.status)
  const monorepo = info?.repos?.find((r) => r.monorepo)
  const sub = subtitle ?? (info?.repos ? `${info.repos.length} repositorios · ${(info.languages ?? []).join(', ')} · análisis ${ago(info.analyzed_at)}` : '')
  const ready = !!info && info.result_id !== undefined
  const agentCtx = agent ?? { view: viewKey }
  return (
    <div style={{ minHeight: '100vh', background: 'var(--bg)' }}>
      <AppHeader workspace={slug} />
      <div className={`ws-row${ready && agentOpen ? ' agent-open' : ''}`}>
      <main className="page">
        <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
          <div className="crumbs"><Link to="/repos">Repositorios</Link> / {crumb ? <Link to={`/w/${slug}/summary`}>{slug}</Link> : slug}{crumb ? ` / ${crumb}` : ''}</div>
          <div className="page-head">
            <div style={{ display: 'flex', flexDirection: 'column', gap: 4 }}>
              <h1 className="page-title">{heading ?? `${title} · ${info?.name ?? slug}`}</h1>
              <p className="page-sub">{sub}</p>
            </div>
            <div style={{ display: 'flex', flexWrap: 'wrap', gap: 8 }}>
              {exportView && info?.result_id !== undefined && <ExportMenu view={exportView.view} params={{ workspace: slug, ...(exportView.params ?? {}) }} />}
              {info?.result_id !== undefined && <ReportMenu workspace={slug} />}
              {!notFound && (
                <button type="button" className="btn btn-primary" onClick={reanalyze} disabled={!!running}>
                  <Icon name="refresh" /><span>{running ? 'Analizando…' : 'Reanalizar'}</span>
                </button>
              )}
            </div>
          </div>
          {!notFound && <nav aria-label="Vistas" className="tabs" ref={tabsRef} onKeyDown={tabKeys}>
            {TABS.map(([key, label]) => (
              <NavLink key={key} to={`/w/${slug}/${key}`} onMouseEnter={() => prefetchRoute(key)} onFocus={() => prefetchRoute(key)}
                {...(key === 'sequence' || key === 'states' ? { className: () => '', 'aria-current': loc.pathname.includes(`/${key}`) ? 'page' as const : undefined } : {})}>
                {label}
              </NavLink>
            ))}
            {monorepo
              ? <NavLink to={`/r/${monorepo.name}/packages?ws=${slug}`} onMouseEnter={() => prefetchRoute('packages')} onFocus={() => prefetchRoute('packages')}>Monorepo</NavLink>
              : <span className="tab-disabled" aria-disabled="true" title="Ningún repo del workspace es un monorepo">Monorepo</span>}
          </nav>}
        </div>
        {reErr && <div className="error-box" role="alert">{reErr}</div>}
        <AnalysisProgress analysis={info?.analysis} />
        {info?.stale && !running && (
          <div className="ra-banner" role="status">
            <span className="ra-banner-icon" aria-hidden="true">!</span>
            <div style={{ minWidth: 0 }}>
              <b>Este análisis es anterior a la versión actual del analizador. </b>
              Las secuencias y conexiones pueden verse incompletas: pulsa «Reanalizar» para rehacerlo con lo que el analizador detecta hoy.
            </div>
          </div>
        )}
        {info && <PartialBanner info={info} />}
        {ws.isPending && <Loading label="Cargando el workspace…" />}
        {notFound && (
          <div className="card ra-notfound" role="alert">
            <h2>No encontramos el workspace «{slug}»</h2>
            <p>Puede que no exista o que no tengas acceso. Elige repos en Repositorios para crear uno.</p>
            <Link className="btn btn-sm" to="/repos">Ir a Repositorios</Link>
          </div>
        )}
        {ws.isError && !notFound && <QueryError error={ws.error} onRetry={() => void ws.refetch()} what="el workspace" />}
        {info && info.result_id === undefined && !running && (
          <div className="card empty">Este workspace todavía no tiene un análisis. Pulsa «Reanalizar» o elige repos en <Link to="/repos">Repositorios</Link>.</div>
        )}
        {ready && children(info as WorkspaceInfo & { result_id: number })}
      </main>
      {ready && agentOpen && (
        // Docked on the right for every view: the same conversation follows
        // the user across tabs (session.ts).
        <div className="agent-dock">
          <AgentPanel workspace={slug} commit={(info.repos?.find((r) => r.name === agentCtx.node?.replace('repo:', '')) ?? info.repos?.[0])?.commit_sha} {...agentCtx} onClose={() => setAgentOpen(false)} />
        </div>
      )}
      </div>
      {ready && !agentOpen && (
        <button type="button" className="agent-tab" onClick={() => setAgentOpen(true)} aria-label="Mostrar el agente de arquitectura" title="Agente de arquitectura (⌘J)">
          <Icon name="sparkle" size={16} />
          <span aria-hidden="true">Agente</span>
          {agentBusy && <span className="agent-tab-dot" aria-hidden="true" />}
        </button>
      )}
    </div>
  )
}

const TABS: [RouteKey, string][] = [
  ['summary', 'Resumen'], ['theory', 'Teoría'], ['topology', 'Topología'], ['sequence', 'Secuencia'], ['states', 'Estados'],
  ['data', 'Datos'], ['classes', 'Clases'], ['use-cases', 'Casos de uso'], ['security', 'Seguridad'], ['quality', 'Calidad'], ['metrics', 'Métricas'], ['people', 'Personas'],
]

/** ←/→/Home/End move focus along the view tabs (Tab still works as usual). */
function tabKeys(e: KeyboardEvent<HTMLElement>) {
  if (!['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(e.key)) return
  const links = Array.from(e.currentTarget.querySelectorAll<HTMLAnchorElement>('a[href]'))
  const i = links.indexOf(document.activeElement as HTMLAnchorElement)
  if (i < 0) return
  e.preventDefault()
  const next = e.key === 'Home' ? 0 : e.key === 'End' ? links.length - 1 : (i + (e.key === 'ArrowRight' ? 1 : -1) + links.length) % links.length
  links[next]?.focus()
}

/** Notes of a partial analysis: from the result (degraded) or, as a fallback, the stage details "parcial: …". */
export function partialNotes(info: WorkspaceInfo): { stage: string; notes: string[] }[] {
  const label = (k: string, a?: Analysis) => a?.stages.find((s) => s.key === k)?.label ?? k
  const out = Object.entries(info.degraded ?? {})
    .map(([k, notes]) => ({ stage: label(k, info.analysis), notes: (notes ?? []).filter(Boolean) }))
    .filter((x) => x.notes.length > 0)
  if (out.length) return out
  if (info.analysis?.status !== 'done') return []
  return info.analysis.stages
    .filter((s) => s.detail?.startsWith('parcial:'))
    .map((s) => ({ stage: s.label, notes: [s.detail!.slice('parcial:'.length).trim()].filter(Boolean) }))
}

/** Subtle, clear notice: some detector failed or was cut short, so a view may be incomplete. */
function PartialBanner({ info }: { info: WorkspaceInfo }) {
  const parts = partialNotes(info)
  if (!parts.length) return null
  return (
    <div className="ra-banner" role="status">
      <span className="ra-banner-icon" aria-hidden="true">!</span>
      <div style={{ minWidth: 0 }}>
        <b>Análisis parcial: </b>{parts.map((p) => p.stage).join(', ')}. Algunas vistas pueden estar incompletas; reanaliza para intentarlo de nuevo.
        <details>
          <summary>Ver detalles</summary>
          <ul>{parts.flatMap((p) => p.notes.map((n, i) => <li key={`${p.stage}-${i}`}><b>{p.stage}:</b> {n}</li>))}</ul>
        </details>
      </div>
    </div>
  )
}

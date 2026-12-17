import { useParams, useSearchParams } from 'react-router-dom'
import { useQueryClient } from '@tanstack/react-query'
import { useMetrics, useWorkspace } from '../api/client'
import type { WorkspaceInfo } from '../api/types'
import { WorkspaceLayout } from '../components/WorkspaceLayout'
import { Loading } from './theory/ui'
import { DoraCards, Hotspots, PRFlow, RepoHealthTable, Sources } from './metrics/sections'
import { QueryError } from '../components/Status'

const PERIODS = [
  { value: '30', label: '30 días', sub: 'últimos 30 días' },
  { value: '90', label: '90 días', sub: 'últimos 90 días' },
  { value: '365', label: '12 meses', sub: 'últimos 12 meses' },
] as const

export default function MetricsPage() {
  const [params] = useSearchParams()
  const period = PERIODS.find((p) => p.value === params.get('period')) ?? PERIODS[1]
  return (
    <WorkspaceLayout title="Métricas de ingeniería" subtitle={`Entrega, flujo de trabajo y salud del código · ${period.sub}`}>
      {(ws) => <MetricsBody ws={ws} />}
    </WorkspaceLayout>
  )
}

function MetricsBody({ ws }: { ws: WorkspaceInfo & { result_id: number } }) {
  const { workspace = ws.slug } = useParams()
  const [params, setParams] = useSearchParams()
  const period = PERIODS.find((p) => p.value === params.get('period'))?.value ?? '90'
  const repo = params.get('repos') ?? ''
  const team = params.get('team') ?? ''
  const qc = useQueryClient()
  const q = useMetrics(workspace, ws.result_id, { period, repos: repo, team })
  // Workspace info stays stable while filters change; fall back to the metrics lists.
  const info = useWorkspace(workspace).data
  const repoNames = (info?.repos?.map((r) => r.name) ?? q.data?.repos ?? []).slice().sort()
  const teams = [...new Set([...(q.data?.teams ?? []), ...(info?.repos ?? []).flatMap((r) => r.owners)])].sort()
  const set = (k: string, v: string) => setParams((p) => { if (v) p.set(k, v); else p.delete(k); return p }, { replace: true })

  return (
    <>
      <div style={{ display: 'flex', flexWrap: 'wrap', alignItems: 'center', justifyContent: 'space-between', gap: 12 }}>
        <div role="group" aria-label="Periodo" className="ra-seg">
          {PERIODS.map((p) => (
            <button key={p.value} type="button" aria-pressed={p.value === period} onClick={() => set('period', p.value === '90' ? '' : p.value)}>{p.label}</button>
          ))}
        </div>
        <div style={{ display: 'flex', flexWrap: 'wrap', gap: 12 }}>
          <label className="ra-select">Repos
            <select value={repo} onChange={(e) => set('repos', e.target.value)}>
              <option value="">Todos ({repoNames.length})</option>
              {repoNames.map((r) => <option key={r} value={r}>{r}</option>)}
            </select>
          </label>
          <label className="ra-select">Equipo
            <select value={team} onChange={(e) => set('team', e.target.value)}>
              <option value="">Todos</option>
              {teams.map((t) => <option key={t} value={t}>{t}</option>)}
            </select>
          </label>
        </div>
      </div>
      {q.isPending && <Loading label="Calculando métricas…" />}
      {q.isError && <QueryError error={q.error} onRetry={() => void q.refetch()} what="las métricas" />}
      {q.data && (
        <>
          <Sources sources={q.data.sources} />
          <DoraCards delivery={q.data.delivery} errors={q.data.delivery_errors} />
          <div className="ra-split">
            <Hotspots code={q.data.code} periodDays={q.data.delivery.period_days} />
            <PRFlow delivery={q.data.delivery} />
          </div>
          <RepoHealthTable code={q.data.code} workspace={workspace} canUpload={q.data.can_upload}
            onChange={() => void qc.invalidateQueries({ predicate: (x) => x.queryKey[0] === 'ws' && x.queryKey[1] === workspace && String(x.queryKey[3] ?? '').startsWith('metrics') })} />
        </>
      )}
    </>
  )
}

import { useParams, useSearchParams } from 'react-router-dom'
import { usePeople } from '../api/client'
import type { PeopleResponse, WorkspaceInfo } from '../api/types'
import { WorkspaceLayout } from '../components/WorkspaceLayout'
import { Loading } from './theory/ui'
import { ActivitySection, AskSection, NotesSection, PeopleCards } from './people/sections'
import { indexPeople, monthYear } from './people/ui'
import { QueryError } from '../components/Status'

export default function PeoplePage() {
  return (
    <WorkspaceLayout title="Personas y contexto" subtitle="Quién conoce cada parte del código, para saber a quién preguntar">
      {(ws) => <PeopleBody ws={ws} />}
    </WorkspaceLayout>
  )
}

/** "Basado en los últimos 500 commits · desde mar 2025" */
export function windowNote(w: PeopleResponse['window'] | PeopleResponse['repos'][number]['window']): string {
  if (!w.commits) return 'Sin historial analizado'
  const base = w.shallow || (w.limit > 0 && w.commits >= w.limit)
    ? `Basado en los últimos ${w.commits} commits`
    : `Basado en todo el historial (${w.commits} commits)`
  return `${base}${w.since ? ` · desde ${monthYear(w.since)}` : ''}`
}

function PeopleBody({ ws }: { ws: WorkspaceInfo & { result_id: number } }) {
  const { workspace = ws.slug } = useParams()
  const [params, setParams] = useSearchParams()
  const q = usePeople(workspace, ws.result_id)
  if (q.isPending) return <Loading label="Leyendo el historial…" />
  if (q.isError) return <QueryError error={q.error} onRetry={() => void q.refetch()} what="el historial" />
  const data = q.data
  if (!data.analyzed || data.repos.length === 0) {
    return <div className="card empty">Este análisis es anterior a la vista Personas. Pulsa «Reanalizar» para ver quién conoce cada parte del código.</div>
  }
  const repos = [...data.repos].sort((a, b) => Number(b.available) - Number(a.available) || b.window.commits - a.window.commits || a.repo.localeCompare(b.repo))
  const repo = repos.find((r) => r.repo === params.get('repo')) ?? repos[0]!
  const focus = params.get('area') ?? ''
  const set = (k: string, v: string) => setParams((p) => { if (v) p.set(k, v); else p.delete(k); if (k === 'repo') p.delete('area'); return p })
  const idx = indexPeople(repo.contributors)
  const onArea = (path: string) => {
    set('area', path)
    document.getElementById('pp-ask')?.scrollIntoView?.({ behavior: 'smooth', block: 'start' })
  }
  return (
    <>
      <div className="pp-window" role="note">
        <span>
          <span className="pp-dot" aria-hidden="true" />
          <b>{windowNote(repo.window)}</b>
          {repo.available && repo.window.shallow && <> · las líneas más antiguas figuran como «anteriores al historial analizado»</>}
          {data.fictional && <> · demo con historial y personas ficticias</>}
        </span>
        {repos.length > 1 && (
          <label className="ra-select">Repo
            <select value={repo.repo} onChange={(e) => set('repo', e.target.value)}>
              {repos.map((r) => <option key={r.repo} value={r.repo}>{r.repo}{r.available ? '' : ' (sin historial)'}</option>)}
            </select>
          </label>
        )}
      </div>
      {!repo.available
        ? <div className="card empty" role="status">{repo.reason || 'Este repo no tiene historial git disponible (p. ej. se analizó una copia sin .git).'}</div>
        : (
          <>
            <ActivitySection repo={repo} />
            <AskSection repo={repo} idx={idx} focus={focus} onFocus={(p) => set('area', p)} />
            <PeopleCards repo={repo} onArea={onArea} />
            <NotesSection repo={repo} idx={idx} />
            <p className="ra-note">
              Fuente: el historial git del clon ({repo.window.commits} commits sin merges{repo.window.shallow ? `, clon de profundidad ${repo.window.limit}` : ''}) y la autoría línea por línea de los {repo.blamed_files} archivos más importantes{repo.budget_hit ? ' (se alcanzó el tiempo máximo)' : ''}.
              {' '}Se muestran nombres y usuarios de GitHub, nunca emails. Las cuentas automáticas (bots) no cuentan como personas que conocen el código.
            </p>
          </>
        )}
    </>
  )
}

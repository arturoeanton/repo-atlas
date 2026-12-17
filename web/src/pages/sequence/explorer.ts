// Endpoint explorer model for «Secuencia»: one row per flow (every HTTP route,
// gRPC method, consumer and cron), grouped by repo and controller/file.
import type { FlowSummary } from '../../api/types'

export interface Endpoint {
  id: string
  /** GET, POST… for HTTP; gRPC; EVENTO; CRON. */
  method: string
  /** Route, RPC, topic or schedule (monospace). */
  path: string
  handler: string
  repo: string
  group: string
  kind: string
  steps: number
  crossRepos: number
  critical: boolean
  name: string
  framework?: string
  flow: FlowSummary
}

export interface EndpointFilters {
  q: string
  repo: string
  method: string
  kind: string
  crossOnly: boolean
}

export const emptyFilters: EndpointFilters = { q: '', repo: '', method: '', kind: '', crossOnly: false }

const KIND_METHOD: Record<string, string> = { grpc: 'gRPC', consumer: 'EVENTO', cron: 'CRON', job: 'TAREA' }

/** Derives the endpoint row of a flow (older analyses only have the trigger). */
export function endpointOf(f: FlowSummary): Endpoint {
  let method = f.method || KIND_METHOD[f.kind] || ''
  let path = f.route || ''
  const t = f.trigger || ''
  if (f.kind === 'http' && (!method || !path)) {
    const m = /^(\S+)\s+(.*)$/.exec(t)
    if (m) { method = method || m[1]; path = path || m[2] }
  }
  if (f.kind === 'grpc') { method = 'gRPC'; path = path || t.replace(/ · gRPC$/, '') }
  if (f.kind === 'consumer') path = t.replace(/^consume /, '')
  if (f.kind === 'cron') path = t.replace(/^cron · /, '')
  if (f.kind === 'job') { method = 'TAREA'; path = t }
  const repo = f.repo || f.repos?.[0] || '—'
  const nRepos = f.repos?.length ?? 0
  const crossRepos = (f.cross_repo ?? nRepos > 1) ? nRepos : 0
  return {
    id: f.id, method: method || f.kind.toUpperCase(), path: path || t, handler: f.handler || f.detected_name || '', repo,
    group: f.group || 'Otros', kind: f.kind, steps: f.steps, crossRepos, critical: f.critical, name: f.name || f.detected_name, framework: f.framework, flow: f,
  }
}

const norm = (s: string) => s.toLowerCase()

export function filterEndpoints(eps: Endpoint[], fl: EndpointFilters): Endpoint[] {
  const q = norm(fl.q.trim())
  return eps.filter((e) => {
    if (fl.repo && e.repo !== fl.repo) return false
    if (fl.method && e.method !== fl.method) return false
    if (fl.kind && e.kind !== fl.kind) return false
    if (fl.crossOnly && e.crossRepos < 2) return false
    if (!q) return true
    return norm(`${e.method} ${e.path} ${e.handler} ${e.name} ${e.group}`).includes(q)
  })
}

export interface EndpointGroup { key: string; label: string; items: Endpoint[] }
export interface RepoGroup { repo: string; count: number; groups: EndpointGroup[] }

const METHOD_ORDER = ['GET', 'POST', 'PUT', 'PATCH', 'DELETE', 'HEAD', 'OPTIONS', 'ANY', 'SOAP', 'gRPC', 'EVENTO', 'CRON']
const methodRank = (m: string) => { const i = METHOD_ORDER.indexOf(m); return i < 0 ? METHOD_ORDER.length : i }

/** Groups by repo → controller/file; the critical flow's repo goes first, then by name. Rows sort by path, then method. */
export function groupEndpoints(eps: Endpoint[]): RepoGroup[] {
  const repos = new Map<string, Map<string, Endpoint[]>>()
  for (const e of eps) {
    if (!repos.has(e.repo)) repos.set(e.repo, new Map())
    const g = repos.get(e.repo)!
    if (!g.has(e.group)) g.set(e.group, [])
    g.get(e.group)!.push(e)
  }
  const out: RepoGroup[] = []
  for (const [repo, groups] of repos) {
    const gs: EndpointGroup[] = []
    for (const [label, items] of groups) {
      items.sort((a, b) => a.path.localeCompare(b.path) || methodRank(a.method) - methodRank(b.method))
      gs.push({ key: `${repo}/${label}`, label, items })
    }
    gs.sort((a, b) => a.label.localeCompare(b.label))
    out.push({ repo, count: gs.reduce((n, g) => n + g.items.length, 0), groups: gs })
  }
  const hasCritical = (r: RepoGroup) => r.groups.some((g) => g.items.some((e) => e.critical))
  out.sort((a, b) => Number(hasCritical(b)) - Number(hasCritical(a)) || a.repo.localeCompare(b.repo))
  return out
}

/** Distinct values for the filter selects. */
export function facets(eps: Endpoint[]) {
  const repos = [...new Set(eps.map((e) => e.repo))].sort()
  const methods = [...new Set(eps.map((e) => e.method))].sort((a, b) => methodRank(a) - methodRank(b) || a.localeCompare(b))
  const kinds = [...new Set(eps.map((e) => e.kind))].sort()
  return { repos, methods, kinds }
}

/** Badge colors per method (text ≥ 4.5:1 on the soft background). */
export function methodTone(m: string): { bg: string; fg: string } {
  switch (m) {
    case 'GET': return { bg: '#E7F6EC', fg: '#1E7A3E' }
    case 'POST': return { bg: '#E8EEFD', fg: '#2549C4' }
    case 'PUT': return { bg: '#FDF1E3', fg: '#9A5212' }
    case 'PATCH': return { bg: '#F1EAFB', fg: '#6B3FB5' }
    case 'DELETE': return { bg: '#FCE9E9', fg: '#B42323' }
    case 'gRPC': return { bg: '#E3F5F4', fg: '#16706A' }
    case 'EVENTO': return { bg: '#FFF0E0', fg: '#A04E00' }
    case 'CRON': return { bg: '#EEF0F3', fg: '#4A5361' }
    default: return { bg: '#EEF0F3', fg: '#4A5361' }
  }
}

export const KIND_LABEL: Record<string, string> = { http: 'HTTP', grpc: 'gRPC', consumer: 'Evento', cron: 'Cron', job: 'Tarea' }

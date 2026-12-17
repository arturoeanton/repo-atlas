import { useQuery, keepPreviousData } from '@tanstack/react-query'
import type * as T from './types'

export class ApiError extends Error {
  constructor(public status: number, message: string, public retryAfter?: number) { super(message) }
}

const HEADERS = { 'X-Requested-With': 'repoatlas' }

/** Fired on a 401 from any call but /api/me: the app re-checks the session and sends the user to /login?next=…. */
export const UNAUTHORIZED_EVENT = 'ra:unauthorized'

/** Seconds from a Retry-After header (delta-seconds or HTTP date). */
function retryAfterSeconds(h: string | null): number | undefined {
  if (!h) return undefined
  const n = Number(h)
  if (Number.isFinite(n)) return Math.max(0, Math.ceil(n))
  const t = Date.parse(h)
  return Number.isNaN(t) ? undefined : Math.max(0, Math.ceil((t - Date.now()) / 1000))
}

/** A message for people: rate limits, AI unavailable, expired session and network failures get their own wording. */
export function errorMessage(e: unknown): string {
  if (e instanceof ApiError) {
    if (e.status === 429) return `Demasiadas solicitudes seguidas. Vuelve a intentarlo${e.retryAfter ? ` en ${e.retryAfter} s` : ' en unos segundos'}.`
    if (e.status === 503) return e.message && !/^Error 503$/.test(e.message) ? e.message : 'El servicio de IA no está disponible en este momento.'
    if (e.status === 401) return 'Tu sesión expiró. Vuelve a iniciar sesión.'
    return e.message
  }
  if (e instanceof TypeError) return 'No se pudo conectar con el servidor. Revisa tu conexión e inténtalo de nuevo.'
  return e instanceof Error ? e.message : String(e)
}

export async function api<R>(path: string, init: RequestInit = {}): Promise<R> {
  const res = await fetch(path, {
    credentials: 'same-origin',
    ...init,
    headers: { ...HEADERS, ...(init.body ? { 'Content-Type': 'application/json' } : {}), ...(init.headers ?? {}) },
  })
  if (!res.ok) {
    let msg = `Error ${res.status}`
    try { msg = (await res.json()).error ?? msg } catch { /* not JSON */ }
    if (res.status === 401 && path !== '/api/me' && !path.startsWith('/api/auth/') && typeof window !== 'undefined') {
      window.dispatchEvent(new Event(UNAUTHORIZED_EVENT))
    }
    throw new ApiError(res.status, msg, retryAfterSeconds(res.headers?.get?.('Retry-After') ?? null))
  }
  return res.json() as Promise<R>
}

export const post = <R>(path: string, body?: unknown) => api<R>(path, { method: 'POST', body: body === undefined ? undefined : JSON.stringify(body) })

const ws = (slug: string) => `/api/workspaces/${encodeURIComponent(slug)}`

export const useMe = () => useQuery({ queryKey: ['me'], queryFn: () => api<T.Me>('/api/me'), retry: false, staleTime: 60_000 })
export const useAuthConfig = () => useQuery({ queryKey: ['auth-config'], queryFn: () => api<T.AuthConfig>('/api/auth/config') })
export const useAIStatus = () => useQuery({ queryKey: ['ai-status'], queryFn: () => api<T.AIStatus>('/api/ai/status'), staleTime: 30_000 })
export const useAISettings = (enabled = true) => useQuery({ queryKey: ['ai-settings'], queryFn: () => api<T.AISettingsResponse>('/api/ai/settings'), enabled, staleTime: 0 })
export const saveAISettings = (d: T.AIDraft) => api<T.AISettingsResponse>('/api/ai/settings', { method: 'PUT', body: JSON.stringify(d) })
export const resetAISettings = () => api<T.AISettingsResponse>('/api/ai/settings', { method: 'DELETE' })
export const listAIModels = (provider: T.AIProviderName, d: T.AIDraft) => post<{ models: T.AIModel[]; error?: string }>('/api/ai/models', { ...d, provider })
export const testAIProvider = (provider: T.AIProviderName, d: T.AIDraft) => post<T.AITestResult>('/api/ai/test', { ...d, provider })
export const useRepos = (params: Record<string, string> = {}) => {
  const qs = new URLSearchParams(Object.entries(params).filter(([, v]) => v)).toString()
  return useQuery({ queryKey: ['repos', qs], queryFn: () => api<T.ReposResponse>(`/api/repos${qs ? `?${qs}` : ''}`) })
}
export const useWorkspaces = () => useQuery({ queryKey: ['workspaces'], queryFn: () => api<T.WorkspaceSummary[]>('/api/workspaces') })
export const useWorkspace = (slug: string) => useQuery({
  queryKey: ['ws', slug], queryFn: () => api<T.WorkspaceInfo>(ws(slug)),
  // Poll while an analysis is running so the progress and new results show up.
  refetchInterval: (q) => (q.state.data?.analysis && ['queued', 'running'].includes(q.state.data.analysis.status) ? 1500 : false),
})
// Workspace data is keyed by the result id: a new analysis refetches everything.
const wsQuery = <R>(slug: string, rid: number | undefined, part: string) =>
  ({ queryKey: ['ws', slug, rid, part], queryFn: () => api<R>(`${ws(slug)}/${part}`), enabled: rid !== undefined, staleTime: 5 * 60_000 })
// Older results may carry null instead of [] (a single repo has no edges).
const normalizeTopology = (t: T.Topology): T.Topology => ({ ...t, nodes: t.nodes ?? [], edges: t.edges ?? [], clients: t.clients ?? [] })
export const useTopology = (slug: string, rid?: number) => useQuery({ ...wsQuery<T.Topology>(slug, rid, 'topology'), select: normalizeTopology })
export const useC4 = (slug: string, rid?: number) => useQuery(wsQuery<T.C4Views>(slug, rid, 'c4'))
/** C4 export: Structurizr DSL (the whole model), or one level as a Mermaid C4 diagram or as SVG. */
export const c4ExportURL = (workspace: string, format: 'structurizr' | 'mermaid' | 'svg', level?: string, container?: string) =>
  `/api/export/c4?${new URLSearchParams({ workspace, format, ...(level ? { level } : {}), ...(container ? { container } : {}) })}`
/** Stores or removes a correction made by hand to the C4 model: a name, or a relation the code does not show. */
export const setC4Edit = (slug: string, e: { kind: 'name' | 'rel'; target: string; to?: string; text?: string; remove?: boolean }) =>
  api<{ ok: boolean }>(`${ws(slug)}/c4/edits`, { method: 'PUT', body: JSON.stringify(e) })
/** Declares (to) or removes (to = '') where a package client of a repo sends its calls. */
export const setClientLink = (slug: string, from: string, client: string, to: string, entry = '') =>
  api<{ ok: boolean }>(`${ws(slug)}/links`, { method: 'PUT', body: JSON.stringify({ from, client, to, entry }) })
export const useFlows = (slug: string, rid?: number) => useQuery(wsQuery<T.FlowSummary[]>(slug, rid, 'flows'))
export const useFlow = (slug: string, rid: number | undefined, id: string) => useQuery({ ...wsQuery<T.FlowDetail>(slug, rid, `flows/${encodeURIComponent(id)}`), enabled: rid !== undefined && !!id })
export const useMachines = (slug: string, rid?: number) => useQuery(wsQuery<T.MachineSummary[]>(slug, rid, 'state-machines'))
export const useMachine = (slug: string, rid: number | undefined, id: string) => useQuery({ ...wsQuery<T.MachineDetail>(slug, rid, `state-machines/${encodeURIComponent(id)}`), enabled: rid !== undefined && !!id })
export const useURLsAI = (slug: string, rid?: number) => useQuery(wsQuery<T.URLsAIStatus>(slug, rid, 'flows/ai'))
export const completeURLs = (slug: string) => post<T.URLsAIStatus>(`${ws(slug)}/flows/ai`)
export const useStatesAI = (slug: string, rid?: number) => useQuery(wsQuery<T.StatesAIStatus>(slug, rid, 'state-machines/ai'))
export const useSqlExplain = (slug: string, rid: number | undefined, id: string, enabled: boolean) =>
  useQuery({ ...wsQuery<T.SqlExplainStatus>(slug, rid, `data-model/explain?q=${encodeURIComponent(id)}`), enabled: enabled && rid !== undefined && !!id })
export const explainSql = (slug: string, id: string, regenerate = false) => post<T.SqlExplainStatus>(`${ws(slug)}/data-model/explain`, { id, regenerate })
export const completeStates = (slug: string) => post<T.StatesAIStatus>(`${ws(slug)}/state-machines/ai`)
export const useUseCases = (slug: string, rid?: number) => useQuery(wsQuery<T.UseCaseRow[]>(slug, rid, 'use-cases'))
// Results stored before lists were normalized may carry null instead of [].
const theoryLists = ['critical_chain', 'key_files', 'reading_path', 'decisions', 'concepts', 'owners'] as const
export const useTheory = (slug: string, rid?: number) =>
  useQuery({
    ...wsQuery<T.TheoryResponse>(slug, rid, 'theory'),
    select: (d: T.TheoryResponse) => {
      const base = { ...d.base } as Record<string, unknown>
      for (const k of theoryLists) base[k] ??= []
      return { ...d, base: base as unknown as T.TheoryResponse['base'] }
    },
  })
// The contract promises lists, but normalize nulls anyway (older results, partial backends).
const arr = <V,>(v: V[] | null | undefined): V[] => v ?? []
export function normalizeDataModel(d: Partial<T.DataModel> | null | undefined): T.DataModel {
  return {
    databases: arr(d?.databases).map((x) => ({ ...x, repos: arr(x.repos) })),
    tables: arr(d?.tables).map((t) => ({
      ...t, sources: arr(t.sources), defined_in: arr(t.defined_in), readers: arr(t.readers), writers: arr(t.writers),
      columns: arr(t.columns).map((c) => ({ ...c, fk: c.fk ?? null, sensitive: c.sensitive ?? '' })), evidence: arr(t.evidence),
    })),
    relations: arr(d?.relations),
    queries: arr(d?.queries).map((q) => ({ ...q, table_ids: arr(q.table_ids), sql: q.sql ?? '', function: q.function ?? '' })),
    sensitive: arr(d?.sensitive),
    key_patterns: arr(d?.key_patterns).map((k) => ({ ...k, structure: k.structure ?? '', ttl: !!k.ttl, commands: arr(k.commands), readers: arr(k.readers), writers: arr(k.writers), evidence: arr(k.evidence) })),
    ...(d?.coverage ? { coverage: { ...d.coverage, gaps: arr(d.coverage.gaps).map((g) => ({ ...g, signals: arr(g.signals) })), query_only: arr(d.coverage.query_only), unlinked_fks: arr(d.coverage.unlinked_fks), needs_ai: !!d.coverage.needs_ai } } : {}),
    ...(d?.ai ? { ai: { ...d.ai, pct: Math.max(0, Math.min(100, Math.round(d.ai.pct ?? 0))), dropped: d.ai.dropped ?? 0 } } : {}),
  }
}
/** AI completion of the data model (up to ~3 min with agy; 503 without AI). Returns the merged model. */
export const completeDataModel = async (slug: string) => normalizeDataModel(await post<T.DataModel>(`${ws(slug)}/data-model/ai`))
// «Clases»: one package (or one class and its neighbours) per request.
export const useClasses = (slug: string, rid: number | undefined, pkg: string, focus: string, sel = '') => {
  const qs = new URLSearchParams()
  if (pkg) qs.set('package', pkg)
  if (focus) qs.set('focus', focus)
  else if (sel) qs.set('class', sel)
  const q = qs.toString()
  return useQuery({ ...wsQuery<T.ClassView>(slug, rid, `classes${q ? `?${q}` : ''}`), placeholderData: keepPreviousData })
}
export const useDataModel = (slug: string, rid?: number) =>
  useQuery({ ...wsQuery<T.DataModel>(slug, rid, 'data-model'), select: normalizeDataModel })
// Inspections (Seguridad / Calidad). Secrets keep only where they are: never a value or snippet.
const evid = (e: T.Evidence | null | undefined): T.Evidence => ({ repo: e?.repo ?? '', path: e?.path ?? '', line: e?.line, line_end: e?.line_end, snippet: e?.snippet })
const SEV = ['alto', 'medio', 'bajo'] as const
export function normalizeInspection(d: Partial<T.Inspection> | null | undefined, kind: T.InspectionKind): T.Inspection {
  const findings = arr(d?.findings).map((f) => ({ ...f, related: arr(f.related), evidence: evid(f.evidence), description: f.description ?? '', fix_hint: f.fix_hint ?? '' }))
  const s = d?.summary
  const count = (sev: T.Severity) => findings.filter((f) => f.severity === sev).length
  const surface = d?.attack_surface
  return {
    kind: d?.kind ?? kind,
    summary: {
      total: s?.total ?? findings.length,
      alto: s?.alto ?? count('alto'), medio: s?.medio ?? count('medio'), bajo: s?.bajo ?? count('bajo'),
      by_category: arr(s?.by_category), by_repo: arr(s?.by_repo),
      score: typeof s?.score === 'number' ? s.score : null,
    },
    categories: arr(d?.categories),
    findings: findings.filter((f) => SEV.includes(f.severity)),
    attack_surface: {
      public_entries: arr(surface?.public_entries),
      unauthenticated: arr(surface?.unauthenticated),
      secrets: arr(surface?.secrets).map((x) => ({ repo: x.repo, kind: x.kind, evidence: { repo: x.evidence?.repo ?? x.repo, path: x.evidence?.path ?? '', line: x.evidence?.line, line_end: x.evidence?.line_end } })),
    },
  }
}
export const useSecurity = (slug: string, rid?: number) =>
  useQuery({ ...wsQuery<T.Inspection>(slug, rid, 'security'), select: (d: T.Inspection) => normalizeInspection(d, 'security') })
export const useQuality = (slug: string, rid?: number) =>
  useQuery({ ...wsQuery<T.Inspection>(slug, rid, 'quality'), select: (d: T.Inspection) => normalizeInspection(d, 'quality') })
export function normalizeFix(d: Partial<T.FixSuggestion>): T.FixSuggestion {
  return {
    finding_id: d.finding_id ?? '', summary: d.summary ?? '', explanation: d.explanation ?? '', patch: d.patch ?? '',
    steps: arr(d.steps), tests: arr(d.tests), risks: d.risks ?? '', citations: arr(d.citations),
    verified: !!d.verified, provider: d.provider ?? '', model: d.model ?? '', cached: !!d.cached,
  }
}
/** AI fix suggestion for one finding (10 s – 2 min; 503 without AI). Never applied by RepoAtlas. */
export const suggestFix = async (slug: string, id: string) => normalizeFix(await post<T.FixSuggestion>(`${ws(slug)}/findings/fix`, { id }))
export const useMetrics = (slug: string, rid: number | undefined, params: Record<string, string>) => {
  const qs = new URLSearchParams(Object.entries(params).filter(([, v]) => v)).toString()
  return useQuery(wsQuery<T.MetricsResponse>(slug, rid, `metrics${qs ? `?${qs}` : ''}`))
}
/** Hands the line coverage of a repo to the workspace: a report's text, a percentage, or neither to remove it. */
export const setCoverage = (slug: string, body: { repo: string; name?: string; report?: string; pct?: number }) =>
  api<{ repo: string; coverage: number | null }>(`${ws(slug)}/coverage`, { method: 'PUT', body: JSON.stringify(body) })
export const usePackages = (repo: string) => useQuery({ queryKey: ['packages', repo], queryFn: () => api<T.PackagesResponse>(`/api/repos/${encodeURIComponent(repo)}/packages`) })

export const fetchFile = (repo: string, path: string, start?: number, end?: number, reveal?: boolean) =>
  api<T.FileResponse>(`/api/files?${new URLSearchParams({ repo, path, ...(start ? { start: String(start) } : {}), ...(end ? { end: String(end) } : {}), ...(reveal ? { reveal: '1' } : {}) })}`)

export const troubleshoot = (slug: string, symptom: string) => post<T.Diagnosis>(`${ws(slug)}/troubleshoot`, { symptom })
export const generateTheory = (slug: string) => post<T.TheoryAI>(`${ws(slug)}/theory/ai`)
/** «Resumen»: per-repo cards; polls every 3 s while an AI summary is being written. */
export const useSummary = (slug: string, rid?: number) =>
  useQuery({
    ...wsQuery<T.RepoSummary[]>(slug, rid, 'summary'),
    refetchInterval: (q) => (q.state.data?.some((r) => r.status === 'pending') ? 3000 : false),
  })
/** Queues an AI (re)generation of one repo's summary (202 → status pending). */
export const regenerateSummary = (slug: string, repo: string) => post<{ repo: string; status: T.SummaryStatus }>(`${ws(slug)}/summary/${encodeURIComponent(repo)}/generate`)
export const startAnalysis = (body: { repo_ids?: number[]; workspace?: string }) => post<{ id: number; workspace: string }>('/api/analyses', body)

/** Streams the agent answer (SSE over POST). */
export async function streamAgent(slug: string, body: unknown, onEvent: (e: T.AgentEvent) => void, signal?: AbortSignal) {
  const res = await fetch(`${ws(slug)}/agent`, { method: 'POST', credentials: 'same-origin', headers: { ...HEADERS, 'Content-Type': 'application/json' }, body: JSON.stringify(body), signal })
  if (!res.ok || !res.body) {
    let msg = `Error ${res.status}`
    try { msg = (await res.json()).error ?? msg } catch { /* not JSON */ }
    onEvent({ type: 'error', message: res.status === 429 || res.status === 503 || res.status === 401 ? errorMessage(new ApiError(res.status, msg, retryAfterSeconds(res.headers.get('Retry-After')))) : msg })
    return
  }
  const reader = res.body.getReader()
  const dec = new TextDecoder()
  let buf = ''
  for (;;) {
    const { done, value } = await reader.read()
    if (done) break
    buf += dec.decode(value, { stream: true })
    let i
    while ((i = buf.indexOf('\n\n')) >= 0) {
      const chunk = buf.slice(0, i)
      buf = buf.slice(i + 2)
      const data = chunk.split('\n').filter((l) => l.startsWith('data: ')).map((l) => l.slice(6)).join('\n')
      if (data) onEvent(JSON.parse(data) as T.AgentEvent)
    }
  }
}

export const exportURL = (view: string, format: 'svg' | 'mermaid', params: Record<string, string>) =>
  `/api/export/${view}?${new URLSearchParams({ ...params, format })}`

// «Personas»: who knows what (never blame). Lists are normalized (older results have none).
export function normalizePeople(d: Partial<T.PeopleResponse> | null | undefined): T.PeopleResponse {
  return {
    analyzed: !!d?.analyzed, fictional: !!d?.fictional, max_files: d?.max_files ?? 150, github_prs: !!d?.github_prs,
    window: { commits: d?.window?.commits ?? 0, limit: d?.window?.limit ?? 0, since: d?.window?.since, until: d?.window?.until, shallow: !!d?.window?.shallow },
    repos: arr(d?.repos).map((r) => ({
      ...r, activity_weekly: arr(r.activity_weekly), calendar: arr(r.calendar), notes: arr(r.notes), prs: arr(r.prs), files: arr(r.files),
      contributors: arr(r.contributors).map((p) => ({ ...p, areas: arr(p.areas), languages: arr(p.languages), recent: arr(p.recent), weekly: arr(p.weekly) })),
      areas: arr(r.areas).map((a) => ({ ...a, experts: arr(a.experts), declared_owners: arr(a.declared_owners), recent: arr(a.recent) })),
    })),
  }
}
export const usePeople = (slug: string, rid?: number) => useQuery({ ...wsQuery<T.PeopleResponse>(slug, rid, 'people'), select: normalizePeople })
const peopleQS = (repo: string, path: string, line?: number) => new URLSearchParams({ repo, path, ...(line ? { line: String(line) } : {}) }).toString()
export const fetchPeopleFile = (slug: string, repo: string, path: string) => api<T.PeopleFileContext>(`${ws(slug)}/people/file?${peopleQS(repo, path)}`)
export const fetchPeopleLine = (slug: string, repo: string, path: string, line: number) => api<T.PeopleFileContext>(`${ws(slug)}/people/line?${peopleQS(repo, path, line)}`)

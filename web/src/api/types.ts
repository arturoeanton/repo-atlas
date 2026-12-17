// Types mirror the Go JSON (internal/analysis/model, graph, flows, importance, metrics, ai).

export interface Evidence { repo: string; path: string; line?: number; line_end?: number; snippet?: string }
export type Severity = 'alto' | 'medio' | 'bajo'
export interface Finding { id: string; repo: string; rule: string; severity: Severity; title: string; node_id?: string; func_id?: string; evidence: Evidence }

export interface Me { id: number; login: string; name: string; avatar_url: string; demo: boolean; has_token: boolean; scopes: string }
export interface AuthConfig { oauth: boolean; token_login: boolean; dev_token: boolean; demo: boolean }

export interface RepoRow {
  id: number; full_name: string; owner: string; name: string; description: string; private: boolean
  languages: string[]; runtime?: string; kind?: string; kind_label?: string
  analyzed_at: string | null; health: number | null; critical_findings: number; demo: boolean; pushed_at: string | null; workspace?: string
}
export interface ReposResponse {
  repos: RepoRow[]; total: number; orgs: string[]; analyzed: number; monorepos: number; monorepo_tools: string[]
  languages: string[]; critical_findings: number; critical_repos: number; synced_at: string | null
}

export interface StageState { key: string; label: string; status: 'pending' | 'running' | 'done' | 'failed'; pct: number; detail?: string }
export interface Analysis { id: number; workspace: string; status: 'queued' | 'running' | 'done' | 'failed'; stages: StageState[]; error: string; created_at: string; finished_at?: string }

export interface WorkspaceInfo {
  slug: string; name: string; demo: boolean; analysis?: Analysis
  /** the user owns it: can declare connections */
  can_edit?: boolean
  repos?: { id: number; name: string; full_name: string; commit_sha: string; kind: string; monorepo: boolean; owners: string[] }[]
  languages?: string[]; analyzed_at?: string; result_id?: number
  flows?: { id: string; critical: boolean }[]; machines?: { id: string; name: string }[]
  /** partial analysis: stage key -> notes (a detector failed or was cut short) */
  degraded?: Record<string, string[] | null>
  /** made by an older version of the analyzer: analyze again to see what it learned since */
  stale?: boolean
}
export interface WorkspaceSummary { slug: string; name: string; demo: boolean; repos: number; analysis?: Analysis }

export interface GraphNode {
  id: string; kind: 'repo' | 'infra' | 'external'; label: string; repo?: string; repo_id?: number; lang?: string; runtime?: string; subtitle: string
  repo_kind?: string; owners?: string[]; inputs: string[]; outputs: string[]; topics?: string[]; evidence: Evidence[]; findings: Finding[]
  /** programs the repo builds and runs, when it has several (API + worker) */
  units?: GraphUnit[]
}
export interface GraphUnit { name: string; kind: string; label: string; dir: string; runs: string; exposes: string; uses?: string[]; evidence: Evidence }
export interface GraphEdge {
  id: string; from: string; to: string; kind: 'sync' | 'async' | 'dep'; protocol: string; label: string
  topics?: string[]; routes?: string[]; confidence: 'alta' | 'media' | 'baja' | 'declarada'; evidence: Evidence[]; notes?: string[]
}
/** A client from a package (C#, Roslyn) that receives a repo's data calls: an edge only once a person declares its target. */
export interface TopologyClient {
  repo: string; type: string; namespace?: string; package?: string; methods: string[]; calls: number; evidence: Evidence[]
  target?: string; target_by?: string
  /** the entry of the target its calls arrive at («POST /data/{name}»), when a person said it */
  target_entry?: string
  /** the target was learned from what a person declared for this repo */
  learned_from?: string
  suggest?: { repo: string; key: string; evidence: Evidence }
}
export interface GraphStoreUser { repo: string; access: string; reads?: string[]; writes?: string[]; evidence?: Evidence }
/** A data store (database, cache, bucket) with the services that use it. */
export interface GraphStore { id: string; kind: string; label: string; name?: string; users: GraphStoreUser[]; shared?: boolean }
/** The C4 model of a workspace: each level drawn as a graph. */
export interface C4Views {
  context: Topology; containers: Topology; components: Record<string, Topology>
  list: { id: string; name: string; components: number }[]
  /** corrections made by hand, applied to the views above */
  edits?: C4Edit[]; can_edit?: boolean
}
export interface C4Edit { kind: 'name' | 'rel'; target: string; to?: string; text: string; by?: string }
export interface Topology { nodes: GraphNode[]; edges: GraphEdge[]; clients?: TopologyClient[]; stores?: GraphStore[]; data_findings?: Finding[] }

/** Lifeline: repo / infra (topology ids), component (cmp:<repo>:<name>), ext (API externa) or actor (who triggers the entry). */
export interface Participant { id: string; label: string; kind: string; lang?: string; subtitle?: string; repo?: string; layer?: string; ai?: boolean; evidence?: Evidence; note?: string }
export interface URLsAIStatus {
  gaps: number; calls: number; sample?: { repo: string; path: string; line: number; why: string }[]
  ai?: { provider: string; model?: string; generated_at: string; added: number; rejected: number }
}
export interface FlowStep { n: number; from: string; to: string; label: string; kind: 'call' | 'return' | 'event' | 'error'; handler?: string; confidence: string; evidence: Evidence; from_fn?: string; to_fn?: string; /** type of the package client the call goes through */ client?: string }
export interface Flow {
  id: string; name: string; detected_name: string; entry_id: string; kind: string; trigger: string; repos: string[]; infra: string[]
  participants: Participant[]; steps: FlowStep[]; functions: Record<string, string[]>; confidence: string; critical: boolean
  method?: string; route?: string; repo?: string; framework?: string; handler?: string; group?: string; file?: string
  cross_repo?: boolean; internal?: boolean; external?: string[]; truncated?: boolean
  /** the same flow class by class, when `steps` is service by service */
  detail?: { participants: Participant[]; steps: FlowStep[] }
}
export interface FlowSummary {
  id: string; name: string; detected_name: string; ai_named: boolean; trigger: string; kind: string; repos: string[]; steps: number; critical: boolean; confidence: string
  /** Endpoint fields (analyses before per-endpoint flows don't have them). */
  method?: string; route?: string; repo?: string; framework?: string; handler?: string; group?: string; file?: string; cross_repo?: boolean; internal?: boolean
}
export interface FlowDetail { flow: Flow; findings: Record<string, Finding[]>; queries?: Record<string, DbQuery>; ai_named: boolean }

export interface MachineState { name: string; initial?: boolean; final?: boolean; tested: boolean }
export interface Transition { from: string; to: string; trigger: string; guarded: boolean; dominant: boolean; confidence: string; evidence: Evidence; ai?: boolean; note?: string }
export interface StateMachine {
  id: string; name: string; entity: string; repo: string; evidence: Evidence; states: MachineState[]; transitions: Transition[]; alerts: Finding[]; dominant_file?: string
  /** enum: declared enum · sql: UPDATE … SET col = 'x' · ia: proposed by AI */
  source?: 'enum' | 'sql' | 'ia'
  /** state writes whose value is a parameter (SET status = $1) */
  dynamic?: Evidence[]
  ai?: { provider: string; model?: string; added: number }
}
export interface MachineSummary { id: string; name: string; entity: string; repo: string; states: number; transitions: number; alerts: number; source?: string; ai?: boolean }
export interface StatesAIStatus {
  gap_files: number; dynamic: number; gaps?: { repo: string; path: string; line: number; why: string }[]
  ai?: { provider: string; model?: string; generated_at: string; added: number; rejected: number }
}
export interface MachineDetail { machine: StateMachine; repo: string; lang: string }

export interface UseCaseStep { n: number; title: string; participant: string; label: string; lang?: string; kind: string; failures: Finding[]; flow_steps: number[] }
export interface UseCase {
  id: string; name: string; kind: string; trigger: string; repo: string; repos: number; flow_id?: string; tests: number | null
  steps: UseCaseStep[]; success: string[]; errors: string[]; evidence: Evidence
}
export interface UseCaseRow { use_case: UseCase; name: string; actor: string; summary: string; ai: boolean }

export interface Ref { repo: string; path: string; line?: number }
export interface Hypothesis { title: string; probability: 'alta' | 'media' | 'baja'; why: string; verify: string; code: Ref | null; link?: { view: string; id?: string; label: string } }
export interface Diagnosis {
  symptom: string; flow_id?: string; flow_name?: string; steps: number[]; hypotheses: Hypothesis[]
  where_to_look: { logs?: string; metric?: string; config?: string }; generated_by: string; verified: boolean; provider_note?: string
}

export interface KeyFile { repo: string; path: string; lines: number; role: string; dependents: number; churn_90d: number | null; in_critical: boolean; score: number }
export interface Decision { id: string; title: string; detail: string; severity: 'info' | 'atencion' | 'riesgo'; evidence: Evidence[] }
export interface TheoryBase {
  critical_flow_id?: string; critical_chain: Participant[]; critical_share_pct: number | null; key_files: KeyFile[]
  reading_path: { repo: string; path: string; role: string; minutes: number; lines: number }[]
  decisions: Decision[]; concepts: { name: string; kind: string; evidence: Evidence }[]; owners: { team: string; repos: string[] }[]; repos: number
}
export interface TheoryAI {
  sentence: string
  concepts: { name: string; symbol: string; ref: Ref | null }[]
  reading_path: { repo: string; path: string; why: string }[]
  decisions: { title: string; detail: string; severity: 'info' | 'atencion' | 'riesgo'; evidence: Ref[] }[]
  faq: { question: string; answer: string; citations: Ref[]; verified: boolean }[]
  flow_names: { id: string; name: string }[]
  use_cases: { id: string; name: string; actor: string; summary: string }[]
  provider: string; model: string; unverified?: string[]
}
export interface TheoryResponse { base: TheoryBase; rule_sentence: string; ai: TheoryAI | null; critical_flow_name: string; repos: number }

export interface RepoHealth {
  repo: string; repo_id: number; lang: string; loc: number; avg_complexity: number | null; duplication_pct: number | null
  coverage: number | null; coverage_source?: string; outdated_deps: number | null; bus_factor: number | null; fan_in: number; fan_out: number; health: number; flags: string[]
}
export interface Hotspot { repo: string; path: string; file: string; changes: number; complexity: number; score: number; relative: number }
export interface DoraCard { key: string; label: string; value: number | null; display: string; level?: string; previous: number | null; delta?: string; better?: boolean; source: string; note?: string; needs?: string; state?: MetricState; why?: string }
/** ok: has data · parcial: some repos do · sin_conexion: the analysis did not read the source · sin_datos: it did, and there is not enough. */
export type MetricState = 'ok' | 'parcial' | 'sin_conexion' | 'sin_datos'
export interface MetricSource { key: 'code' | 'git' | 'github' | 'coverage'; label: string; feeds: string; state: MetricState; detail: string; with: number; total: number }
export interface MetricsResponse {
  code: { repos: RepoHealth[]; hotspots: Hotspot[]; thresholds: { avg_complexity: number; duplication_pct: number; coverage: number; bus_factor: number; bus_factor_min_commits?: number }; git_available: boolean; hotspot_days?: number }
  delivery: {
    period_days: number; dora: DoraCard[]; available: boolean; reason?: string
    prs: { first_review_hours: number | null; cycle_days: number | null; avg_size: number | null; stale_open: number; stale_top_repo?: string; stale_top_count?: number; samples: number; needs?: string; state?: MetricState; why?: string }
  }
  teams: string[]; repos: string[]; delivery_errors?: Record<string, string>
  sources?: MetricSource[]; can_upload?: boolean
}

export interface Package { id: string; name: string; dir: string; lang: string; layer: string; framework?: string; manifest: string; declared?: string[] }
export interface PackageEdge { from: string; to: string; declared: boolean; imported: boolean; violation?: boolean; evidence?: Evidence[] }
export interface Monorepo {
  tools: string[]; tool_files: string[]; packages: Package[]; edges: PackageEdge[]; cycles: string[][] | null; orphans: string[] | null
  violations: Finding[] | null; findings: Finding[] | null; languages: { name: string; files: number; lines: number; pct: number }[]
  layers: { id: string; label: string; detail: string }[]
}
export interface PackagesResponse { repo: { id: number; name: string; full_name: string }; commit_sha: string; analyzed_at: string; kind: string; monorepo: Monorepo | null; inventory: { languages: { name: string; pct: number }[] } }

/** masked: lines with secret-shaped values hidden by the API (reveal=1 shows them). */
export interface FileResponse { repo: string; path: string; commit_sha: string; start: number; end: number; total: number; lines: string[]; masked?: number }

export interface AIStatus { enabled: boolean; provider?: string; model?: string; message: string; checked: { name: string; ok: boolean; error?: string }[] }
export interface Citation { repo?: string; path?: string; line_start?: number; line_end?: number; node_id?: string }
export interface AgentStep { tool: string; summary: string }
export interface Highlight { ids: string[]; role: 'source' | 'affected' }
export interface AgentEvent {
  type: 'status' | 'step' | 'highlight' | 'delta' | 'done' | 'error'
  provider?: string; model?: string; step?: AgentStep; highlight?: Highlight; text?: string; answer?: string
  citations?: Citation[]; verified?: boolean; steps?: AgentStep[]; highlights?: Highlight[]; cached?: boolean; message?: string
}

// Data model (vista «Datos»): see docs/DATA_MODEL_CONTRACT.md.
export type SensitiveKind = '' | 'pii' | 'secret' | 'financial' | 'credential'
export interface DbInfo { id: string; kind: string; label: string; repos: string[]; tables: number }
export interface DbColumn {
  name: string; type: string; pk: boolean; nullable: boolean; unique: boolean; fk: { table: string; column: string } | null; sensitive: SensitiveKind
  /** added by the AI completion (verified against the code); evidence is set for AI columns */
  ai?: boolean; evidence?: Evidence
}
export interface DbTable {
  id: string; name: string; db: string; entity: string; sources: string[]; defined_in: string[]
  /** NoSQL entity kind; absent or 'table' for SQL tables */
  kind?: '' | 'table' | 'collection' | 'keyspace' | 'bucket' | 'index'
  readers: string[]; writers: string[]; columns: DbColumn[]; evidence: Evidence[]
  ai?: boolean
}
export interface DbRelation {
  id: string; from: string; from_column: string; to: string; to_column: string
  kind: 'fk' | 'orm' | 'inferred'; cardinality: 'N:1' | '1:1' | '1:N' | 'N:M'; confidence: 'alta' | 'media' | 'baja'; evidence: Evidence
  ai?: boolean
}
export interface DbQuery {
  id: string; repo: string; table_ids: string[]; access: 'read' | 'write'
  op: 'SELECT' | 'INSERT' | 'UPDATE' | 'DELETE' | 'MERGE' | 'ORM'; orm: string; sql: string; function: string; evidence: Evidence
  /** The SQL is handed to this wrapper (a data gateway client), not to a driver. */
  via?: string
  /** what the SQL does, read from the statement itself (no AI) */
  explain?: SqlExplanation
}
export interface SqlWarning { rule: string; severity: Severity; text: string }
export interface SqlExplanation {
  sentence: string; op: string; tables: string[]; params?: string[]
  complex: boolean; complex_why?: string[]; warnings?: SqlWarning[]
}
/** AI explanation of a complex statement, verified against its identifiers. */
export interface SqlExplainAI { summary: string; steps: string[]; dropped: number; provider: string; model: string; generated_at: string }
export interface SqlExplainStatus { id: string; complex: boolean; ai: SqlExplainAI | null }
export interface SensitivePoint { id: string; rule: string; severity: Severity; title: string; table_id?: string; column?: string; evidence: Evidence }
/** Redis key pattern («Claves de Redis»): literals kept, computed parts as *. */
export interface KeyPattern {
  id: string; pattern: string; structure: '' | 'string' | 'hash' | 'list' | 'set' | 'zset' | 'stream'; ttl: boolean
  commands: string[]; readers: string[]; writers: string[]; evidence: Evidence[]
}
export interface CoverageGap { repo: string; path: string; line: number; lines: number; signals: string[]; score: number }
export interface DataCoverage {
  data_files: number; covered_files: number; gap_files: number; gaps: CoverageGap[]
  query_only: string[]; unlinked_fks: string[]; needs_ai: boolean
}
export interface DataModelAI {
  provider: string; model: string; generated_at: string
  /** AI items / (tables + columns + relations), 0–100 */
  pct: number; tables: number; columns: number; relations: number; dropped: number; note: string
}
export interface DataModel {
  databases: DbInfo[]; tables: DbTable[]; relations: DbRelation[]; queries: DbQuery[]; sensitive: SensitivePoint[]
  key_patterns: KeyPattern[]
  coverage?: DataCoverage; ai?: DataModelAI
}

// Inspections (vistas «Seguridad» y «Calidad»): see docs/INSPECTIONS_CONTRACT.md.
export type InspectionKind = 'security' | 'quality'
export type Confidence = 'alta' | 'media' | 'baja'
export interface InspectionCategory { id: string; label: string; description: string }
export interface InspectionSummary {
  total: number; alto: number; medio: number; bajo: number
  by_category: { id: string; label: string; count: number }[]
  by_repo: { repo: string; count: number; alto: number }[]
  /** 0–100; null when there is no code to score */
  score: number | null
}
export interface InspectionFinding {
  id: string; rule: string; category: string; severity: Severity; confidence: Confidence
  title: string; description: string; fix_hint: string; repo: string; evidence: Evidence; related: Evidence[]
  /** security only */
  attack?: string; cwe?: string; owasp?: string
  function?: string
  /** public entry that reaches the finding, e.g. "GET /v1/search" */
  entry?: string
}
export interface SurfaceEntry { repo: string; trigger: string; auth?: string; evidence?: Evidence }
/** Where a secret was found. The value is never sent (nor shown). */
export interface SecretLocation { repo: string; kind: string; evidence: Evidence }
export interface AttackSurface { public_entries: SurfaceEntry[]; unauthenticated: SurfaceEntry[]; secrets: SecretLocation[] }
export interface Inspection {
  kind: InspectionKind; summary: InspectionSummary; categories: InspectionCategory[]
  findings: InspectionFinding[]; attack_surface: AttackSurface
}
export interface FixSuggestion {
  finding_id: string; summary: string; explanation: string
  /** unified diff; "" when not applicable */
  patch: string
  steps: string[]; tests: string[]; risks: string; citations: Ref[]
  verified: boolean; provider: string; model: string; cached: boolean
}

// «Resumen» (internal/analysis/summary + internal/ai/summary.go).
export interface SummaryFact { label: string; detail?: string; category?: string; evidence: Evidence }
export interface SummaryResource { name: string; count: number; methods: string[]; sample: string; ops?: boolean; evidence: Evidence }
export interface SummaryDep { kind: 'db' | 'cache' | 'search' | 'broker' | 'repo' | 'external'; name: string; target?: string; evidence: Evidence }
export interface SummaryTerm { term: string; sources: string[]; count: number; evidence: Evidence }
export interface SummaryReading { path: string; line?: number; why: string }
export interface SummarySentence { text: string; verified: boolean; citations: Citation[] }
export interface SummaryGlossaryItem { term: string; meaning: string; verified: boolean; citations: Citation[] }
export interface SummaryText {
  headline: SummarySentence; what_it_does: SummarySentence[]; how_it_works: SummarySentence[]; main_capabilities: SummarySentence[]
  tech: string; start_reading: SummaryReading[]; glossary: SummaryGlossaryItem[]
}
export interface SummaryCard {
  repo: string; full_name?: string; commit_sha: string
  kind: 'backend' | 'frontend' | 'library' | 'cli' | 'worker' | 'monorepo' | 'infra' | 'application'
  kind_label: string; kind_reason: string; kind_evidence?: Evidence
  languages: { name: string; lines: number; pct: number }[]; runtime?: string
  frameworks: SummaryFact[]; run: SummaryFact[]; entry_files: SummaryFact[]
  exposes: { http: number; grpc: number; consumers: number; crons: number; cli: number; resources: SummaryResource[]; services: SummaryFact[]; topics: SummaryFact[]; jobs: SummaryFact[]; commands: SummaryFact[] }
  depends_on: SummaryDep[]; vocabulary: SummaryTerm[]
  readme?: { path: string; title?: string; paragraph?: string; lines: number; useful: boolean; evidence: Evidence }
  license?: SummaryFact
  stats: { loc: number; files: number; test_files: number; has_tests: boolean; endpoints: number; tables: number; vendored_files?: number }
  start_reading: SummaryReading[]
  text: SummaryText
}
export interface SummaryAI extends SummaryText { provider: string; model: string; generated_at: string; verified_ratio: number; dropped_citations: number }
export type SummaryStatus = 'ready' | 'pending' | 'unavailable'
export interface RepoSummary { repo: string; card: SummaryCard; ai: SummaryAI | null; status: SummaryStatus; note?: string }

// «Personas» (internal/analysis/people, docs/PEOPLE_CONTRACT.md). Who to ask: never blame.
export interface PeopleWindow { commits: number; limit: number; since?: string; until?: string; shallow: boolean }
export interface PeopleCommit { sha: string; subject: string; author: string; date: string }
export interface PeopleExpert { id: string; share: number; last_touch?: string; lines?: number }
export interface PeoplePerson {
  id: string; name: string; login?: string; avatar_url?: string; commits: number; first_active: string; last_active: string
  areas: { path: string; share: number }[]; languages: string[]; recent: PeopleCommit[]; weekly: number[]; bot?: boolean
}
export interface PeopleArea { path: string; files: number; commits: number; last_touch?: string; experts: PeopleExpert[]; declared_owners: string[]; recent: PeopleCommit[]; pre_window: number }
export interface PeopleFile { path: string; blamed: boolean; commits: number; experts: PeopleExpert[]; declared_owners: string[]; last?: PeopleCommit; pre_window: number }
export interface PeopleNote { repo: string; path: string; line: number; area: string; kind: 'todo' | 'fixme' | 'hack' | 'note' | 'deprecated'; text: string; author?: string; age_days?: number; pre_window?: boolean }
export interface PeoplePR { number: number; title: string; author: string; merged_at: string; url: string; paths: string[] }
export interface PeopleRepo {
  repo: string; available: boolean; reason?: string; window: PeopleWindow
  activity_weekly: { week: string; commits: number; authors: number }[]; calendar: { date: string; commits: number }[]
  contributors: PeoplePerson[]; areas: PeopleArea[]; files: PeopleFile[]; notes: PeopleNote[]; prs?: PeoplePR[]
  blamed_files: number; budget_hit?: boolean
}
export interface PeopleResponse { analyzed: boolean; fictional: boolean; window: PeopleWindow; repos: PeopleRepo[]; max_files: number; github_prs: boolean }
export interface PersonLite { id: string; name: string; login?: string; avatar_url?: string }
export interface PeopleFileContext {
  repo: string; path: string; available: boolean; reason?: string; window: PeopleWindow
  experts: (PersonLite & { share: number; last_touch?: string; lines?: number })[]; declared_owners: string[]
  last?: PeopleCommit & { person?: PersonLite }; source?: 'file' | 'area'; area?: string; commits?: number; pre_window_share?: number
  // line endpoint
  line?: number; blamed?: boolean; pre_window?: boolean; commit?: PeopleCommit & { person?: PersonLite }
}

export type AIProviderName = 'openai' | 'agy' | 'lmstudio' | 'ollama' | 'codex' | 'anthropic'
export interface AISettings {
  order: AIProviderName[]
  agy_model: string; agy_effort: string; agy_timeout_sec: number
  lmstudio_url: string; lmstudio_model: string
  anthropic_model: string
  ollama_url: string; ollama_model: string
  openai_url: string; openai_model: string
  codex_model: string
}
export interface AISettingsResponse {
  can_edit: boolean
  source: 'env' | 'ui'
  updated_by?: string; updated_at?: string
  settings: AISettings
  anthropic_key: AIKeyInfo
  ollama_key: AIKeyInfo
  openai_key: AIKeyInfo
  agy_bridge: boolean
  providers: AIProviderName[]
  efforts: string[]
  status: AIStatus
}
export interface AIKeyInfo { set: boolean; source?: 'ui' | 'env' }
export interface AIDraft { settings: AISettings; anthropic_key?: string; clear_anthropic_key?: boolean; ollama_key?: string; clear_ollama_key?: boolean; openai_key?: string; clear_openai_key?: boolean }
export interface AIModel { id: string; label?: string; loaded?: boolean }
export interface AITestResult { ok: boolean; provider: string; model?: string; latency_ms?: number; stage?: 'check' | 'ping'; error?: string }

export type MentionKind = 'repo' | 'file' | 'endpoint' | 'table' | 'component' | 'machine'
/** A reference picked with «@»: its exact id travels with the question. */
export interface MentionRef { kind: MentionKind; id: string; label: string }
export interface MentionItem extends MentionRef { detail?: string; repo?: string }

// «Clases»: UML class diagram, built from the code (GET …/classes).
export type ClassKind = 'class' | 'interface' | 'struct' | 'enum' | 'record' | 'object' | 'type'
export type ClassRelKind = 'extends' | 'implements' | 'composition' | 'association' | 'embeds'
export interface ClassMember { name: string; type?: string; params?: string; vis?: '+' | '-' | '#' | '~'; static?: boolean; abstract?: boolean; line: number }
export interface ClassBox {
  id: string; name: string; kind: ClassKind; abstract?: boolean; repo: string; package: string; lang: string; evidence: Evidence
  fields: ClassMember[]; methods: ClassMember[]; values?: string[]; more_fields?: number; more_methods?: number; external?: string[]; fields_known: boolean
}
export interface ClassRelation { id: string; from: string; to: string; kind: ClassRelKind; label?: string; mult?: string; evidence: Evidence }
export interface ClassPackage { id: string; repo: string; dir: string; lang: string; classes: number; interfaces: number; relations: number }
export interface ClassView {
  packages: ClassPackage[]; index: { id: string; name: string; kind: ClassKind; package: string }[]
  package: string; focus?: string; classes: ClassBox[]; ghosts: ClassBox[]; relations: ClassRelation[]
  trimmed?: number; total: number; notes?: string[]; no_fields?: string[]
}

import type { Confidence, InspectionFinding, InspectionKind, Severity } from '../../api/types'

export interface KindText {
  title: string
  subtitle: string
  loading: string
  noun: string
  notExposed: string
  checks: string[]
}

export const KIND_TEXT: Record<InspectionKind, KindText> = {
  security: {
    title: 'Seguridad',
    subtitle: 'Análisis estático en seco: vulnerabilidades posibles, superficie de ataque y cómo corregirlas',
    loading: 'Inspeccionando la seguridad del código…',
    noun: 'de seguridad',
    notExposed: 'El servidor todavía no expone esta inspección de seguridad. Reanaliza cuando esté disponible.',
    checks: [
      'Inyección SQL y de comandos', 'SSRF (peticiones a URLs controladas por el usuario)', 'Path traversal', 'XSS',
      'Secretos en el código', 'Criptografía débil', 'TLS sin verificar', 'Deserialización insegura',
      'CORS permisivo', 'Modo debug activo', 'Rutas sin autenticación',
    ],
  },
  quality: {
    title: 'Calidad del código',
    subtitle: 'Bugs probables y code smells detectados sin ejecutar el código',
    loading: 'Inspeccionando la calidad del código…',
    noun: 'de calidad',
    notExposed: 'El servidor todavía no expone esta inspección de calidad. Reanaliza cuando esté disponible.',
    checks: [
      'Errores ignorados', 'Recursos sin cerrar', 'catch vacíos', 'Consultas N+1', 'Comparaciones peligrosas',
      'Funciones enormes', 'Anidamiento excesivo', 'Demasiados parámetros', 'Código duplicado', 'TODO / FIXME',
    ],
  },
}

export const SEV_ORDER: Severity[] = ['alto', 'medio', 'bajo']
export const SEV_LABEL: Record<Severity, string> = { alto: 'Alto', medio: 'Medio', bajo: 'Bajo' }
const SEV_RANK: Record<Severity, number> = { alto: 0, medio: 1, bajo: 2 }
const CONF_RANK: Record<Confidence, number> = { alta: 0, media: 1, baja: 2 }

/** alto → bajo, then confidence, then repo/path/line (stable order between renders). */
export function sortInspectionFindings(fs: InspectionFinding[]): InspectionFinding[] {
  return [...fs].sort((a, b) => SEV_RANK[a.severity] - SEV_RANK[b.severity]
    || (CONF_RANK[a.confidence] ?? 3) - (CONF_RANK[b.confidence] ?? 3)
    || a.repo.localeCompare(b.repo) || a.evidence.path.localeCompare(b.evidence.path) || (a.evidence.line ?? 0) - (b.evidence.line ?? 0))
}

/** Score tone, as the repo health: ≥80 ok, ≥50 attention, otherwise risk. */
export const scoreTone = (s: number) => (s >= 80 ? 'ok' : s >= 50 ? 'warn' : 'danger')

const NO_AUTH = new Set(['', 'none', 'ninguna', 'sin', 'sin autenticación', 'anonymous', 'public'])
const UNKNOWN_AUTH = new Set(['—', '-', 'sin determinar', 'unknown'])
export const isUnauthenticated = (auth?: string) => NO_AUTH.has((auth ?? '').trim().toLowerCase())
/** The analysis could not tell (e.g. gRPC without a visible interceptor): never shown as "—". */
export const isUnknownAuth = (auth?: string) => UNKNOWN_AUTH.has((auth ?? '').trim().toLowerCase())

export const fileRef = (f: InspectionFinding) => `${f.evidence.repo || f.repo}/${f.evidence.path}${f.evidence.line ? `:${f.evidence.line}` : ''}`

/** Question for the agent panel (?ask=). */
export function askQuestion(f: InspectionFinding, kind: InspectionKind): string {
  const what = kind === 'security' ? 'el posible problema de seguridad' : 'el posible problema de calidad'
  return `Explícame ${what} «${f.title}» en [${fileRef(f)}]: ¿es real, qué impacto tiene${f.entry ? ` (alcanzable desde ${f.entry})` : ''} y cómo lo corrijo?`
}

/** Matches the free-text filter against title, rule, file, function, entry and CWE. */
export function matchesText(f: InspectionFinding, needle: string): boolean {
  if (!needle) return true
  return [f.title, f.rule, f.repo, f.evidence.path, f.function, f.entry, f.cwe, f.owasp, f.description]
    .some((s) => s?.toLowerCase().includes(needle))
}

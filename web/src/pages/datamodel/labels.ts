// Spanish labels and small derivations for the «Datos» view.
import type { DataModel, DataModelAI, DbColumn, DbQuery, DbRelation, DbTable, SensitiveKind, SensitivePoint, Severity } from '../../api/types'

export const SOURCE_LABEL: Record<string, string> = {
  ddl: 'DDL', jpa: 'JPA', ef: 'EF Core', gorm: 'GORM', prisma: 'Prisma', sqlalchemy: 'SQLAlchemy',
  typeorm: 'TypeORM', via: 'Vía gateway', django: 'Django ORM', sql: 'Solo en consultas',
  mongodb: 'MongoDB', couchbase: 'Couchbase', dynamodb: 'DynamoDB', elasticsearch: 'Elasticsearch',
}
export const ORM_LABEL: Record<string, string> = {
  raw: 'SQL directo', jpa: 'JPA', ef: 'EF Core', gorm: 'GORM', prisma: 'Prisma', sqlalchemy: 'SQLAlchemy',
  typeorm: 'TypeORM', django: 'Django ORM', jdbc: 'JDBC', mongodb: 'MongoDB', couchbase: 'Couchbase',
}
export const ormLabel = (o?: string) => (o ? ORM_LABEL[o] ?? o : '—')

export const SENSITIVE: Record<Exclude<SensitiveKind, ''>, { label: string; long: string; color: string; bg: string }> = {
  pii: { label: 'PII', long: 'Dato personal (PII)', color: '#6E4BD8', bg: '#F3F0FD' },
  secret: { label: 'Secreto', long: 'Secreto', color: '#B42318', bg: '#FDECEA' },
  credential: { label: 'Credencial', long: 'Credencial', color: '#B42318', bg: '#FDECEA' },
  financial: { label: 'Financiero', long: 'Dato financiero', color: '#9A5B00', bg: '#FFF4E0' },
}
export const sensitiveOf = (c: DbColumn) => (c.sensitive ? SENSITIVE[c.sensitive] : undefined)

export const REL_KIND: Record<DbRelation['kind'], string> = { fk: 'FK explícita', orm: 'Relación ORM', inferred: 'Inferida por nombre' }
/** Edge look reused from the graph views: FK = solid grey, ORM = solid accent, inferred = dashed muted. */
export const REL_LOOK: Record<DbRelation['kind'], 'sync' | 'async' | 'dep'> = { fk: 'sync', orm: 'async', inferred: 'dep' }

export const RULE_LABEL: Record<string, string> = {
  'pii-column': 'Columna con datos personales', 'secret-column': 'Columna con secretos', 'sql-concat': 'SQL concatenado',
  'shared-write': 'Escritura compartida', 'unbounded-write': 'Escritura sin WHERE', 'select-star': 'SELECT *',
  'no-pk': 'Tabla sin clave primaria', 'plaintext-secret': 'Secreto en texto plano', 'redis-no-ttl': 'Clave de Redis sin TTL',
}

/** NoSQL entity kinds: short label and the noun used in headings. */
export const KIND_LABEL: Record<string, { tag: string; noun: string; selected: string }> = {
  collection: { tag: 'colección', noun: 'Colección', selected: 'Colección seleccionada' },
  bucket: { tag: 'bucket', noun: 'Bucket', selected: 'Bucket seleccionado' },
  keyspace: { tag: 'keyspace', noun: 'Keyspace', selected: 'Keyspace seleccionado' },
  index: { tag: 'índice', noun: 'Índice', selected: 'Índice seleccionado' },
}
export const kindOf = (t: DbTable) => (t.kind && t.kind !== 'table' ? KIND_LABEL[t.kind] : undefined)

export const STRUCTURE_LABEL: Record<string, string> = {
  string: 'string', hash: 'hash', list: 'lista', set: 'set', zset: 'sorted set', stream: 'stream', '': '—',
}

const SEV_RANK: Record<Severity, number> = { alto: 0, medio: 1, bajo: 2 }
export const sortSensitive = (s: SensitivePoint[]) => [...s].sort((a, b) => (SEV_RANK[a.severity] ?? 3) - (SEV_RANK[b.severity] ?? 3))

export const plural = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`

/** "N tablas · M relaciones · K consultas · S puntos sensibles · PostgreSQL, MySQL" */
export function subtitleOf(d: DataModel): string {
  const dbs = [...new Set(d.databases.map((x) => x.label).filter(Boolean))]
  return [
    plural(d.tables.length, 'tabla', 'tablas'), plural(d.relations.length, 'relación', 'relaciones'),
    plural(d.queries.length, 'consulta', 'consultas'), plural(d.sensitive.length, 'punto sensible', 'puntos sensibles'),
    dbs.length ? dbs.join(', ') : undefined,
  ].filter(Boolean).join(' · ')
}

/** Default selection: the table with most sensitive points, then most queries. */
export function defaultTable(d: DataModel): string | undefined {
  const score = (t: DbTable) => d.sensitive.filter((s) => s.table_id === t.id).length * 1000 + d.queries.filter((q) => q.table_ids.includes(t.id)).length
  return [...d.tables].sort((a, b) => score(b) - score(a))[0]?.id
}

const VERB: Record<DbQuery['op'], string> = { SELECT: 'Lee', INSERT: 'Inserta filas en', UPDATE: 'Actualiza', DELETE: 'Borra filas de', MERGE: 'Inserta o actualiza (MERGE)', ORM: '' }

const esJoin = (xs: string[]) => (xs.length <= 1 ? xs.join('') : `${xs.slice(0, -1).join(', ')} y ${xs[xs.length - 1]}`)

/** One short sentence, only from what the analysis states: "Inserta filas en invoices desde InvoiceService.create (JPA)." */
export function explainQuery(q: DbQuery, name: (id: string) => string): string {
  const tables = esJoin(q.table_ids.map(name))
  if (!tables) return ''
  const verb = q.op === 'ORM' ? (q.access === 'write' ? 'Escribe en' : 'Lee') : VERB[q.op] ?? (q.access === 'write' ? 'Escribe en' : 'Lee')
  if (q.via) return `${verb} ${tables}${q.function ? ` desde ${q.function}` : ''}, vía ${q.via}: la consulta se ejecuta en otro servicio.`
  const how = q.orm && q.orm !== 'raw' ? ` (${ormLabel(q.orm)})` : q.orm === 'raw' ? ' (SQL directo)' : ''
  return `${verb} ${tables}${q.function ? ` desde ${q.function}` : ''}${how}.`
}

export const opText = (q: DbQuery) => (q.op === 'ORM' ? (q.access === 'write' ? 'ORM · escribe' : 'ORM · lee') : q.op)
export const accessLabel = (q: DbQuery) => (q.access === 'write' ? 'Escritura' : 'Lectura')

/** Color of AI items (dashed borders and edges, «IA» tags). */
export const AI_COLOR = '#7C3AED'

/** "Completado en un 35 % con IA · agy" or "Generado en un 100 % con IA · agy". */
export function aiPillText(ai: DataModelAI): string {
  const base = ai.pct >= 100 ? 'Generado en un 100 % con IA' : `Completado en un ${ai.pct} % con IA`
  return ai.provider ? `${base} · ${ai.provider}` : base
}

export function aiPillTitle(ai: DataModelAI): string {
  const parts = [
    `La IA agregó ${plural(ai.tables, 'tabla', 'tablas')}, ${plural(ai.columns, 'columna', 'columnas')} y ${plural(ai.relations, 'relación', 'relaciones')}.`,
    'Cada elemento se verificó contra el código guardado del análisis (archivo y línea).',
    ai.dropped ? `${plural(ai.dropped, 'propuesta sin evidencia se descartó', 'propuestas sin evidencia se descartaron')}.` : 'No se descartó ninguna propuesta.',
  ]
  return parts.join(' ')
}

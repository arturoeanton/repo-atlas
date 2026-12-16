import { SqlBlock, SqlExplain } from '../../components/SqlExplain'
import { useMemo, useState } from 'react'
import type { DataModel, DbQuery, DbTable } from '../../api/types'
import { CodeRef } from '../../components/FileViewer'
import { SeverityBadge } from '../../components/graph/parts'
import { Pill, Section } from '../theory/ui'
import { accessLabel, explainQuery, opText, ormLabel, RULE_LABEL, sortSensitive, STRUCTURE_LABEL } from './labels'

const OpBadge = ({ q }: { q: DbQuery }) => <Pill tone={q.access === 'write' ? 'warn' : 'blue'} title={accessLabel(q)}>{opText(q)}</Pill>

/** SQL in a mono block, collapsed to a few lines when long. */

/** "Consultas y mapeos" of the selected table, grouped by repo. */
export function TableQueries({ d, table }: { d: DataModel; table: DbTable }) {
  const name = (id: string) => d.tables.find((t) => t.id === id)?.name ?? id
  const qs = d.queries.filter((q) => q.table_ids.includes(table.id))
  const repos = [...new Set(qs.map((q) => q.repo))].sort()
  const writes = qs.filter((q) => q.access === 'write').length
  return (
    <Section title={<>Consultas y mapeos · <span className="mono">{table.name}</span></>} aside={`${qs.length} ${qs.length === 1 ? 'consulta' : 'consultas'} · ${writes} de escritura`} labelledBy="er-queries">
      {!qs.length && <p className="ra-note">No se encontraron consultas ni mapeos ORM que toquen esta tabla.</p>}
      {repos.map((repo) => (
        <div key={repo} className="er-qgroup">
          <p className="ra-overline" style={{ margin: 0 }}>{repo}</p>
          <ul className="er-qlist">
            {qs.filter((q) => q.repo === repo).map((q) => {
              const why = explainQuery(q, name)
              return (
                <li key={q.id}>
                  <div className="er-qhead">
                    <OpBadge q={q} />
                    <span className="chip">{ormLabel(q.orm)}</span>
                    <span className="mono er-fn">{q.function || '—'}</span>
                    {q.evidence?.path && <span className="er-qref"><CodeRef repo={q.evidence.repo || q.repo} path={q.evidence.path} line={q.evidence.line} /></span>}
                  </div>
                  {q.explain ? <SqlExplain q={q} /> : why && <p className="er-why">{why}</p>}
                  {q.sql ? <SqlBlock sql={q.sql} /> : q.evidence?.snippet ? <pre className="er-sql">{q.evidence.snippet}</pre> : null}
                </li>
              )
            })}
          </ul>
        </div>
      ))}
    </Section>
  )
}

/** Workspace-wide sensitive points, alto → bajo. */
export function SensitiveSection({ d, onSelect }: { d: DataModel; onSelect: (id: string) => void }) {
  const items = sortSensitive(d.sensitive)
  const name = (id: string) => d.tables.find((t) => t.id === id)?.name ?? id
  return (
    <Section title="Puntos sensibles" aside={items.length ? `${items.length} · ordenados por severidad` : undefined} labelledBy="er-sensitive">
      {items.length ? (
        <ul className="er-sens-list">
          {items.map((s) => (
            <li key={s.id}>
              <SeverityBadge severity={s.severity} />
              <div className="er-sens-body">
                <span className="er-sens-title">{s.title}</span>
                <span className="er-sens-meta">
                  {s.table_id && (
                    <button type="button" className="er-col-chip mono" onClick={() => onSelect(s.table_id!)} title={`Ver tabla ${name(s.table_id)}${s.column ? `, columna ${s.column}` : ''}`}>
                      {name(s.table_id)}{s.column ? `.${s.column}` : ''}
                    </button>
                  )}
                  <span className="muted">{RULE_LABEL[s.rule] ?? s.rule}</span>
                  {s.evidence?.path && <CodeRef repo={s.evidence.repo} path={s.evidence.path} line={s.evidence.line} />}
                </span>
              </div>
            </li>
          ))}
        </ul>
      ) : <p className="ra-note">No se detectaron puntos sensibles en el código analizado.</p>}
    </Section>
  )
}

/** Every query in the workspace, filterable by repo, access and table. */
export function AllQueriesSection({ d, onSelect }: { d: DataModel; onSelect: (id: string) => void }) {
  const [repo, setRepo] = useState('')
  const [access, setAccess] = useState<'' | 'read' | 'write'>('')
  const [text, setText] = useState('')
  const name = (id: string) => d.tables.find((t) => t.id === id)?.name ?? id
  const repos = useMemo(() => [...new Set(d.queries.map((q) => q.repo))].sort(), [d])
  const needle = text.trim().toLowerCase()
  const rows = d.queries.filter((q) => (!repo || q.repo === repo) && (!access || q.access === access)
    && (!needle || q.table_ids.some((id) => name(id).toLowerCase().includes(needle))))
  return (
    <Section title="Todas las consultas" aside={`${rows.length} de ${d.queries.length}`} labelledBy="er-all-queries">
      <div className="er-filters">
        <label className="ra-select">
          Repo
          <select value={repo} onChange={(e) => setRepo(e.target.value)} aria-label="Filtrar por repo">
            <option value="">Todos</option>
            {repos.map((r) => <option key={r} value={r}>{r}</option>)}
          </select>
        </label>
        <div className="ra-seg" role="group" aria-label="Filtrar por tipo de acceso">
          {([['', 'Todas'], ['read', 'Lectura'], ['write', 'Escritura']] as const).map(([v, l]) => (
            <button key={v} type="button" aria-pressed={access === v} onClick={() => setAccess(v)}>{l}</button>
          ))}
        </div>
        <input className="ra-input er-search" type="search" placeholder="Filtrar por tabla" aria-label="Filtrar por tabla" value={text} onChange={(e) => setText(e.target.value)} />
      </div>
      {d.queries.length ? (
        <div className="er-scroll er-scroll-tall">
          <table className="ra-t er-qt">
            <thead><tr><th scope="col">Op</th><th scope="col">Tablas</th><th scope="col">Repo</th><th scope="col">Función</th><th scope="col">ORM</th><th scope="col">Evidencia</th></tr></thead>
            <tbody>
              {rows.map((q) => (
                <tr key={q.id}>
                  <td><OpBadge q={q} /></td>
                  <td>
                    <span className="er-tables">
                      {q.table_ids.length ? q.table_ids.map((id) => <button key={id} type="button" className="er-col-chip mono" onClick={() => onSelect(id)}>{name(id)}</button>) : '—'}
                    </span>
                  </td>
                  <td className="mono er-small">{q.repo}</td>
                  <td className="mono er-small">{q.function || '—'}</td>
                  <td className="er-small">{ormLabel(q.orm)}</td>
                  <td>{q.evidence?.path ? <CodeRef repo={q.evidence.repo || q.repo} path={q.evidence.path} line={q.evidence.line} /> : '—'}</td>
                </tr>
              ))}
              {!rows.length && <tr><td colSpan={6} className="na">Ninguna consulta coincide con los filtros.</td></tr>}
            </tbody>
          </table>
        </div>
      ) : <p className="ra-note">No se encontraron consultas en el código analizado.</p>}
    </Section>
  )
}

/** «Claves de Redis»: key patterns with structure, TTL, readers/writers and evidence. */
export function KeyPatternsSection({ d }: { d: DataModel }) {
  const ks = d.key_patterns
  if (!ks.length) return null
  const noTTL = ks.filter((k) => !k.ttl).length
  return (
    <Section title="Claves de Redis" aside={`${ks.length} ${ks.length === 1 ? 'patrón' : 'patrones'} · ${noTTL} sin TTL`} labelledBy="er-keys">
      <p className="ra-note" style={{ margin: 0 }}>Patrones armados con los literales de cada clave; lo que se calcula en tiempo de ejecución se muestra como <code>*</code>.</p>
      <div className="er-scroll">
        <table className="er-t er-qt">
          <thead><tr><th scope="col">Patrón</th><th scope="col">Estructura</th><th scope="col">TTL</th><th scope="col">Comandos</th><th scope="col">Leen</th><th scope="col">Escriben</th><th scope="col">Evidencia</th></tr></thead>
          <tbody>
            {ks.map((k) => (
              <tr key={k.id}>
                <th scope="row" className="mono">{k.pattern}</th>
                <td>{STRUCTURE_LABEL[k.structure] ?? k.structure}</td>
                <td>{k.ttl ? 'Sí' : <Pill tone="warn" title="No se vio una expiración para estas claves">No</Pill>}</td>
                <td className="mono er-small">{k.commands.join(', ') || '—'}</td>
                <td className="er-small">{k.readers.join(', ') || '—'}</td>
                <td className="er-small">{k.writers.join(', ') || '—'}</td>
                <td>{k.evidence[0]?.path ? <CodeRef repo={k.evidence[0].repo} path={k.evidence[0].path} line={k.evidence[0].line} /> : '—'}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </Section>
  )
}

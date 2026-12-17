import type { DataModel, DbTable } from '../../api/types'
import { CodeRef } from '../../components/FileViewer'
import { EvidenceList, Field } from '../../components/graph/parts'
import { kindOf, REL_KIND, sensitiveOf, SOURCE_LABEL } from './labels'

// An empty list says so: the element itself is never «empty» for Field.
const RepoChips = ({ repos, none = '—' }: { repos: string[]; none?: string }) => (repos.length ? <span className="gv-chips">{repos.map((r) => <code key={r}>{r}</code>)}</span> : <span className="muted">{none}</span>)

/** Detail of the selected table: origin, readers/writers, columns, relations and evidence. */
export function TableInspector({ d, table, onSelect }: { d: DataModel; table: DbTable; onSelect: (id: string) => void }) {
  const name = (id: string) => d.tables.find((t) => t.id === id)?.name ?? id
  const db = d.databases.find((x) => x.id === table.db)
  const rels = d.relations.filter((r) => r.from === table.id || r.to === table.id)
  const hasAI = !!table.ai || table.columns.some((c) => c.ai)
  return (
    <aside className="gv-aside er-aside" id="er-inspector" aria-label={`Detalle de la tabla ${table.name}`}>
      <div className="gv-aside-body">
        <div className="gv-wide" style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
          <p className="gv-eyebrow">{kindOf(table)?.selected ?? 'Tabla seleccionada'}</p>
          <h2 className="gv-title mono">{table.name}</h2>
          <span style={{ fontSize: 13 }}>{[table.entity ? `Entidad ${table.entity}` : 'Sin entidad ORM', db?.label].filter(Boolean).join(' · ')}</span>
        </div>
        <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
          <Field label="Origen">{table.sources.length || table.ai ? (
            <span className="gv-chips">
              {table.sources.map((s) => <span key={s} className="chip">{SOURCE_LABEL[s] ?? s}</span>)}
              {table.ai && <span className="er-ai" title="Tabla agregada por la IA (verificada contra el código)">IA</span>}
            </span>
          ) : undefined}</Field>
          <Field label="Definida en"><RepoChips repos={table.defined_in} /></Field>
        </div>
        <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
          <Field label="Leen"><RepoChips repos={table.readers} none="Ningún repo analizado" /></Field>
          <Field label="Escriben"><RepoChips repos={table.writers} none="Ningún repo analizado" /></Field>
        </div>
        <div className="gv-sep" />
        <div className="gv-wide" style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
          <p className="gv-eyebrow">Columnas ({table.columns.length})</p>
          {table.columns.length ? (
            <div className="er-scroll">
              <table className="er-t">
                <thead><tr><th scope="col">Columna</th><th scope="col">Tipo</th><th scope="col">Clave</th><th scope="col">Nulo</th><th scope="col">Sensible</th>{hasAI && <th scope="col">Origen</th>}</tr></thead>
                <tbody>
                  {table.columns.map((c) => {
                    const s = sensitiveOf(c)
                    return (
                      <tr key={c.name}>
                        <th scope="row" className="mono">{c.name}</th>
                        <td className="mono muted">{c.type || '—'}</td>
                        <td>
                          {c.pk && <span className="er-key is-pk">PK</span>}
                          {c.fk && (
                            <button type="button" className="er-fk-link" onClick={() => onSelect(c.fk!.table)} aria-label={`FK a ${name(c.fk.table)}.${c.fk.column}, seleccionar tabla`}>
                              FK→{name(c.fk.table)}.{c.fk.column}
                            </button>
                          )}
                          {!c.pk && !c.fk && (c.unique ? 'Única' : '—')}
                        </td>
                        <td>{c.nullable ? 'Sí' : 'No'}</td>
                        <td>{s ? <span className="er-sens" style={{ color: s.color, background: s.bg }}><i aria-hidden="true" style={{ background: s.color }} />{s.label}</span> : '—'}</td>
                        {hasAI && (
                          <td>
                            {c.ai || table.ai ? (
                              <span style={{ display: 'inline-flex', gap: 6, alignItems: 'center' }}>
                                <span className="er-ai" title="Agregada por la IA (verificada contra el código)">IA</span>
                                {c.evidence?.path && <CodeRef repo={c.evidence.repo} path={c.evidence.path} line={c.evidence.line} />}
                              </span>
                            ) : 'Código'}
                          </td>
                        )}
                      </tr>
                    )
                  })}
                </tbody>
              </table>
            </div>
          ) : <span className="muted" style={{ fontSize: 13 }}>{kindOf(table) ? 'Campos no declarados: documentos sin esquema en el código (solo se ven las operaciones).' : 'Columnas no declaradas: la tabla solo aparece en consultas.'}</span>}
        </div>
        <div className="gv-sep" />
        <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
          <p className="gv-eyebrow">Relaciones ({rels.length})</p>
          {rels.length ? (
            <ul className="er-rels">
              {rels.map((r) => {
                const other = r.from === table.id ? r.to : r.from
                return (
                  <li key={r.id}>
                    <span className="mono">{name(r.from)}.{r.from_column} → {name(r.to)}.{r.to_column}</span>
                    <span className="muted">{REL_KIND[r.kind]} · {r.cardinality} · confianza {r.confidence}{r.ai && <> · <span className="er-ai" title="Relación agregada por la IA (verificada contra el código)">IA</span></>}</span>
                    <span style={{ display: 'flex', gap: 12, flexWrap: 'wrap' }}>
                      {other !== table.id && <button type="button" className="gv-link-btn" onClick={() => onSelect(other)}>Ver {name(other)}</button>}
                      {r.evidence?.path && <CodeRef repo={r.evidence.repo} path={r.evidence.path} line={r.evidence.line} />}
                    </span>
                  </li>
                )
              })}
            </ul>
          ) : <span className="muted" style={{ fontSize: 13 }}>Sin relaciones detectadas.</span>}
        </div>
        <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
          <p className="gv-eyebrow">Evidencia</p>
          <EvidenceList items={table.evidence} />
        </div>
      </div>
    </aside>
  )
}

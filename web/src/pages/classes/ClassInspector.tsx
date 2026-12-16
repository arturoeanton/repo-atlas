import type { ClassBox, ClassMember, ClassRelation, ClassView } from '../../api/types'
import { CodeRef } from '../../components/FileViewer'
import { Field } from '../../components/graph/parts'
import { KIND_NOUN, pkgLabel, VIS_LABEL } from './labels'

interface Group { label: string; items: { id: string; extra?: string; ev: ClassRelation['evidence'] }[] }

/** Relations of the selected type, grouped the way a reader asks about them. */
function groups(v: ClassView, c: ClassBox): Group[] {
  const out = (k: ClassRelation['kind'][], from: boolean) => v.relations
    .filter((r) => k.includes(r.kind) && (from ? r.from === c.id : r.to === c.id))
    .map((r) => ({ id: from ? r.to : r.from, extra: [r.label, r.mult].filter(Boolean).join(' '), ev: r.evidence }))
  return [
    { label: 'Hereda de', items: out(['extends'], true) },
    { label: 'Implementa', items: out(['implements'], true) },
    { label: c.kind === 'interface' ? 'Implementada por' : 'Subtipos', items: [...out(['implements'], false), ...out(['extends'], false)] },
    { label: 'Contiene', items: out(['composition', 'embeds'], true) },
    { label: 'Referencia a', items: out(['association'], true) },
    { label: 'Usada por', items: [...out(['composition', 'embeds', 'association'], false)] },
  ].filter((g) => g.items.length > 0)
}

function Members({ title, ms, more, c, method }: { title: string; ms: ClassMember[]; more?: number; c: ClassBox; method: boolean }) {
  return (
    <div className="gv-wide uml-members">
      <p className="gv-eyebrow">{title} ({ms.length + (more ?? 0)})</p>
      <ul>
        {ms.map((m) => (
          <li key={`${m.name}${m.line}`}>
            <span className="uml-vis-word">{m.vis ? VIS_LABEL[m.vis] : ''}</span>
            <code className={m.static ? 'is-static' : undefined}>{m.name}{method ? `(${m.params ?? ''})` : ''}{m.type ? `: ${m.type}` : ''}</code>
            <CodeRef repo={c.repo} path={c.evidence.path} line={m.line} label={`:${m.line}`} />
          </li>
        ))}
        {(more ?? 0) > 0 && <li className="muted">y {more} más</li>}
      </ul>
    </div>
  )
}

/** Detail of the selected type: where it is, its supertypes, who uses it and its members. */
export function ClassInspector({ v, c, onSelect }: { v: ClassView; c: ClassBox; onSelect: (id: string) => void }) {
  const byId = new Map([...v.classes, ...v.ghosts].map((x) => [x.id, x]))
  const gs = groups(v, c)
  const ghost = v.ghosts.some((g) => g.id === c.id)
  return (
    <aside className="gv-aside uml-aside" id="uml-inspector" aria-label={`Detalle de ${c.name}`}>
      <div className="gv-aside-body">
        <div className="gv-wide" style={{ display: 'flex', flexDirection: 'column', gap: 6 }}>
          <p className="gv-eyebrow">{KIND_NOUN[c.kind]}{c.abstract ? ' abstracta' : ''} · {c.lang}</p>
          <h2 className="gv-title mono">{c.name}</h2>
          <span style={{ fontSize: 13 }}><code>{c.repo}</code> · {pkgLabel(c.package)}</span>
          <span style={{ fontSize: 13 }}>Declarada en <CodeRef repo={c.repo} path={c.evidence.path} line={c.evidence.line} /></span>
        </div>
        {c.external && c.external.length > 0 && (
          <Field label="Supertipos externos">
            <span className="gv-chips">{c.external.map((x) => <code key={x}>{x}</code>)}</span>
          </Field>
        )}
        {gs.map((g) => (
          <div key={g.label} className="uml-rel-group">
            <p className="gv-eyebrow">{g.label}</p>
            <ul>
              {g.items.map((it, i) => {
                const t = byId.get(it.id)
                return (
                  <li key={`${it.id}${i}`}>
                    <button type="button" className="gv-link-btn mono" onClick={() => onSelect(it.id)}>{t?.name ?? it.id}</button>
                    {it.extra && <span className="muted mono"> {it.extra}</span>}
                    {t && t.package !== c.package && <span className="muted"> · {pkgLabel(t.package)}</span>}
                    {' '}<CodeRef repo={it.ev.repo} path={it.ev.path} line={it.ev.line} />
                  </li>
                )
              })}
            </ul>
          </div>
        ))}
        {ghost ? (
          <p className="gv-wide muted" style={{ margin: 0, fontSize: 13 }}>Pertenece a otro paquete: elígela para ver sus atributos y métodos.</p>
        ) : (
          <>
            <div className="gv-sep" />
            {c.kind === 'enum' && (
              <div className="gv-wide">
                <p className="gv-eyebrow">Valores ({c.values?.length ?? 0})</p>
                <span className="gv-chips">{(c.values ?? []).map((x) => <code key={x}>{x}</code>)}</span>
              </div>
            )}
            {c.kind !== 'enum' && (c.fields.length > 0 || !c.fields_known) && (
              c.fields_known ? <Members title="Atributos" ms={c.fields} more={c.more_fields} c={c} method={false} />
                : <p className="gv-wide muted" style={{ margin: 0, fontSize: 13 }}>Los atributos de {c.lang} no se extraen todavía: se muestran métodos y relaciones.</p>
            )}
            {c.methods.length > 0 && <Members title="Métodos" ms={c.methods} more={c.more_methods} c={c} method />}
          </>
        )}
      </div>
    </aside>
  )
}

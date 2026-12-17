import type { GraphStore } from '../../api/types'

const list = (xs?: string[]) => (xs?.length ? xs.slice(0, 6).join(', ') + (xs.length > 6 ? ` y ${xs.length - 6} más` : '') : '')

/** «Datos» view: one row per data store, with the services that use it and what each reads and writes. */
export function StoresPanel({ stores, onSelect }: { stores: GraphStore[]; onSelect: (id: string) => void }) {
  if (!stores.length) return null
  return (
    <div className="gv-stores" aria-label="Almacenes de datos">
      <table>
        <thead><tr><th scope="col">Almacén</th><th scope="col">Servicio</th><th scope="col">Acceso</th><th scope="col">Tablas o colecciones</th></tr></thead>
        <tbody>
          {stores.flatMap((s) => s.users.map((u, i) => (
            <tr key={s.id + u.repo}>
              {i === 0 && (
                <th scope="row" rowSpan={s.users.length}>
                  <button type="button" className="gv-store-link" onClick={() => onSelect(s.id)}>{s.name ? `«${s.name}»` : s.label}</button>
                  <span className="muted">{s.name ? s.label : 'sin nombre en el código'}{s.shared ? ' · compartida' : ''}</span>
                </th>
              )}
              <td>{u.repo}</td>
              <td>{u.access}</td>
              <td className="muted">
                {[u.writes?.length ? `escribe ${list(u.writes)}` : '', u.reads?.length ? `lee ${list(u.reads)}` : ''].filter(Boolean).join(' · ') || '—'}
              </td>
            </tr>
          )))}
        </tbody>
      </table>
    </div>
  )
}

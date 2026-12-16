import type { AttackSurface, Inspection, Severity, SurfaceEntry } from '../../api/types'
import { CodeRef } from '../../components/FileViewer'
import { Pill, Section } from '../theory/ui'
import { isUnauthenticated, isUnknownAuth, scoreTone, SEV_LABEL, SEV_ORDER } from './labels'

export interface Filters { severity: '' | Severity; category: string; repo: string; text: string }

/** Score card + Alto/Medio/Bajo counts (clickable: filter the list). */
export function SummaryCards({ insp, filters, onFilter }: { insp: Inspection; filters: Filters; onFilter: (f: Partial<Filters>) => void }) {
  const s = insp.summary
  const tone = s.score === null ? 'na' : scoreTone(s.score)
  return (
    <ul className="in-cards" aria-label="Resumen">
      <li className="in-card in-score" aria-label="Puntuación">
        <span className="in-card-label">Puntuación</span>
        <span className={`in-card-value in-tone-${tone}`}>
          {s.score === null ? '—' : s.score}
          {s.score !== null && <span className="in-card-of">/100</span>}
        </span>
        <span className="in-card-note">{s.score === null ? 'sin código que puntuar' : `${s.total} ${s.total === 1 ? 'hallazgo' : 'hallazgos'} en total`}</span>
      </li>
      {SEV_ORDER.map((sev) => (
        <li key={sev} className="in-card-li">
          <button
            type="button" className={`in-card in-sev-card in-sev-${sev}`} aria-pressed={filters.severity === sev}
            onClick={() => onFilter({ severity: filters.severity === sev ? '' : sev })}
          >
            <span className="in-card-label"><span className={`in-dot in-dot-${sev}`} aria-hidden="true" />{SEV_LABEL[sev]}<span className="sr-only">:</span></span>{' '}
            <span className="in-card-value">{s[sev]}<span className="sr-only">.</span></span>{' '}
            <span className="in-card-note">{filters.severity === sev ? 'filtrando · pulsa para quitar' : 'pulsa para filtrar'}</span>
          </button>
        </li>
      ))}
    </ul>
  )
}

/** Findings by category as bars; a click filters the list by that category. */
export function CategoryBars({ insp, active, onPick }: { insp: Inspection; active: string; onPick: (id: string) => void }) {
  const rows = [...insp.summary.by_category].sort((a, b) => b.count - a.count)
  const max = Math.max(1, ...rows.map((r) => r.count))
  const desc = (id: string) => insp.categories.find((c) => c.id === id)?.description
  return (
    <Section title="Por categoría" aside={active ? 'filtrando la lista' : 'pulsa para filtrar'} labelledBy="in-by-cat" style={{ flex: '999 1 480px' }}>
      {rows.length ? (
        <ul className="in-bars">
          {rows.map((r) => (
            <li key={r.id}>
              <button type="button" className="in-bar-btn" aria-pressed={active === r.id} title={desc(r.id) || undefined} onClick={() => onPick(active === r.id ? '' : r.id)}>
                <span className="in-bar-head"><span>{r.label || r.id}</span><b>{r.count}</b></span>
                <span className="in-bar-track" aria-hidden="true"><span style={{ width: `${Math.round((r.count / max) * 100)}%` }} /></span>
              </button>
            </li>
          ))}
        </ul>
      ) : <p className="ra-note">—</p>}
    </Section>
  )
}

export function RepoTable({ insp, active, onPick }: { insp: Inspection; active: string; onPick: (repo: string) => void }) {
  const rows = [...insp.summary.by_repo].sort((a, b) => b.alto - a.alto || b.count - a.count)
  return (
    <Section title="Por repositorio" labelledBy="in-by-repo" style={{ flex: '1 1 360px' }}>
      {rows.length ? (
        <table className="ra-t in-rt">
          <thead><tr><th scope="col">Repo</th><th scope="col" className="r">Hallazgos</th><th scope="col" className="r">Altos</th></tr></thead>
          <tbody>
            {rows.map((r) => (
              <tr key={r.repo}>
                <th scope="row">
                  <button type="button" className="in-link mono" aria-pressed={active === r.repo} onClick={() => onPick(active === r.repo ? '' : r.repo)} title="Filtrar la lista por este repo">{r.repo}</button>
                </th>
                <td className="r">{r.count}</td>
                <td className={`r ${r.alto ? 'bad' : 'na'}`}>{r.alto}</td>
              </tr>
            ))}
          </tbody>
        </table>
      ) : <p className="ra-note">—</p>}
    </Section>
  )
}

function AuthChip({ auth }: { auth?: string }) {
  if (isUnauthenticated(auth)) return <Pill tone="danger">sin autenticación</Pill>
  if (isUnknownAuth(auth)) return <Pill tone="neutral">sin determinar</Pill>
  return <Pill tone="ok">{auth}</Pill>
}

function EntryRow({ e, showAuth }: { e: SurfaceEntry; showAuth: boolean }) {
  return (
    <li className="in-surf-row">
      <span className="mono in-trigger">{e.trigger || '—'}</span>
      {showAuth ? <AuthChip auth={e.auth} /> : <Pill tone="danger">sin autenticación</Pill>}
      <span className="in-surf-repo">{e.repo}</span>
      {e.evidence?.path ? <span className="ra-path-muted in-surf-ref"><CodeRef repo={e.evidence.repo || e.repo} path={e.evidence.path} line={e.evidence.line} /></span> : null}
    </li>
  )
}

/** Public entries, unauthenticated routes and where secrets live (never their value). */
export function AttackSurfaceSection({ s }: { s: AttackSurface }) {
  const total = s.public_entries.length + s.unauthenticated.length + s.secrets.length
  return (
    <Section
      title="Superficie de ataque" labelledBy="in-surface"
      aside={`${s.public_entries.length} ${s.public_entries.length === 1 ? 'entrada pública' : 'entradas públicas'} · ${s.unauthenticated.length} sin autenticación · ${s.secrets.length} ${s.secrets.length === 1 ? 'secreto' : 'secretos'}`}
    >
      {!total && <p className="ra-note">No se detectaron entradas públicas, rutas sin autenticación ni secretos en el código analizado.</p>}
      {total > 0 && (
        <div className="in-surface">
          <div className="in-surf-col">
            <h3 className="ra-overline">Entradas públicas</h3>
            {s.public_entries.length
              ? <ul className="in-surf-list">{s.public_entries.map((e, i) => <EntryRow key={`${e.repo}:${e.trigger}:${i}`} e={e} showAuth />)}</ul>
              : <p className="ra-note">—</p>}
          </div>
          <div className="in-surf-col">
            <h3 className="ra-overline">Sin autenticación</h3>
            {s.unauthenticated.length
              ? <ul className="in-surf-list">{s.unauthenticated.map((e, i) => <EntryRow key={`${e.repo}:${e.trigger}:${i}`} e={e} showAuth={false} />)}</ul>
              : <p className="ra-note">Ninguna ruta detectada sin autenticación.</p>}
            <h3 className="ra-overline" style={{ marginTop: 8 }}>Secretos en el código</h3>
            {s.secrets.length ? (
              <>
                <ul className="in-surf-list">
                  {s.secrets.map((x, i) => (
                    <li key={`${x.repo}:${x.evidence.path}:${x.evidence.line}:${i}`} className="in-surf-row">
                      <span className="chip mono">{x.kind || '—'}</span>
                      <span className="in-surf-repo">{x.repo}</span>
                      {x.evidence.path ? <span className="ra-path-muted in-surf-ref"><CodeRef repo={x.evidence.repo || x.repo} path={x.evidence.path} line={x.evidence.line} /></span> : null}
                    </li>
                  ))}
                </ul>
                <p className="ra-note">Solo se muestra dónde está cada secreto, nunca su valor. Rótalo y muévelo a un gestor de secretos.</p>
              </>
            ) : <p className="ra-note">No se detectaron secretos.</p>}
          </div>
        </div>
      )}
    </Section>
  )
}

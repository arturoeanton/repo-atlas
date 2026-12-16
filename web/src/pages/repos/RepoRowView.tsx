import { Link } from 'react-router-dom'
import type { RepoRow } from '../../api/types'
import { Icon } from '../../components/Icon'
import { ago, langColor } from '../../lib'

/** Health badge thresholds (match the mock's samples): ≥85 green, ≥70 amber, below red. */
export function healthTone(h: number): 'good' | 'fair' | 'poor' {
  return h >= 85 ? 'good' : h >= 70 ? 'fair' : 'poor'
}

const RUNTIME_LANG: Record<string, string[]> = { '.NET': ['C#', 'F#', 'VB.NET'], Node: ['TypeScript', 'JavaScript'] }

/** Attaches the runtime to the language it belongs to: "Java" + "Java 21" → "Java 21"; "C#" + ".NET 8" → "C# · .NET 8". */
export function langLabels(langs: string[], runtime?: string): string[] {
  if (!runtime) return langs
  const head = runtime.split(' ')[0]!
  let used = false
  return langs.map((l) => {
    if (used) return l
    if (head.toLowerCase() === l.toLowerCase()) { used = true; return runtime }
    if (RUNTIME_LANG[head]?.includes(l)) { used = true; return `${l} · ${runtime}` }
    return l
  })
}

export function mapLink(r: RepoRow): string | null {
  if (!r.workspace) return null
  const ws = encodeURIComponent(r.workspace)
  return r.kind === 'monorepo' ? `/r/${encodeURIComponent(r.name)}/packages?ws=${ws}` : `/w/${ws}/topology`
}

export function RepoRowView({ repo: r, checked, onToggle, onAnalyze, busy }: {
  repo: RepoRow; checked: boolean; onToggle: () => void; onAnalyze: () => void; busy: boolean
}) {
  const link = mapLink(r)
  return (
    <tr>
      <td><input type="checkbox" aria-label={`Seleccionar ${r.full_name}`} checked={checked} onChange={onToggle} /></td>
      <th scope="row">
        <div className="repo-name">
          <strong>{r.full_name}</strong>
          {r.description && <span>{r.description}</span>}
        </div>
      </th>
      <td>
        <span className="repo-vis">
          <Icon name={r.private ? 'lock' : 'globe'} size={14} />{r.private ? 'Privado' : 'Público'}
        </span>
      </td>
      <td>
        {r.languages.length ? (
          <div className="repo-langs">
            {langLabels(r.languages, r.runtime).map((l, i) => (
              <span key={i} className="repo-lang"><span className="lang-dot" style={{ background: langColor(r.languages[i]) }} />{l}</span>
            ))}
          </div>
        ) : <span className="repo-none">—</span>}
      </td>
      <td>
        {r.kind_label ? <span className={`repo-kind${r.kind === 'monorepo' ? ' is-mono' : ''}`}>{r.kind_label}</span> : <span className="repo-none">—</span>}
      </td>
      <td className="repo-when">{r.analyzed_at ? ago(r.analyzed_at) : 'Sin analizar'}</td>
      <td>
        {r.health === null || r.health === undefined
          ? <span className="repo-none">—</span>
          : <span className={`repo-health ${healthTone(r.health)}`} title={`Salud ${r.health} / 100`}>{r.health}</span>}
      </td>
      <td>
        {link ? (
          <Link className="repo-link" to={link} aria-label={`Ver mapa de ${r.full_name}`}>Ver mapa</Link>
        ) : (
          <button type="button" className="repo-analyze" onClick={onAnalyze} disabled={busy} aria-label={`Analizar ${r.full_name}`}>
            {busy ? 'Analizando…' : 'Analizar'}
          </button>
        )}
      </td>
    </tr>
  )
}

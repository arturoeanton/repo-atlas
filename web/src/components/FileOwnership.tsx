// Subtle «Personas» context inside the source viewer: who knows the file
// and who brought a line. Framed as whom to ask, never as blame.
import { useQuery } from '@tanstack/react-query'
import { useLocation } from 'react-router-dom'
import { fetchPeopleFile, fetchPeopleLine } from '../api/client'
import type { PersonLite } from '../api/types'
import { Avatar, displayName, longDate, pct, since } from '../pages/people/ui'

/** Workspace of the current page (/w/:ws/…, or ?ws= on repo pages). */
export function useWorkspaceSlug(): string {
  const loc = useLocation()
  const m = /^\/w\/([^/]+)/.exec(loc.pathname)
  if (m) return decodeURIComponent(m[1]!)
  return new URLSearchParams(loc.search).get('ws') ?? ''
}

const who = (p?: PersonLite) => displayName(p)

/** "Conoce bien: Ana (62 %), Juan · Última modificación: hace 3 meses · subject" */
export function FileOwnership({ repo, path }: { repo: string; path: string }) {
  const slug = useWorkspaceSlug()
  const q = useQuery({ queryKey: ['people-file', slug, repo, path], queryFn: () => fetchPeopleFile(slug, repo, path), enabled: !!slug, retry: false, staleTime: 60_000 })
  const d = q.data
  if (!d || !d.available || (d.experts.length === 0 && !d.last)) return null
  return (
    <div className="pp-owner-line" data-testid="file-ownership">
      {d.experts.length > 0 && (
        <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6 }}>
          <span>{d.source === 'area' ? `Conocen bien ${d.area}/:` : 'Conoce bien:'}</span>
          {d.experts.slice(0, 3).map((e, i) => (
            <span key={e.id} style={{ display: 'inline-flex', alignItems: 'center', gap: 4 }}>
              <Avatar person={e} size={16} /><b>{who(e)}</b>{i === 0 ? ` (${pct(e.share)})` : ''}{i < Math.min(3, d.experts.length) - 1 ? ',' : ''}
            </span>
          ))}
        </span>
      )}
      {d.last && <span>Última modificación: {since(d.last.date)} · {d.last.subject}</span>}
    </div>
  )
}

/** Footer of the viewer for a selected line: who brought it and why. */
export function LineOrigin({ repo, path, line }: { repo: string; path: string; line: number }) {
  const slug = useWorkspaceSlug()
  const q = useQuery({ queryKey: ['people-line', slug, repo, path, line], queryFn: () => fetchPeopleLine(slug, repo, path, line), enabled: !!slug, retry: false, staleTime: 60_000 })
  const d = q.data
  if (!d || !d.available) return null
  let body
  if (d.commit) {
    body = (
      <>
        <span>Línea {line} · Quién lo trajo:</span>
        <Avatar person={d.commit.person} size={18} />
        <b>{who(d.commit.person)}</b>
        <span>· {longDate(d.commit.date)} · <span className="mono" style={{ fontSize: 11.5 }}>{d.commit.sha.slice(0, 7)}</span></span>
        <span>· Contexto: {d.commit.subject}</span>
      </>
    )
  } else if (d.pre_window) {
    body = <span>Línea {line}: anterior al historial analizado (últimos {d.window.limit || d.window.commits} commits).{d.experts[0] ? <> Para preguntar: <b>{who(d.experts[0])}</b>.</> : null}</span>
  } else if (d.blamed === false && d.experts[0]) {
    body = <span>Línea {line}: sin detalle por línea para este archivo. Para preguntar: <b>{who(d.experts[0])}</b>.</span>
  } else {
    return null
  }
  return <div className="pp-line-pop" role="status" data-testid="line-origin">{body}</div>
}

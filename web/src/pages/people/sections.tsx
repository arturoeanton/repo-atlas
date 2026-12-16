import { useMemo, useState } from 'react'
import type { PeopleArea, PeopleCommit, PeopleExpert, PeopleFile, PeopleNote, PeoplePR, PeopleRepo } from '../../api/types'
import { CodeRef } from '../../components/FileViewer'
import { Section } from '../theory/ui'
import { Calendar, ContributorMultiples, WeeklyBars } from './charts'
import { Avatar, AvatarStack, displayName, longDate, monthYear, NOTE_LABEL, pct, ShareBar, since, agoDays, type PeopleIndex } from './ui'
import { safeHttpUrl } from '../../lib'

export function ActivitySection({ repo }: { repo: PeopleRepo }) {
  const total = repo.activity_weekly.reduce((a, w) => a + w.commits, 0)
  const active = repo.areas.filter((a) => a.commits > 0 && !a.path.includes('/')).sort((a, b) => b.commits - a.commits || a.path.localeCompare(b.path)).slice(0, 5)
  return (
    <Section title="Actividad" aside={`${total} commits en las últimas ${repo.activity_weekly.length} semanas`} labelledBy="pp-activity">
      <div className="pp-grid2">
        <div style={{ display: 'flex', flexDirection: 'column', gap: 8, minWidth: 0 }}>
          <h3 className="pp-sub">Commits por semana</h3>
          <WeeklyBars weeks={repo.activity_weekly} />
        </div>
        <div style={{ display: 'flex', flexDirection: 'column', gap: 8, minWidth: 0 }}>
          <h3 className="pp-sub">Áreas con más movimiento</h3>
          {active.length === 0
            ? <p className="ra-note">Sin cambios por área en el historial analizado.</p>
            : (
              <ul className="pp-activeareas">
                {active.map((a) => (
                  <li key={a.path}>
                    <span className="mono" style={{ fontSize: 12.5 }}>{a.path}/</span>
                    <span style={{ color: 'var(--text-2)', whiteSpace: 'nowrap' }}>{a.commits} {a.commits === 1 ? 'cambio' : 'cambios'}{a.last_touch ? ` · ${since(a.last_touch)}` : ''}</span>
                  </li>
                ))}
              </ul>
            )}
        </div>
      </div>
      <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
        <h3 className="pp-sub">Calendario de contribuciones</h3>
        <Calendar weeks={repo.activity_weekly} days={repo.calendar} />
      </div>
      <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
        <h3 className="pp-sub">Quién estuvo activo a lo largo del tiempo</h3>
        <ContributorMultiples people={repo.contributors} />
      </div>
    </Section>
  )
}

function Knows({ experts, idx, empty }: { experts: PeopleExpert[]; idx: PeopleIndex; empty: string }) {
  if (experts.length === 0) return <p className="ra-note">{empty}</p>
  return (
    <ul className="pp-knows">
      {experts.map((e) => {
        const p = idx.get(e.id)
        return (
          <li key={e.id}>
            <Avatar person={p} size={34} />
            <div className="pp-who">
              <b>{displayName(p)}</b>
              <span>{p?.login ? `@${p.login} · ` : ''}{e.last_touch ? `último cambio ${since(e.last_touch)}` : 'sin cambios recientes'}</span>
            </div>
            <ShareBar share={e.share} label={`Conoce ${pct(e.share)}`} />
            <span className="pp-pct">{pct(e.share)}</span>
          </li>
        )
      })}
    </ul>
  )
}

function Context({ commits, prs, idx }: { commits: PeopleCommit[]; prs: PeoplePR[]; idx: PeopleIndex }) {
  if (commits.length === 0 && prs.length === 0) return <p className="ra-note">Sin cambios en el historial analizado.</p>
  return (
    <ul className="pp-context">
      {prs.slice(0, 3).map((pr) => (
        <li key={`pr${pr.number}`}>
          <span className="pp-sha">#{pr.number}</span>
          <span>{safeHttpUrl(pr.url) ? <a href={safeHttpUrl(pr.url)} target="_blank" rel="noreferrer noopener">{pr.title}</a> : pr.title} <span className="pp-when">· @{pr.author} · {since(pr.merged_at)}</span></span>
        </li>
      ))}
      {commits.map((c) => (
        <li key={c.sha}>
          <span className="pp-sha">{c.sha.slice(0, 7)}</span>
          <span>{c.subject} <span className="pp-when">· {displayName(idx.get(c.author))} · {since(c.date)}</span></span>
        </li>
      ))}
    </ul>
  )
}

type Sel = { kind: 'area'; area: PeopleArea } | { kind: 'file'; file: PeopleFile }

const depth = (p: string) => p.split('/').length - 1

/** «¿A quién preguntar?»: searchable areas/files with the people who know them. */
export function AskSection({ repo, idx, focus, onFocus }: { repo: PeopleRepo; idx: PeopleIndex; focus: string; onFocus: (path: string) => void }) {
  const [q, setQ] = useState('')
  const query = q.trim().toLowerCase()
  const areas = useMemo(() => [...repo.areas].sort((a, b) => a.path.localeCompare(b.path)), [repo.areas])
  const files = repo.files
  const shownAreas = query ? areas.filter((a) => a.path.toLowerCase().includes(query)) : areas.filter((a) => { const parent = a.path.split('/').slice(0, -1).join('/'); return depth(a.path) < 2 || focus === parent || focus.startsWith(parent + '/') })
  const shownFiles = query ? files.filter((f) => f.path.toLowerCase().includes(query)).slice(0, 30) : files.filter((f) => focus && f.path.startsWith(focus + '/') && f.path.slice(focus.length + 1).indexOf('/') < 0).slice(0, 30)
  const sel: Sel | null = (() => {
    const f = files.find((x) => x.path === focus)
    if (f) return { kind: 'file', file: f }
    const a = areas.find((x) => x.path === focus) ?? areas[0]
    return a ? { kind: 'area', area: a } : null
  })()
  const selPath = sel ? (sel.kind === 'file' ? sel.file.path : sel.area.path) : ''
  const prs = (repo.prs ?? []).filter((pr) => pr.paths.some((p) => p === selPath || p.startsWith(selPath + '/')))
  return (
    <Section title="¿A quién preguntar?" aside="quién conoce cada parte, para pedir contexto" labelledBy="pp-ask">
      <div className="pp-ask">
        <div className="pp-tree">
          <div className="pp-tree-search">
            <label className="sr-only" htmlFor="pp-q">Buscar área o archivo</label>
            <input id="pp-q" type="search" placeholder="Buscar área o archivo…" value={q} onChange={(e) => setQ(e.target.value)} />
          </div>
          <ul aria-label="Áreas y archivos">
            {[...shownAreas.map((a) => ({ key: `${a.path}/`, a, f: undefined as PeopleFile | undefined })), ...shownFiles.map((f) => ({ key: f.path, a: undefined as PeopleArea | undefined, f }))]
              .sort((x, y) => (query ? 0 : x.key.localeCompare(y.key)))
              .map(({ a, f }) => (a
                ? (
                  <li key={`a:${a.path}`}>
                    <button type="button" className="pp-node" aria-current={selPath === a.path} onClick={() => onFocus(a.path)} style={{ paddingLeft: 10 + (query ? 0 : depth(a.path) * 16) }}>
                      <span className="pp-path">{query ? a.path : a.path.split('/').pop()}/</span>
                      <AvatarStack people={a.experts.map((e) => idx.get(e.id))} size={22} />
                      <span className="pp-meta">{a.last_touch ? since(a.last_touch) : ''}</span>
                    </button>
                  </li>
                )
                : f && (
                  <li key={`f:${f.path}`}>
                    <button type="button" className="pp-node" aria-current={selPath === f.path} onClick={() => onFocus(f.path)} style={{ paddingLeft: 10 + (query ? 0 : depth(f.path) * 16) }}>
                      <span className="pp-path" style={{ color: 'var(--text-2)' }}>{query ? f.path : f.path.split('/').pop()}</span>
                      <AvatarStack people={f.experts.map((e) => idx.get(e.id))} size={20} max={2} />
                    </button>
                  </li>
                )))}
            {shownAreas.length === 0 && shownFiles.length === 0 && <li className="ra-note" style={{ padding: 12 }}>Nada coincide con «{q}».</li>}
          </ul>
        </div>
        {sel && (
          <div className="pp-detail" aria-live="polite">
            <div>
              <p className="pp-label">{sel.kind === 'file' ? 'Archivo' : 'Área'}</p>
              <h3>{sel.kind === 'file' ? <CodeRef repo={repo.repo} path={sel.file.path} label={sel.file.path} /> : `${sel.area.path}/`}</h3>
              <p className="ra-note" style={{ marginTop: 4 }}>
                {sel.kind === 'area' ? `${sel.area.files} archivos · ${sel.area.commits} cambios en el historial analizado` : `${sel.file.commits} cambios en el historial analizado`}
                {(sel.kind === 'area' ? sel.area.pre_window : sel.file.pre_window) >= 0.5 ? ' · gran parte del código es anterior al historial analizado' : ''}
              </p>
            </div>
            <div>
              <p className="pp-label">Conoce bien</p>
              <Knows experts={sel.kind === 'file' ? sel.file.experts : sel.area.experts} idx={idx} empty="Nadie tocó esta parte en el historial analizado." />
            </div>
            {(sel.kind === 'file' ? sel.file.declared_owners : sel.area.declared_owners).length > 0 && (
              <div>
                <p className="pp-label">Dueños declarados</p>
                <div className="pp-chips">{(sel.kind === 'file' ? sel.file.declared_owners : sel.area.declared_owners).map((o) => <span key={o} className="chip">{o}</span>)}</div>
              </div>
            )}
            <div>
              <p className="pp-label">Contexto reciente</p>
              <Context commits={sel.kind === 'file' ? (sel.file.last ? [sel.file.last] : []) : sel.area.recent} prs={prs} idx={idx} />
            </div>
          </div>
        )}
      </div>
      <p className="ra-note">«Conoce bien» combina la autoría de las líneas actuales (sin contar cambios de espacios ni código movido) con sus cambios recientes (los de los últimos meses pesan más). Es una guía para saber a quién preguntar, no una medida de rendimiento.</p>
    </Section>
  )
}

/** «Personas»: one card per person, most recently active first. */
export function PeopleCards({ repo, onArea }: { repo: PeopleRepo; onArea: (path: string) => void }) {
  const people = repo.contributors.filter((p) => !p.bot)
  const bots = repo.contributors.length - people.length
  return (
    <Section title="Personas" aside={`${people.length} ${people.length === 1 ? 'persona' : 'personas'} en el historial analizado${bots ? ` · ${bots} ${bots === 1 ? 'cuenta automática' : 'cuentas automáticas'} aparte` : ''}`} labelledBy="pp-people">
      <ul className="pp-cards">
        {people.map((p) => (
          <li key={p.id} className="pp-card" aria-label={displayName(p)}>
            <div className="pp-card-head">
              <Avatar person={p} size={40} />
              <div>
                <b>{displayName(p)}</b>
                <span>{p.login ? `@${p.login} · ` : ''}activo {since(p.last_active)}</span>
              </div>
            </div>
            {p.areas.length > 0 && (
              <div>
                <p className="pp-label" style={{ marginBottom: 6 }}>Conoce bien</p>
                <div className="pp-chips">
                  {p.areas.slice(0, 4).map((a) => <button key={a.path} type="button" className="pp-chip" title={`${a.path}/ · ${pct(a.share)}`} onClick={() => onArea(a.path)}>{a.path}/</button>)}
                </div>
              </div>
            )}
            {p.recent.length > 0 && (
              <div>
                <p className="pp-label" style={{ marginBottom: 6 }}>En qué anduvo</p>
                <ul className="pp-recent">{p.recent.slice(0, 3).map((c) => <li key={c.sha} title={c.subject}>{c.subject}</li>)}</ul>
              </div>
            )}
            <div className="pp-card-foot">
              {p.first_active === p.last_active ? `Un aporte, ${longDate(p.last_active)}` : `Aporta desde ${monthYear(p.first_active)}`}{p.languages.length ? ` · ${p.languages.join(', ')}` : ''}
            </div>
          </li>
        ))}
      </ul>
    </Section>
  )
}

/** «Notas en el código»: intent comments grouped by area, as conversations. */
export function NotesSection({ repo, idx }: { repo: PeopleRepo; idx: PeopleIndex }) {
  const groups = new Map<string, PeopleNote[]>()
  for (const n of repo.notes) {
    const k = n.area || '(raíz)'
    groups.set(k, [...(groups.get(k) ?? []), n])
  }
  return (
    <Section title="Notas en el código" aside="TODO, FIXME, NOTE y código en retiro, con quién los escribió" labelledBy="pp-notes">
      {repo.notes.length === 0
        ? <p className="ra-note">No hay notas de intención (TODO, FIXME, NOTE, deprecated) en el código analizado.</p>
        : (
          <div className="pp-notes">
            {[...groups.entries()].sort(([a], [b]) => a.localeCompare(b)).map(([area, notes]) => (
              <div key={area}>
                <h3>{area === '(raíz)' ? area : `${area}/`}</h3>
                <ul>
                  {notes.map((n) => {
                    const p = n.author ? idx.get(n.author) : undefined
                    return (
                      <li key={`${n.path}:${n.line}`} className="pp-note">
                        <span className={`pp-kind pp-kind-${n.kind}`}>{NOTE_LABEL[n.kind]}</span>
                        <div className="pp-note-body">
                          <span className="pp-note-text">{n.text || 'Marcado como obsoleto'}</span>
                          <span className="pp-note-meta">
                            <span className="ra-path-muted"><CodeRef repo={n.repo} path={n.path} line={n.line} /></span>
                            {p
                              ? <span style={{ display: 'inline-flex', alignItems: 'center', gap: 6 }}><Avatar person={p} size={18} />para conversar con <b style={{ color: 'var(--text)', fontWeight: 600 }}>{displayName(p)}</b>{n.age_days !== undefined ? ` · ${agoDays(n.age_days)}` : ''}</span>
                              : <span>{n.pre_window ? 'anterior al historial analizado' : 'autor no disponible'}</span>}
                          </span>
                        </div>
                      </li>
                    )
                  })}
                </ul>
              </div>
            ))}
          </div>
        )}
    </Section>
  )
}

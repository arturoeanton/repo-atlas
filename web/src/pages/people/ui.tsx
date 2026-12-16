// Small pieces of the «Personas» view: avatars, dates and wording.
import type { PeopleNote, PeoplePerson, PersonLite } from '../../api/types'
import { initials, safeHttpUrl } from '../../lib'
import './people.css'

const MONTHS = ['ene', 'feb', 'mar', 'abr', 'may', 'jun', 'jul', 'ago', 'sept', 'oct', 'nov', 'dic']

/** "2025-03-14" → "mar 2025" */
export function monthYear(d?: string): string {
  if (!d) return ''
  const [y, m] = d.split('-').map(Number)
  return y && m ? `${MONTHS[m - 1]} ${y}` : d
}

/** "2025-03-14" → "14 mar 2025" */
export function longDate(d?: string): string {
  if (!d) return ''
  const [y, m, day] = d.slice(0, 10).split('-').map(Number)
  return y && m && day ? `${day} ${MONTHS[m - 1]} ${y}` : d
}

export function daysSince(d?: string, now = Date.now()): number | null {
  if (!d) return null
  const t = new Date(`${d.slice(0, 10)}T12:00:00Z`).getTime()
  return Number.isNaN(t) ? null : Math.max(0, Math.floor((now - t) / 86_400_000))
}

/** 3 → "hace 3 días", 70 → "hace 2 meses" */
export function agoDays(days: number | null | undefined): string {
  if (days === null || days === undefined) return ''
  if (days === 0) return 'hoy'
  if (days === 1) return 'ayer'
  if (days < 14) return `hace ${days} días`
  if (days < 60) return `hace ${Math.round(days / 7)} semanas`
  if (days < 365) return `hace ${Math.round(days / 30)} meses`
  const y = Math.round(days / 365)
  return `hace ${y} ${y === 1 ? 'año' : 'años'}`
}

export const since = (d?: string) => agoDays(daysSince(d))

export const pct = (share: number) => `${Math.round(share * 100)} %`

/** Display name: "Ana Pérez" (login shown apart, never an email). */
export const displayName = (p?: Pick<PersonLite, 'name' | 'login'> | null) => p?.name || p?.login || 'Alguien'

export function Avatar({ person, size = 28 }: { person?: Pick<PersonLite, 'name' | 'login' | 'avatar_url'> | null; size?: number }) {
  const name = displayName(person)
  // Small avatars carry one letter: two letters in 20 px get clipped by the circle.
  const ini = size < 26 ? initials(name).slice(0, 1) : initials(name)
  return (
    <span className="pp-avatar" style={{ width: size, height: size, fontSize: Math.max(10, Math.round(size * (ini.length > 1 ? 0.38 : 0.46))) }} title={name} aria-hidden="true">
      {safeHttpUrl(person?.avatar_url) ? <img src={safeHttpUrl(person?.avatar_url)} alt="" loading="lazy" referrerPolicy="no-referrer" /> : ini}
    </span>
  )
}

/** Overlapping avatars (experts of an area): up to `max`, then a "+N" chip; named for screen readers. */
export function AvatarStack({ people, size = 24, max = 3 }: { people: (PersonLite | undefined)[]; size?: number; max?: number }) {
  const all = people.filter(Boolean) as PersonLite[]
  const shown = all.slice(0, max)
  const rest = all.length - shown.length
  if (all.length === 0) return null
  return (
    <span className="pp-stack" role="img" aria-label={all.map((p) => displayName(p)).join(', ')} title={all.map((p) => displayName(p)).join(', ')}>
      {shown.map((p) => <Avatar key={p.id} person={p} size={size} />)}
      {rest > 0 && <span className="pp-avatar pp-more" style={{ width: size, height: size, fontSize: Math.max(9.5, Math.round(size * 0.42)) }} aria-hidden="true">+{rest}</span>}
    </span>
  )
}

/** Share bar: a calm accent fill (it is knowledge, not a score). */
export function ShareBar({ share, label }: { share: number; label?: string }) {
  const w = Math.round(Math.max(0, Math.min(1, share)) * 100)
  return (
    <span className="pp-share" role="img" aria-label={label ?? `${w} %`}>
      <span style={{ width: `${w}%` }} />
    </span>
  )
}

export const NOTE_LABEL: Record<PeopleNote['kind'], string> = {
  todo: 'Pendiente', fixme: 'A revisar', hack: 'Atajo', note: 'Nota', deprecated: 'En retiro',
}

export type PeopleIndex = Map<string, PeoplePerson>
export const indexPeople = (ps: PeoplePerson[]): PeopleIndex => new Map(ps.map((p) => [p.id, p]))

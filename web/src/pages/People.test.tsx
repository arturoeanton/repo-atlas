import { afterEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import PeoplePage, { windowNote } from './People'
import { mockFetch, renderAt } from '../test/utils'
import type { PeopleRepo, PeopleResponse } from '../api/types'

const WS = {
  slug: 'acme', name: 'acme', demo: false, result_id: 1,
  repos: [
    { id: 1, name: 'billing', full_name: 'acme/billing', commit_sha: 'x', kind: 'service', monorepo: false, owners: [] },
    { id: 2, name: 'docs-copy', full_name: 'acme/docs-copy', commit_sha: 'y', kind: 'library', monorepo: false, owners: [] },
  ],
}

const weeks = Array.from({ length: 52 }, (_, i) => {
  const d = new Date(Date.UTC(2025, 11, 15) + i * 7 * 86_400_000)
  return { week: d.toISOString().slice(0, 10), commits: i % 5 === 0 ? 3 : 0, authors: i % 5 === 0 ? 2 : 0 }
})

const BILLING: PeopleRepo = {
  repo: 'billing', available: true, window: { commits: 500, limit: 500, since: '2025-03-14', until: '2026-12-01', shallow: true },
  activity_weekly: weeks, calendar: [{ date: '2026-11-30', commits: 2 }],
  contributors: [
    { id: 'p1', name: 'Ana Pérez', login: 'anap', commits: 120, first_active: '2025-03-14', last_active: '2026-11-30', areas: [{ path: 'src/payments', share: 0.62 }], languages: ['Go'], recent: [{ sha: 'a1b2c3d4e5', subject: 'Idempotencia en cobros', author: 'p1', date: '2026-11-30' }], weekly: weeks.map((w) => w.commits) },
    { id: 'p2', name: 'Juan Gómez', commits: 400, first_active: '2025-04-01', last_active: '2026-10-01', areas: [{ path: 'src', share: 0.4 }], languages: ['Go', 'SQL'], recent: [{ sha: 'b2c3d4e5f6', subject: 'Reintentos del banco', author: 'p2', date: '2026-10-01' }], weekly: weeks.map(() => 0) },
    { id: 'p3', name: 'dependabot[bot]', commits: 30, first_active: '2025-05-01', last_active: '2026-12-01', areas: [], languages: [], recent: [], weekly: [], bot: true },
  ],
  areas: [
    { path: 'src', files: 40, commits: 210, last_touch: '2026-11-30', experts: [{ id: 'p2', share: 0.55, last_touch: '2026-10-01' }, { id: 'p1', share: 0.45, last_touch: '2026-11-30' }], declared_owners: ['@acme/pagos'], recent: [{ sha: 'a1b2c3d4e5', subject: 'Idempotencia en cobros', author: 'p1', date: '2026-11-30' }], pre_window: 0.2 },
    { path: 'src/payments', files: 12, commits: 80, last_touch: '2026-11-30', experts: [{ id: 'p1', share: 0.62, last_touch: '2026-11-30' }, { id: 'p2', share: 0.38 }], declared_owners: [], recent: [], pre_window: 0 },
  ],
  files: [{ path: 'src/payments/charge.go', blamed: true, commits: 14, experts: [{ id: 'p1', share: 0.7 }], declared_owners: [], last: { sha: 'a1b2c3d4e5', subject: 'Idempotencia en cobros', author: 'p1', date: '2026-11-30' }, pre_window: 0 }],
  notes: [
    { repo: 'billing', path: 'src/payments/charge.go', line: 42, area: 'src/payments', kind: 'todo', text: 'conciliar con el banco antes del cierre', author: 'p1', age_days: 12 },
    { repo: 'billing', path: 'src/legacy.go', line: 3, area: 'src', kind: 'note', text: 'en centavos', pre_window: true },
  ],
  prs: [{ number: 812, title: 'Cobros idempotentes', author: 'anap', merged_at: '2026-11-30T10:00:00Z', url: 'https://github.com/acme/billing/pull/812', paths: ['src/payments/charge.go'] }],
  blamed_files: 150,
}

const NO_GIT: PeopleRepo = {
  repo: 'docs-copy', available: false, reason: 'Este repo no tiene historial git disponible (p. ej. se analizó una copia sin .git).',
  window: { commits: 0, limit: 500, shallow: false }, activity_weekly: [], calendar: [], contributors: [], areas: [], files: [], notes: [], blamed_files: 0,
}

const RESP: PeopleResponse = { analyzed: true, fictional: false, window: BILLING.window, repos: [BILLING, NO_GIT], max_files: 150, github_prs: true }

function setup(resp: unknown, path = '/w/acme/people') {
  mockFetch({
    '/api/me': { id: 1, login: 'demo', name: 'Demo', avatar_url: '', demo: false, has_token: true, scopes: '' },
    '/api/workspaces/acme': WS,
    '/api/workspaces/acme/people': resp,
    '/api/ai/status': { enabled: false, message: 'off', checked: [] },
  })
  renderAt(<PeoplePage />, path, '/w/:workspace/people')
}

afterEach(() => vi.unstubAllGlobals())

describe('PeoplePage', () => {
  it('states the analyzed window explicitly (shallow clone)', async () => {
    setup(RESP)
    expect(await screen.findByText('Basado en los últimos 500 commits · desde mar 2025')).toBeInTheDocument()
    expect(screen.getByText(/anteriores al historial analizado/)).toBeInTheDocument()
    expect(windowNote({ commits: 80, limit: 500, shallow: false, since: '2026-01-02' })).toBe('Basado en todo el historial (80 commits) · desde ene 2026')
  })

  it('shows activity charts, the people who know each area and their context', async () => {
    setup(RESP)
    expect(await screen.findByRole('img', { name: /Commits por semana: 33 en 52 semanas/ })).toBeInTheDocument()
    expect(screen.getByRole('img', { name: /Calendario de contribuciones/ })).toBeInTheDocument()
    expect(screen.getByRole('img', { name: 'Actividad semanal de Ana Pérez' })).toBeInTheDocument()
    // ¿A quién preguntar? → defaults to the first area.
    const ask = screen.getByRole('region', { name: '¿A quién preguntar?' })
    expect(within(ask).getByText('Dueños declarados')).toBeInTheDocument()
    expect(within(ask).getByText('@acme/pagos')).toBeInTheDocument()
    expect(within(ask).getAllByText('Juan Gómez').length).toBeGreaterThan(0)
    expect(within(ask).getByText('55 %')).toBeInTheDocument()
    // Select a file → its experts and the merged PR as context.
    await userEvent.type(within(ask).getByRole('searchbox', { name: 'Buscar área o archivo' }), 'charge')
    await userEvent.click(within(ask).getByRole('button', { name: /src\/payments\/charge\.go/ }))
    expect(within(ask).getByText('70 %')).toBeInTheDocument()
    expect(within(ask).getByRole('link', { name: 'Cobros idempotentes' })).toHaveAttribute('href', 'https://github.com/acme/billing/pull/812')
  })

  it('lists people by recency without leaderboards, bots apart', async () => {
    setup(RESP)
    const people = await screen.findByRole('region', { name: 'Personas' })
    const cards = within(people).getAllByRole('listitem').filter((li) => li.classList.contains('pp-card'))
    expect(cards.map((c) => c.getAttribute('aria-label'))).toEqual(['Ana Pérez', 'Juan Gómez'])
    expect(within(people).getByText(/1 cuenta automática aparte/)).toBeInTheDocument()
    // No commit counts / lines-of-code races.
    expect(within(people).queryByText(/400/)).not.toBeInTheDocument()
    expect(within(people).getByRole('button', { name: 'src/payments/' })).toBeInTheDocument()
    expect(document.body.textContent).not.toMatch(/culpable|blame|auditor/i)
  })

  it('shows code notes as conversations, with pre-window authors', async () => {
    setup(RESP)
    const notes = await screen.findByRole('region', { name: 'Notas en el código' })
    expect(within(notes).getByText('conciliar con el banco antes del cierre')).toBeInTheDocument()
    expect(within(notes).getByText(/para conversar con/)).toBeInTheDocument()
    expect(within(notes).getByText(/hace 12 días/)).toBeInTheDocument()
    expect(within(notes).getByText('anterior al historial analizado')).toBeInTheDocument()
    expect(within(notes).getByRole('button', { name: 'charge.go:42' })).toBeInTheDocument()
  })

  it('explains repos without git history', async () => {
    setup(RESP, '/w/acme/people?repo=docs-copy')
    expect(await screen.findByText('Este repo no tiene historial git disponible (p. ej. se analizó una copia sin .git).')).toBeInTheDocument()
    expect(screen.queryByRole('region', { name: 'Personas' })).not.toBeInTheDocument()
  })

  it('asks to reanalyze results stored before the view', async () => {
    setup({ analyzed: false, repos: [] })
    await waitFor(() => expect(screen.getByText(/anterior a la vista Personas/)).toBeInTheDocument())
  })
})

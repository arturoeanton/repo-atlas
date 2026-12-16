import { afterEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import MetricsPage from './Metrics'
import { mockFetch, renderAt } from '../test/utils'
import type { DoraCard, MetricsResponse } from '../api/types'

const WS = {
  slug: 'acme', name: 'acme', demo: true, result_id: 1,
  repos: [
    { id: 1, name: 'api-gateway', full_name: 'acme/api-gateway', commit_sha: 'x', kind: 'service', monorepo: false, owners: ['@acme/plataforma'] },
    { id: 2, name: 'invoices-core', full_name: 'acme/invoices-core', commit_sha: 'y', kind: 'service', monorepo: false, owners: ['@acme/facturacion'] },
  ],
}

const nullCard = (key: string, label: string, source: string): DoraCard => ({ key, label, value: null, display: '', previous: null, source })

const EMPTY: MetricsResponse = {
  code: {
    repos: [
      { repo: 'api-gateway', repo_id: 1, lang: 'Go', loc: 18400, avg_complexity: 4.1, duplication_pct: 2, coverage: null, outdated_deps: null, bus_factor: null, fan_in: 6, fan_out: 3, health: 80, flags: [] },
      { repo: 'invoices-core', repo_id: 2, lang: 'Java', loc: 214, avg_complexity: 8.9, duplication_pct: 9.5, coverage: 54, outdated_deps: 14, bus_factor: 1, fan_in: 2, fan_out: 3, health: 50, flags: ['avg_complexity', 'duplication_pct', 'coverage'] },
    ],
    hotspots: [], thresholds: { avg_complexity: 8, duplication_pct: 8, coverage: 60, bus_factor: 1 }, git_available: false,
  },
  delivery: {
    period_days: 90, available: false, reason: 'Sin datos de GitHub: el análisis no tuvo acceso a la API (demo o sin token).',
    dora: [
      nullCard('deploy_frequency', 'Frecuencia de despliegue', 'GitHub Releases'),
      nullCard('lead_time', 'Lead time de cambios', 'pull requests'),
      nullCard('change_failure_rate', 'Tasa de fallo de cambios', 'Releases'),
      nullCard('time_to_restore', 'Tiempo de restauración', 'issues con etiqueta incident'),
    ],
    prs: { first_review_hours: null, cycle_days: null, avg_size: null, stale_open: 0, samples: 0 },
  },
  teams: ['@acme/facturacion', '@acme/plataforma'], repos: ['api-gateway', 'invoices-core'],
}

const FULL: MetricsResponse = {
  ...EMPTY,
  code: { ...EMPTY.code, git_available: true, hotspots: [{ repo: 'invoices-core', path: 'src/InvoiceService.java', file: 'InvoiceService.java', changes: 38, complexity: 92, score: 1, relative: 1 }] },
  delivery: {
    ...EMPTY.delivery, available: true, reason: undefined,
    dora: [
      { key: 'deploy_frequency', label: 'Frecuencia de despliegue', value: 4.2, display: '4,2 / día', level: 'Élite', previous: 3.7, delta: '▲ 12 %', better: true, source: 'Releases' },
      { key: 'change_failure_rate', label: 'Tasa de fallo de cambios', value: 7, display: '7 %', level: 'Alto', previous: 5, delta: '▲ 2 pp', better: false, source: 'Releases' },
      nullCard('time_to_restore', 'Tiempo de restauración', 'issues con etiqueta incident'),
    ],
    prs: { first_review_hours: 5.1, cycle_days: 2.3, avg_size: 212, stale_open: 9, stale_top_repo: 'invoices-core', stale_top_count: 4, samples: 40 },
  },
}

function setup(m: MetricsResponse) {
  const fetch = mockFetch({
    '/api/me': { id: 1, login: 'demo', name: 'Demo', avatar_url: '', demo: true, has_token: false, scopes: '' },
    '/api/workspaces/acme': WS,
    '/api/workspaces/acme/metrics': m,
    '/api/ai/status': { enabled: false, message: 'off', checked: [] },
  })
  renderAt(<MetricsPage />, '/w/acme/metrics', '/w/:workspace/metrics')
  return fetch
}

afterEach(() => vi.unstubAllGlobals())

describe('MetricsPage', () => {
  it('says "sin datos suficientes" with the reason when there is no delivery data', async () => {
    setup(EMPTY)
    const card = await screen.findByRole('listitem', { name: 'Frecuencia de despliegue' })
    expect(within(card).getByText('sin datos suficientes')).toBeInTheDocument()
    expect(within(card).getByText(/Sin datos de GitHub/)).toBeInTheDocument()
    expect(screen.getAllByText('sin datos suficientes')).toHaveLength(5) // 4 DORA + hotspots
    expect(screen.getByText(/necesitan el historial de git/)).toBeInTheDocument()
    expect(screen.queryByText(/4,2/)).not.toBeInTheDocument()
    expect(screen.getByText('Entrega, flujo de trabajo y salud del código · últimos 90 días')).toBeInTheDocument()
  })

  it('marks out-of-threshold health values in red and formats numbers in Spanish', async () => {
    setup(EMPTY)
    const row = (await screen.findByRole('rowheader', { name: 'invoices-core' })).closest('tr')!
    expect(within(row).getByText('8,9')).toHaveClass('bad')
    expect(within(row).getByText('9,5 %')).toHaveClass('bad')
    expect(within(row).getByText('54 %')).toHaveClass('bad')
    expect(within(row).getByText('14')).not.toHaveClass('bad')
    const gw = screen.getByRole('rowheader', { name: 'api-gateway' }).closest('tr')!
    expect(within(gw).getByText('18,4k')).toBeInTheDocument()
    expect(within(gw).getByText('4,1')).not.toHaveClass('bad')
    expect(within(gw).getByText('6 / 3')).toBeInTheDocument()
    expect(within(gw).getAllByText('—')).toHaveLength(3)
  })

  it('renders DORA values, deltas, PR flow and hotspots when data exists', async () => {
    setup(FULL)
    const card = await screen.findByRole('listitem', { name: 'Frecuencia de despliegue' })
    expect(within(card).getByText('4,2 / día')).toBeInTheDocument()
    expect(within(card).getByText('Élite')).toBeInTheDocument()
    expect(within(card).getByText('▲ 12 % vs. periodo anterior')).toHaveStyle({ color: '#067647' })
    const cfr = screen.getByRole('listitem', { name: 'Tasa de fallo de cambios' })
    expect(within(cfr).getByText('▲ 2 pp vs. periodo anterior')).toHaveStyle({ color: '#B42318' })
    expect(screen.getByText('5,1 h')).toBeInTheDocument()
    expect(screen.getByText('2,3 días')).toBeInTheDocument()
    expect(screen.getByText('212 líneas')).toBeInTheDocument()
    expect(screen.getByText('4 en invoices-core')).toBeInTheDocument()
    expect(screen.getByText('38 cambios · complejidad 92')).toBeInTheDocument()
  })

  it('refetches with the period, repo and team filters', async () => {
    const fetch = setup(EMPTY)
    const user = userEvent.setup()
    await screen.findByRole('listitem', { name: 'Frecuencia de despliegue' })
    expect(screen.getByRole('option', { name: 'Todos (2)' })).toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: '30 días' }))
    expect(screen.getByRole('button', { name: '30 días' })).toHaveAttribute('aria-pressed', 'true')
    await user.selectOptions(screen.getByLabelText('Repos'), 'invoices-core')
    await user.selectOptions(screen.getByLabelText('Equipo'), '@acme/facturacion')
    await waitFor(() => expect(fetch.mock.calls.map(([u]) => String(u))).toContain(
      '/api/workspaces/acme/metrics?period=30&repos=invoices-core&team=%40acme%2Ffacturacion',
    ))
    expect(screen.getByText('Entrega, flujo de trabajo y salud del código · últimos 30 días')).toBeInTheDocument()
  })
})

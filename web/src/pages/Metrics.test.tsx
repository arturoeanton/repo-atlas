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

const NO_LINK = 'El análisis no leyó la API de GitHub: son repos de demostración o locales, o la sesión no tiene un token con acceso a ellos.'
const nullCard = (key: string, label: string, source: string, state: DoraCard['state'] = 'sin_conexion'): DoraCard =>
  ({ key, label, value: null, display: '', previous: null, source, state, needs: `Datos de ${source}.`, why: state === 'sin_conexion' ? NO_LINK : 'GitHub está conectado, pero ningún issue con la etiqueta de incidente se cerró en el periodo.' })

const SOURCES: MetricsResponse['sources'] = [
  { key: 'code', label: 'Código', feeds: 'LOC, complejidad media, duplicación', state: 'ok', detail: 'Se calcula leyendo el código analizado; no depende de nada externo.', with: 2, total: 2 },
  { key: 'git', label: 'Historial de git', feeds: 'hotspots y bus factor', state: 'sin_datos', detail: 'Ningún repo de la selección es un checkout de git.', with: 0, total: 2 },
  { key: 'github', label: 'API de GitHub', feeds: 'DORA y flujo de pull requests', state: 'sin_conexion', detail: NO_LINK, with: 0, total: 2 },
  { key: 'coverage', label: 'Informes de cobertura', feeds: 'columna Cobertura', state: 'parcial', detail: 'Informe en 1 de 2 repos.', with: 1, total: 2 },
]

const EMPTY: MetricsResponse = {
  code: {
    repos: [
      { repo: 'api-gateway', repo_id: 1, lang: 'Go', loc: 18400, avg_complexity: 4.1, duplication_pct: 2, coverage: null, outdated_deps: null, bus_factor: null, fan_in: 6, fan_out: 3, health: 80, flags: [] },
      { repo: 'invoices-core', repo_id: 2, lang: 'Java', loc: 214, avg_complexity: 8.9, duplication_pct: 9.5, coverage: 54, coverage_source: 'informe en el repo · coverage/lcov.info', outdated_deps: 14, bus_factor: 1, fan_in: 2, fan_out: 3, health: 50, flags: ['avg_complexity', 'duplication_pct', 'coverage'] },
    ],
    hotspots: [], thresholds: { avg_complexity: 8, duplication_pct: 8, coverage: 60, bus_factor: 1 }, git_available: false, hotspot_days: 90,
  },
  delivery: {
    period_days: 90, available: false, reason: NO_LINK,
    dora: [
      nullCard('deploy_frequency', 'Frecuencia de despliegue', 'GitHub Releases'),
      nullCard('lead_time', 'Lead time de cambios', 'pull requests'),
      nullCard('change_failure_rate', 'Tasa de fallo de cambios', 'Releases'),
      nullCard('time_to_restore', 'Tiempo de restauración', 'issues con etiqueta incident'),
    ],
    prs: { first_review_hours: null, cycle_days: null, avg_size: null, stale_open: 0, samples: 0, state: 'sin_conexion', needs: 'Pull requests de GitHub.', why: NO_LINK },
  },
  teams: ['@acme/facturacion', '@acme/plataforma'], repos: ['api-gateway', 'invoices-core'], sources: SOURCES, can_upload: false,
}

const FULL: MetricsResponse = {
  ...EMPTY,
  code: { ...EMPTY.code, git_available: true, hotspots: [{ repo: 'invoices-core', path: 'src/InvoiceService.java', file: 'InvoiceService.java', changes: 38, complexity: 92, score: 1, relative: 1 }] },
  delivery: {
    ...EMPTY.delivery, available: true, reason: undefined,
    dora: [
      { key: 'deploy_frequency', label: 'Frecuencia de despliegue', value: 4.2, display: '4,2 / día', level: 'Élite', previous: 3.7, delta: '▲ 12 %', better: true, source: 'Releases' },
      { key: 'change_failure_rate', label: 'Tasa de fallo de cambios', value: 7, display: '7 %', level: 'Alto', previous: 5, delta: '▲ 2 pp', better: false, source: 'Releases' },
      nullCard('time_to_restore', 'Tiempo de restauración', 'issues con etiqueta incident', 'sin_datos'),
    ],
    prs: { state: 'ok', first_review_hours: 5.1, cycle_days: 2.3, avg_size: 212, stale_open: 9, stale_top_repo: 'invoices-core', stale_top_count: 4, samples: 40 },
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
    expect(within(card).getByText('sin conexión a GitHub')).toBeInTheDocument()
    expect(within(card).getByText(NO_LINK)).toBeInTheDocument()
    expect(within(card).getByText('Se alimenta de: Datos de GitHub Releases.')).toBeInTheDocument()
    expect(screen.getAllByText('sin conexión a GitHub')).toHaveLength(4)
    expect(screen.getAllByText('sin datos suficientes')).toHaveLength(1) // hotspots
    expect(screen.getByText(/necesitan el historial de git/)).toBeInTheDocument()
    // What comes from the code is there and says so; the rest says what it lacks.
    const src = (name: string) => screen.getByRole('listitem', { name })
    expect(within(src('Código')).getByText('Disponible')).toBeInTheDocument()
    expect(within(src('Historial de git')).getByText('Sin datos')).toBeInTheDocument()
    expect(within(src('API de GitHub')).getByText('Sin conexión')).toBeInTheDocument()
    expect(within(src('Informes de cobertura')).getByText('Parcial')).toBeInTheDocument()
    expect(screen.getByRole('rowheader', { name: 'api-gateway' })).toBeInTheDocument()
    expect(screen.queryByRole('form', { name: 'Cargar cobertura' })).not.toBeInTheDocument()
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
    expect(screen.getByText('historial de git · últimos 90 días')).toBeInTheDocument()
    // Connected but nothing to compute is not the same as not connected.
    const ttr = screen.getByRole('listitem', { name: 'Tiempo de restauración' })
    expect(within(ttr).getByText('sin datos suficientes')).toBeInTheDocument()
    expect(within(ttr).getByText(/GitHub está conectado/)).toBeInTheDocument()
    const row = screen.getByRole('rowheader', { name: 'invoices-core' }).closest('tr')!
    expect(within(row).getByText('54 %')).toHaveAttribute('title', 'Fuera del umbral del equipo · Fuente: informe en el repo · coverage/lcov.info')
  })

  it('tells when the analysis keeps another window of changes than the chosen period', async () => {
    setup({ ...FULL, delivery: { ...FULL.delivery, period_days: 365 } })
    expect(await screen.findByText(/guarda los cambios de los últimos 90 días; vuelve a analizar para contarlos sobre 365 días/)).toBeInTheDocument()
  })

  it('lets the owner hand a coverage report or a figure for a repo', async () => {
    const fetch = setup({ ...EMPTY, can_upload: true })
    const user = userEvent.setup()
    const form = await screen.findByRole('form', { name: 'Cargar cobertura' })
    const sent = () => (fetch.mock.calls as unknown as [RequestInfo | URL, RequestInit | undefined][])
      .filter(([u, i]) => String(u) === '/api/workspaces/acme/coverage' && i?.method === 'PUT').map(([, i]) => JSON.parse(String(i?.body)))
    expect(within(form).getByRole('button', { name: 'Guardar' })).toBeDisabled()
    await user.type(within(form).getByLabelText('Porcentaje de cobertura'), '140')
    expect(within(form).getByRole('button', { name: 'Guardar' })).toBeDisabled()
    await user.clear(within(form).getByLabelText('Porcentaje de cobertura'))
    await user.type(within(form).getByLabelText('Porcentaje de cobertura'), '83,5')
    await user.click(within(form).getByRole('button', { name: 'Guardar' }))
    await waitFor(() => expect(sent()).toEqual([{ repo: 'api-gateway', pct: 83.5 }]))
    await user.selectOptions(within(form).getByLabelText('Repo'), 'invoices-core')
    await user.upload(within(form).getByLabelText('Informe de cobertura'), new File(['LF:10\nLH:8\n'], 'lcov.info', { type: 'text/plain' }))
    await waitFor(() => expect(sent()[1]).toEqual({ repo: 'invoices-core', name: 'lcov.info', report: 'LF:10\nLH:8\n' }))
    expect(await within(form).findByRole('status')).toHaveTextContent('Cobertura de invoices-core')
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

describe('workspace que no existe', () => {
  afterEach(() => vi.unstubAllGlobals())
  it('lo dice sin ofrecer pestañas ni reanalizar', async () => {
    mockFetch({ '/api/me': { login: 'demo' } }) // every other route answers 404
    renderAt(<MetricsPage />, '/w/no-existe/metrics', '/w/:workspace/metrics')
    expect(await screen.findByText('No encontramos el workspace «no-existe»')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: /Reanalizar/ })).toBeNull()
    expect(screen.queryByRole('navigation', { name: 'Vistas' })).toBeNull()
    expect(screen.getByRole('link', { name: 'Ir a Repositorios' })).toBeInTheDocument()
  })
})

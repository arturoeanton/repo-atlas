import { afterEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import TheoryPage from './Theory'
import { mockFetch, renderAt } from '../test/utils'
import type { TheoryAI, TheoryResponse } from '../api/types'

const WS = {
  slug: 'acme', name: 'acme', demo: true, result_id: 1, languages: ['Go'],
  repos: [
    { id: 1, name: 'api-gateway', full_name: 'acme/api-gateway', commit_sha: 'x', kind: 'service', monorepo: false, owners: ['@acme/plataforma'] },
    { id: 2, name: 'billing-service', full_name: 'acme/billing-service', commit_sha: 'y', kind: 'service', monorepo: false, owners: ['@acme/cobros'] },
  ],
}

const theory = (ai: TheoryAI | null = null): TheoryResponse => ({
  rule_sentence: 'acme: el flujo principal (POST /v1/invoices) recorre api-gateway → billing-service.',
  critical_flow_name: 'POST /v1/invoices',
  repos: 2,
  ai,
  base: {
    critical_flow_id: 'createinvoice',
    critical_chain: [
      { id: 'repo:api-gateway', label: 'api-gateway', kind: 'repo', lang: 'Go' },
      { id: 'infra:kafka', label: 'Kafka', kind: 'infra' },
      { id: 'repo:billing-service', label: 'billing-service', kind: 'repo', lang: 'C#' },
    ],
    critical_share_pct: 71,
    key_files: [
      { repo: 'api-gateway', path: 'internal/routes/invoices.go', lines: 80, role: 'Entrada HTTP: POST /v1/invoices', dependents: 3, churn_90d: null, in_critical: true, score: 2 },
      { repo: 'billing-service', path: 'Domain/PaymentState.cs', lines: 10, role: 'Estados de Payment', dependents: 2, churn_90d: null, in_critical: false, score: 1 },
    ],
    reading_path: [{ repo: 'api-gateway', path: 'internal/routes/invoices.go', role: 'Entrada HTTP: POST /v1/invoices', minutes: 3, lines: 80 }],
    decisions: [{ id: 'd1', title: 'La BD y el broker no fallan a la vez', detail: 'Sin outbox.', severity: 'riesgo', evidence: [{ repo: 'billing-service', path: 'Svc.cs', line: 12 }] }],
    concepts: [{ name: 'Payment', kind: 'entidad con estados', evidence: { repo: 'billing-service', path: 'Domain/PaymentState.cs', line: 3 } }],
    owners: [{ team: '@acme/cobros', repos: ['billing-service'] }],
    repos: 2,
  },
})

const AI: TheoryAI = {
  sentence: 'acme **cobra facturas** con `billing-service`.',
  concepts: [{ name: 'Cobro', symbol: 'ChargeHandler.cs', ref: { repo: 'billing-service', path: 'Handlers/ChargeHandler.cs' } }],
  reading_path: [{ repo: 'api-gateway', path: 'internal/routes/invoices.go', why: 'La puerta de entrada del sistema.' }],
  decisions: [],
  faq: [
    { question: '¿Dónde se cobra?', answer: 'En `ChargeHandler.cs`.', citations: [{ repo: 'billing-service', path: 'Handlers/ChargeHandler.cs', line: 9 }], verified: true },
    { question: '¿Hay reintentos?', answer: 'No se ve política de reintentos.', citations: [], verified: false },
  ],
  flow_names: [{ id: 'createinvoice', name: 'Emitir factura' }],
  use_cases: [], provider: 'agy', model: 'm1',
}

const AI_OFF = { enabled: false, message: 'IA desactivada: no hay ningún proveedor disponible.', checked: [] }

function setup(t: TheoryResponse, ai: unknown = AI_OFF) {
  const routes: Record<string, unknown> = {
    '/api/me': { id: 1, login: 'demo', name: 'Demo', avatar_url: '', demo: true, has_token: false, scopes: '' },
    '/api/workspaces/acme': WS,
    '/api/workspaces/acme/theory': t,
    '/api/ai/status': ai,
  }
  const fetch = mockFetch(routes)
  renderAt(<TheoryPage />, '/w/acme/theory', '/w/:workspace/theory')
  return { routes, fetch }
}

afterEach(() => vi.unstubAllGlobals())

describe('TheoryPage', () => {
  it('shows the rule sentence, real data and the AI-disabled state', async () => {
    setup(theory())
    expect(await screen.findByText('generado por reglas a partir del código')).toBeInTheDocument()
    expect(screen.getByText(/el flujo principal \(POST \/v1\/invoices\) recorre/)).toBeInTheDocument()
    expect(screen.getByText('Lo esencial para entender acme sin haber leído el código · 2 repositorios')).toBeInTheDocument()
    expect(screen.getByText('POST /v1/invoices · 71 % de los demás flujos pasan por aquí')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Ver diagrama de secuencia' })).toHaveAttribute('href', '/w/acme/sequence/createinvoice')
    // churn without git history is "—", never invented
    const table = screen.getByRole('table')
    expect(within(table).getAllByText('—')).toHaveLength(2)
    expect(screen.getByText('Riesgo')).toBeInTheDocument()
    expect(screen.getByText('@acme/cobros')).toBeInTheDocument()
    const gen = await screen.findByRole('button', { name: /Generar con IA/ })
    await waitFor(() => expect(within(screen.getByRole('main')).getByText(AI_OFF.message)).toBeInTheDocument())
    expect(gen).toBeDisabled()
  })

  it('prefers the AI sentence, names, reading-path texts and FAQ', async () => {
    setup(theory(AI))
    expect(await screen.findByText('cobra facturas')).toBeInTheDocument()
    expect(screen.getByText(/generado del código y la documentación · agy/)).toBeInTheDocument()
    expect(screen.getByText(/^Emitir factura · 71 %/)).toBeInTheDocument()
    expect(screen.getByText('La puerta de entrada del sistema.')).toBeInTheDocument()
    expect(screen.getByText('3 min')).toBeInTheDocument()
    expect(screen.getByText('¿Dónde se cobra?')).toBeInTheDocument()
    expect(screen.getAllByText('no verificado')).toHaveLength(1)
    expect(screen.queryByText('generado por reglas a partir del código')).not.toBeInTheDocument()
  })

  it('generates the AI theory on demand when AI is enabled', async () => {
    const { routes, fetch } = setup(theory(), { enabled: true, provider: 'agy', message: 'ok', checked: [] })
    const user = userEvent.setup()
    const gen = await screen.findByRole('button', { name: /Generar con IA/ })
    await waitFor(() => expect(gen).toBeEnabled())
    routes['/api/workspaces/acme/theory/ai'] = AI
    routes['/api/workspaces/acme/theory'] = theory(AI)
    await user.click(gen)
    expect(await screen.findByText('¿Dónde se cobra?')).toBeInTheDocument()
    const calls = fetch.mock.calls as unknown as [string, RequestInit?][]
    expect(calls.some(([u, init]) => u === '/api/workspaces/acme/theory/ai' && init?.method === 'POST')).toBe(true)
  })
})

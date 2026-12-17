import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it } from 'vitest'
import { mockFetch, renderAt } from '../test/utils'
import type { FlowDetail, FlowSummary } from '../api/types'
import { MAX_ROWS } from './sequence/EndpointExplorer'
import { emptyFilters, endpointOf, filterEndpoints, groupEndpoints } from './sequence/explorer'
import SequencePage from './Sequence'

const ws = {
  slug: 'acme', name: 'acme', demo: true, result_id: 7, repos: [], languages: ['Go'],
  flows: [{ id: 'voidinvoice', critical: false }, { id: 'createinvoice', critical: true }], machines: [],
}
const flows: FlowSummary[] = [
  { id: 'voidinvoice', name: 'VoidInvoice', detected_name: 'VoidInvoice', ai_named: false, trigger: 'POST /v1/invoices/{}/void', kind: 'http', repos: ['web-portal'], steps: 1, critical: false, confidence: 'alta' },
  { id: 'createinvoice', name: 'Emitir factura', detected_name: 'CreateInvoice', ai_named: true, trigger: 'POST /v1/invoices', kind: 'http', repos: ['web-portal', 'api-gateway', 'invoices-core'], steps: 3, critical: true, confidence: 'alta',
    method: 'POST', route: '/v1/invoices', repo: 'api-gateway', handler: 'CreateInvoice', group: 'routes/invoices', cross_repo: true },
  { id: 'getpayment', name: 'GetPayment', detected_name: 'GetPayment', ai_named: false, trigger: 'GET /v1/payments/{}', kind: 'http', repos: ['billing-service'], steps: 2, critical: false, confidence: 'alta',
    method: 'GET', route: '/v1/payments/{}', repo: 'billing-service', handler: 'GetPayment', group: 'PaymentsController', cross_repo: false },
  { id: 'listpayments', name: 'List', detected_name: 'List', ai_named: false, trigger: 'GET /v1/payments', kind: 'http', repos: ['billing-service'], steps: 4, critical: false, confidence: 'media',
    method: 'GET', route: '/v1/payments', repo: 'billing-service', handler: 'List', group: 'PaymentsController', cross_repo: false },
  { id: 'executeasync', name: 'ExecuteAsync', detected_name: 'ExecuteAsync', ai_named: false, trigger: 'consume factura.emitida', kind: 'consumer', repos: ['billing-service'], steps: 3, critical: false, confidence: 'alta',
    repo: 'billing-service', handler: 'ExecuteAsync', group: 'InvoiceIssuedConsumer', cross_repo: false },
]
const detail: FlowDetail = {
  ai_named: true,
  findings: {
    '3': [{ id: 'f1', repo: 'invoices-core', rule: 'dual-write', severity: 'alto', title: 'Escribe en BD y publica sin outbox', evidence: { repo: 'invoices-core', path: 'src/InvoiceService.java', line: 57 } }],
  },
  flow: {
    id: 'createinvoice', name: 'Emitir factura', detected_name: 'CreateInvoice', entry_id: 'x', kind: 'http', trigger: 'POST /v1/invoices',
    repos: ['web-portal', 'api-gateway', 'invoices-core'], infra: ['Kafka'], functions: {}, confidence: 'alta', critical: true,
    participants: [
      { id: 'repo:web-portal', label: 'web-portal', kind: 'repo', lang: 'TypeScript', subtitle: 'TypeScript · React' },
      { id: 'repo:api-gateway', label: 'api-gateway', kind: 'repo', lang: 'Go', subtitle: 'Go · 5 rutas' },
      { id: 'infra:kafka', label: 'Kafka', kind: 'infra', subtitle: '2 tópicos' },
    ],
    steps: [
      { n: 1, from: 'repo:web-portal', to: 'repo:api-gateway', label: 'POST /v1/invoices', kind: 'call', confidence: 'alta', evidence: { repo: 'web-portal', path: 'src/api/invoices.ts', line: 18, snippet: 'await fetch(url)' } },
      { n: 2, from: 'repo:api-gateway', to: 'repo:web-portal', label: '201 Created', kind: 'return', confidence: 'media', evidence: { repo: 'api-gateway', path: 'internal/routes/invoices.go', line: 23 } },
      { n: 3, from: 'repo:api-gateway', to: 'infra:kafka', label: 'publica factura.emitida', kind: 'event', confidence: 'alta', evidence: { repo: 'api-gateway', path: 'internal/pub.go', line: 9, snippet: 'producer.Send(msg)' } },
    ],
  },
}

// A flow that stays in one repo: component lifelines, a client actor and the database.
const componentDetail: FlowDetail = {
  ai_named: false, findings: {},
  flow: {
    id: 'getpayment', name: 'GetPayment', detected_name: 'GetPayment', entry_id: 'y', kind: 'http', trigger: 'GET /v1/payments/{}', method: 'GET', route: '/v1/payments/{}',
    repo: 'billing-service', handler: 'GetPayment', framework: 'ASP.NET', repos: ['billing-service'], infra: ['Postgres'], functions: {}, confidence: 'media', critical: false, cross_repo: false,
    participants: [
      { id: 'actor:client', label: 'Cliente', kind: 'actor', subtitle: 'HTTP' },
      { id: 'cmp:billing-service:PaymentsController', label: 'PaymentsController', kind: 'component', lang: 'C#', subtitle: 'Controlador · billing-service', repo: 'billing-service', layer: 'Controlador' },
      { id: 'cmp:billing-service:PaymentRepository', label: 'PaymentRepository', kind: 'component', lang: 'C#', subtitle: 'Repositorio · billing-service', repo: 'billing-service', layer: 'Repositorio' },
      { id: 'infra:postgres', label: 'Postgres', kind: 'infra' },
    ],
    steps: [
      { n: 1, from: 'actor:client', to: 'cmp:billing-service:PaymentsController', label: 'GET /v1/payments/{}', kind: 'call', confidence: 'alta', evidence: { repo: 'billing-service', path: 'Controllers/PaymentsController.cs', line: 17 } },
      { n: 2, from: 'cmp:billing-service:PaymentsController', to: 'cmp:billing-service:PaymentRepository', label: 'PaymentRepository.Find()', kind: 'call', confidence: 'media', evidence: { repo: 'billing-service', path: 'Controllers/PaymentsController.cs', line: 20 } },
      { n: 3, from: 'cmp:billing-service:PaymentRepository', to: 'infra:postgres', label: 'SQL · Find · Payments', kind: 'call', confidence: 'alta', evidence: { repo: 'billing-service', path: 'Data/PaymentRepository.cs', line: 9 } },
      { n: 4, from: 'cmp:billing-service:PaymentsController', to: 'actor:client', label: '404 Not Found · if (payment == null)', kind: 'error', confidence: 'alta', evidence: { repo: 'billing-service', path: 'Controllers/PaymentsController.cs', line: 23 } },
    ],
  },
}

beforeEach(() => {
  localStorage.clear()
  mockFetch({
    '/api/me': { id: 1, login: 'dev', name: 'Dev', avatar_url: '', demo: true, has_token: false, scopes: '' },
    '/api/ai/status': { enabled: false, message: 'x', checked: [] },
    '/api/workspaces/acme': ws,
    '/api/workspaces/acme/flows': flows,
    '/api/workspaces/acme/flows/createinvoice': detail,
    '/api/workspaces/acme/flows/getpayment': componentDetail,
    '/api/workspaces/acme/flows/voidinvoice': { ...detail, findings: {}, flow: { ...detail.flow, id: 'voidinvoice', name: 'VoidInvoice', critical: false, steps: detail.flow.steps.slice(0, 1) } },
  })
})

const render = (path = '/w/acme/sequence') => renderAt(<SequencePage />, path, '/w/:workspace/sequence/:flow?')

describe('SequencePage', () => {
  it('defaults to the critical flow and draws participants and steps from the API', async () => {
    render()
    expect(await screen.findByRole('img', { name: /Diagrama de secuencia de Emitir factura: 3 pasos/ })).toBeInTheDocument()
    expect(screen.getByText('Mapa de arquitectura · acme')).toBeInTheDocument()
    expect(screen.getByText(/Flujo «Emitir factura» · cruza 3 repositorios y 1 componente/)).toBeInTheDocument()
    for (const p of ['web-portal', 'api-gateway', 'Kafka']) expect(screen.getAllByText(p).length).toBeGreaterThan(0)
    expect(screen.getByRole('button', { name: /Paso 1: web-portal llama a api-gateway, POST \/v1\/invoices/ })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /Paso 2: api-gateway responde a web-portal, 201 Created/ })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /Paso 3: api-gateway envía un evento a Kafka.*con hallazgos \(alto\)/ })).toBeInTheDocument()
    // Flow metadata: trigger, critical flag, AI name.
    expect(screen.getByText('POST /v1/invoices', { selector: 'code' })).toBeInTheDocument()
    expect(screen.getByText('Flujo crítico')).toBeInTheDocument()
    expect(screen.getByText(/detectado como/)).toBeInTheDocument()
    // The explorer lists every endpoint; the critical one is selected.
    const explorer = screen.getByRole('complementary', { name: 'Explorador de endpoints' })
    expect(within(explorer).getByText('5 endpoints')).toBeInTheDocument()
    expect(within(explorer).getByRole('button', { name: /^POST \/v1\/invoices CreateInvoice · 3 pasos cruza 3 repos crítico$/ })).toHaveAttribute('aria-pressed', 'true')
  })

  it('opens the step with findings by default and shows its evidence', async () => {
    render('/w/acme/sequence/createinvoice')
    const panel = await screen.findByRole('region', { name: 'Evidencia del paso 3' })
    expect(within(panel).getByText('publica factura.emitida')).toBeInTheDocument()
    expect(within(panel).getByText('producer.Send(msg)')).toBeInTheDocument()
    expect(within(panel).getByText('Alto')).toBeInTheDocument()
    expect(within(panel).getByText('Escribe en BD y publica sin outbox')).toBeInTheDocument()
    expect(within(panel).getByRole('button', { name: 'api-gateway/internal/pub.go:9' })).toBeInTheDocument()
  })

  it('selects a step on click and lists the evidence of every step', async () => {
    render('/w/acme/sequence/createinvoice')
    const step2 = await screen.findByRole('button', { name: /Paso 2:/ })
    await userEvent.click(step2)
    const panel = screen.getByRole('region', { name: 'Evidencia del paso 2' })
    expect(within(panel).getByText('Sin hallazgos en este paso.')).toBeInTheDocument()
    expect(within(panel).getByText(/Confianza/)).toHaveTextContent('Confianza media')
    expect(step2).toHaveAttribute('aria-pressed', 'true')
    expect(screen.getByRole('button', { name: 'web-portal/src/api/invoices.ts:18' })).toBeInTheDocument()
  })

  it('navigates to another endpoint from the explorer', async () => {
    render('/w/acme/sequence/createinvoice')
    await userEvent.click(await screen.findByRole('button', { name: /^POST \/v1\/invoices\/\{\}\/void/ }))
    await waitFor(() => expect(screen.getByRole('img', { name: /Diagrama de secuencia de VoidInvoice: 1 paso entre/ })).toBeInTheDocument())
  })

  it('groups endpoints by repo and controller, collapsible', async () => {
    render('/w/acme/sequence/createinvoice')
    const explorer = await screen.findByRole('complementary', { name: 'Explorador de endpoints' })
    const billing = await within(explorer).findByRole('group', { name: 'billing-service, 3 endpoints' })
    const ctrl = within(billing).getByRole('group', { name: 'PaymentsController (billing-service)' })
    expect(within(ctrl).getAllByRole('button', { name: /^GET / }).map((b) => b.getAttribute('aria-label')?.split(' ').slice(0, 2).join(' '))).toEqual(['GET /v1/payments', 'GET /v1/payments/{}'])
    expect(within(billing).getByRole('button', { name: /^EVENTO factura\.emitida/ })).toBeInTheDocument()
    // Label in name (WCAG 2.5.3): the accessible name is exactly the visible text.
    for (const b of within(explorer).getAllByRole('button', { pressed: false })) {
      expect(b.getAttribute('aria-label')).toBe(b.textContent?.replace(/\s+/g, ' ').trim())
    }
    await userEvent.click(within(billing).getByRole('button', { name: /PaymentsController/, expanded: true }))
    expect(within(ctrl).queryByRole('button', { name: /^GET / })).not.toBeInTheDocument()
  })

  it('searches and filters the endpoints', async () => {
    render('/w/acme/sequence/createinvoice')
    const explorer = await screen.findByRole('complementary', { name: 'Explorador de endpoints' })
    await within(explorer).findByText('5 endpoints')
    await userEvent.type(within(explorer).getByRole('searchbox', { name: 'Buscar endpoint' }), 'payments')
    expect(within(explorer).getByText('2 de 5 endpoints')).toBeInTheDocument()
    await userEvent.clear(within(explorer).getByRole('searchbox', { name: 'Buscar endpoint' }))
    await userEvent.selectOptions(within(explorer).getByRole('combobox', { name: 'Método' }), 'POST')
    expect(within(explorer).getByText('2 de 5 endpoints')).toBeInTheDocument()
    await userEvent.selectOptions(within(explorer).getByRole('combobox', { name: 'Método' }), '')
    await userEvent.click(within(explorer).getByRole('checkbox', { name: 'Solo cruzan repos' }))
    expect(within(explorer).getByText('1 de 5 endpoints')).toBeInTheDocument()
    await userEvent.click(within(explorer).getByRole('checkbox', { name: 'Solo cruzan repos' }))
    await userEvent.selectOptions(within(explorer).getByRole('combobox', { name: 'Tipo' }), 'consumer')
    expect(within(explorer).getAllByRole('button', { pressed: false }).filter((b) => b.dataset.endpoint)).toHaveLength(1)
    await userEvent.selectOptions(within(explorer).getByRole('combobox', { name: 'Repositorio' }), 'api-gateway')
    expect(within(explorer).getByText('Ningún endpoint coincide con los filtros.')).toBeInTheDocument()
  })

  it('draws component lifelines of a flow that stays in one repo', async () => {
    render('/w/acme/sequence/getpayment')
    expect(await screen.findByRole('img', { name: /Diagrama de secuencia de GetPayment: 3 pasos y 1 final de error entre Cliente, PaymentsController, PaymentRepository, Postgres/ })).toBeInTheDocument()
    expect(screen.getByText(/en 1 repositorio · 2 componentes internos y 1 componente de infraestructura \(Postgres\)/)).toBeInTheDocument()
    expect(screen.getByText('Controlador · billing-service')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /Paso 2: PaymentsController llama a PaymentRepository, PaymentRepository.Find\(\)/ })).toBeInTheDocument()
    expect(screen.getByText('ASP.NET')).toBeInTheDocument()
    // The error ending: an answer to the caller with the branch that leads to it.
    const user = userEvent.setup()
    await user.click(screen.getByRole('button', { name: /Paso 4: PaymentsController responde con error a Cliente, 404 Not Found · if \(payment == null\)/ }))
    expect(await screen.findByText('Paso 4 · Final de error')).toBeInTheDocument()
  })
})

describe('endpoint explorer model', () => {
  const many: FlowSummary[] = Array.from({ length: MAX_ROWS + 20 }, (_, i) => ({
    id: `f${i}`, name: `h${i}`, detected_name: `h${i}`, ai_named: false, trigger: `GET /r/${i}`, kind: 'http', repos: ['big'], steps: 1, critical: false, confidence: 'alta',
  }))

  it('derives rows from older summaries (trigger only) and from gRPC/cron flows', () => {
    expect(endpointOf(flows[0])).toMatchObject({ method: 'POST', path: '/v1/invoices/{}/void', repo: 'web-portal', group: 'Otros', crossRepos: 0 })
    expect(endpointOf({ ...flows[0], kind: 'grpc', trigger: 'InvoiceService/CreateInvoice · gRPC', method: undefined })).toMatchObject({ method: 'gRPC', path: 'InvoiceService/CreateInvoice' })
    expect(endpointOf({ ...flows[0], kind: 'cron', trigger: 'cron · 0 0 3 * * *' })).toMatchObject({ method: 'CRON', path: '0 0 3 * * *' })
    expect(endpointOf(flows[1]).crossRepos).toBe(3)
  })

  it('filters by text, repo, method, kind and cross-repo, and groups by repo with the critical repo first', () => {
    const eps = flows.map(endpointOf)
    expect(filterEndpoints(eps, { ...emptyFilters, q: 'createinvoice' }).map((e) => e.id)).toEqual(['createinvoice'])
    expect(filterEndpoints(eps, { ...emptyFilters, repo: 'billing-service', method: 'GET' }).map((e) => e.id)).toEqual(['getpayment', 'listpayments'])
    expect(filterEndpoints(eps, { ...emptyFilters, crossOnly: true }).map((e) => e.id)).toEqual(['createinvoice'])
    expect(groupEndpoints(eps).map((g) => g.repo)).toEqual(['api-gateway', 'billing-service', 'web-portal'])
  })

  it(`renders at most ${MAX_ROWS} rows`, async () => {
    mockFetch({
      '/api/me': { id: 1, login: 'dev', name: 'Dev', avatar_url: '', demo: true, has_token: false, scopes: '' },
      '/api/ai/status': { enabled: false, message: 'x', checked: [] },
      '/api/workspaces/acme': { ...ws, flows: [{ id: 'f0', critical: true }] },
      '/api/workspaces/acme/flows': many,
      '/api/workspaces/acme/flows/f0': { ...detail, flow: { ...detail.flow, id: 'f0', name: 'h0' } },
    })
    render('/w/acme/sequence/f0')
    const explorer = await screen.findByRole('complementary', { name: 'Explorador de endpoints' })
    expect(await within(explorer).findByText(`${MAX_ROWS + 20} endpoints`)).toBeInTheDocument()
    expect(within(explorer).getAllByRole('button').filter((b) => b.dataset.endpoint)).toHaveLength(MAX_ROWS)
    expect(within(explorer).getByRole('note')).toHaveTextContent(`Se muestran ${MAX_ROWS} de ${MAX_ROWS + 20}`)
  })
})

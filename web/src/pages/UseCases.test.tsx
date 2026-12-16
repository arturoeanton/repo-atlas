import { afterEach, describe, expect, it, vi } from 'vitest'
import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import UseCasesPage from './UseCases'
import { mockFetch, renderAt } from '../test/utils'
import type { Diagnosis, UseCaseRow } from '../api/types'

const WS = { slug: 'acme', name: 'acme', demo: true, result_id: 1, repos: [] }

const FINDING = {
  id: 'f1', repo: 'invoices-core', rule: 'dual-write', severity: 'alto' as const,
  title: 'Escribe en BD y publica en Kafka sin outbox.',
  evidence: { repo: 'invoices-core', path: 'src/InvoiceService.java', line: 57 },
}

const ROWS: UseCaseRow[] = [
  {
    name: 'CreateInvoice', actor: '', summary: '', ai: false,
    use_case: {
      id: 'uc1', name: 'CreateInvoice', kind: 'http', trigger: 'POST /v1/invoices', repo: 'api-gateway', repos: 2, flow_id: 'createinvoice', tests: 0,
      steps: [
        { n: 1, title: 'CreateInvoice', participant: 'repo:api-gateway', label: 'api-gateway', lang: 'Go', kind: 'repo', failures: [], flow_steps: [1] },
        { n: 2, title: 'issue → validate', participant: 'repo:invoices-core', label: 'invoices-core', lang: 'Java', kind: 'repo', failures: [FINDING], flow_steps: [2] },
      ],
      success: ['201 Created'], errors: ['400 Bad Request', '502 Bad Gateway'],
      evidence: { repo: 'api-gateway', path: 'internal/routes/invoices.go', line: 23 },
    },
  },
  {
    name: 'Recalcular score', actor: 'cron', summary: 'Recalcula el score cada noche.', ai: true,
    use_case: {
      id: 'uc2', name: 'nightly', kind: 'cron', trigger: 'cron · 0 0 3 * * *', repo: 'ml-scoring', repos: 1, tests: null,
      steps: [], success: [], errors: [], evidence: { repo: 'ml-scoring', path: 'app/jobs.py', line: 4 },
    },
  },
]

const DX: Diagnosis = {
  symptom: 'no se cobran', flow_id: 'createinvoice', flow_name: 'POST /v1/invoices', steps: [7, 3], verified: true,
  generated_by: 'reglas', provider_note: 'la IA está desactivada',
  where_to_look: { logs: 'service="billing-service" level=error', metric: 'kafka_consumergroup_lag' },
  hypotheses: [
    { title: 'billing-service no está consumiendo', probability: 'alta', why: 'Es el único consumidor.', verify: 'kafka-consumer-groups --describe', code: { repo: 'billing-service', path: 'Consumers/C.cs', line: 21 }, link: { view: 'sequence', id: 'createinvoice', label: 'Ver paso 7 en la secuencia' } },
    { title: 'El evento nunca se publicó', probability: 'media', why: 'Sin outbox.', verify: 'grep exception', code: null, link: { view: 'theory', label: 'Ver decisión' } },
    { title: 'Estado inconsistente', probability: 'baja', why: 'Transición sin guarda.', verify: '', code: null, link: { view: 'states', id: 'invoice', label: 'Ver estado' } },
  ],
}

function setup() {
  const fetch = mockFetch({
    '/api/me': { id: 1, login: 'demo', name: 'Demo', avatar_url: '', demo: true, has_token: false, scopes: '' },
    '/api/workspaces/acme': WS,
    '/api/workspaces/acme/use-cases': ROWS,
    '/api/workspaces/acme/troubleshoot': DX,
    '/api/ai/status': { enabled: false, message: 'off', checked: [] },
  })
  renderAt(<UseCasesPage />, '/w/acme/use-cases', '/w/:workspace/use-cases')
  return fetch
}

afterEach(() => vi.unstubAllGlobals())

describe('UseCasesPage', () => {
  it('lists use cases and shows the selected one with its steps and failure points', async () => {
    setup()
    const user = userEvent.setup()
    expect(await screen.findByText('Casos de uso (2)')).toBeInTheDocument()
    const detail = screen.getByRole('region', { name: 'CreateInvoice' })
    expect(within(detail).getByText('PASO 1')).toBeInTheDocument()
    expect(within(detail).getByText('PASO 2')).toBeInTheDocument()
    expect(within(detail).getByText('sin fallas conocidas')).toBeInTheDocument()
    expect(within(detail).getByText('400 Bad Request · 502 Bad Gateway')).toBeInTheDocument()
    expect(within(detail).getByText(/ningún test lo cubre/)).toBeInTheDocument()

    const pill = within(detail).getByRole('button', { name: '1 punto de falla' })
    expect(pill).toHaveAttribute('aria-expanded', 'false')
    await user.click(pill)
    const failures = screen.getByRole('region', { name: 'Puntos de falla del paso 2' })
    expect(within(failures).getByText(FINDING.title)).toBeInTheDocument()
    expect(within(failures).getByRole('button', { name: 'invoices-core/src/InvoiceService.java:57' })).toBeInTheDocument()
  })

  it('filters and selects another use case', async () => {
    setup()
    const user = userEvent.setup()
    await screen.findByText('Casos de uso (2)')
    await user.type(screen.getByLabelText('Filtrar casos de uso'), 'score')
    expect(screen.queryByRole('button', { name: /CreateInvoice/ })).not.toBeInTheDocument()
    await user.click(screen.getByRole('button', { name: /Recalcular score/ }))
    const detail = screen.getByRole('region', { name: 'Recalcular score' })
    expect(within(detail).getByText('Recalcula el score cada noche.')).toBeInTheDocument()
    expect(within(detail).getByText(/tests que lo cubren: —/)).toBeInTheDocument()
    expect(within(detail).getByText('Sin pasos detectados para este caso de uso.')).toBeInTheDocument()
  })

  it('diagnoses a symptom and renders hypotheses with links', async () => {
    const fetch = setup()
    const user = userEvent.setup()
    await screen.findByText('Casos de uso (2)')
    const btn = screen.getByRole('button', { name: 'Diagnosticar' })
    expect(btn).toBeDisabled()
    await user.type(screen.getByLabelText('Describe el síntoma, pega un error o un trace id'), 'no se cobran')
    await user.click(btn)
    expect(await screen.findByText('3 hipótesis, ordenadas por probabilidad')).toBeInTheDocument()
    expect(screen.getByText('Flujo afectado: POST /v1/invoices, pasos 3 y 7')).toBeInTheDocument()
    expect(screen.getByText('Probabilidad alta')).toBeInTheDocument()
    expect(screen.getByText('Probabilidad media')).toBeInTheDocument()
    expect(screen.getByText('kafka-consumer-groups --describe')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Ver paso 7 en la secuencia' })).toHaveAttribute('href', '/w/acme/sequence/createinvoice')
    expect(screen.getByRole('link', { name: 'Ver decisión' })).toHaveAttribute('href', '/w/acme/theory')
    expect(screen.getByRole('link', { name: 'Ver estado' })).toHaveAttribute('href', '/w/acme/states/invoice')
    expect(screen.getByText('Dónde mirar')).toBeInTheDocument()
    expect(screen.getByText('kafka_consumergroup_lag')).toBeInTheDocument()
    expect(screen.queryByText('Configuración')).not.toBeInTheDocument()
    expect(screen.getByText(/Generado por reglas/)).toBeInTheDocument()
    const call = (fetch.mock.calls as unknown as [string, RequestInit?][]).find(([u]) => u === '/api/workspaces/acme/troubleshoot')
    expect(JSON.parse(String(call?.[1]?.body))).toEqual({ symptom: 'no se cobran' })
  })
})

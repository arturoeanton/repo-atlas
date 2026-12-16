import { screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it } from 'vitest'
import { mockFetch, renderAt } from '../test/utils'
import type { MachineDetail, MachineSummary } from '../api/types'
import StatesPage from './States'
import { layoutMachine } from './states/layout'

const ws = { slug: 'acme', name: 'acme', demo: true, result_id: 7, repos: [], languages: ['Java'], flows: [], machines: [{ id: 'core:sm:InvoiceStatus', name: 'InvoiceStatus' }] }
const machines: MachineSummary[] = [
  { id: 'core:sm:InvoiceStatus', name: 'InvoiceStatus', entity: 'Invoice', repo: 'invoices-core', states: 4, transitions: 4, alerts: 2 },
  { id: 'billing:sm:PaymentState', name: 'PaymentState', entity: 'Payment', repo: 'billing-service', states: 2, transitions: 1, alerts: 0 },
]
const ev = (path: string, line: number) => ({ repo: 'invoices-core', path, line })
const detail: MachineDetail = {
  repo: 'invoices-core', lang: 'Java',
  machine: {
    id: 'core:sm:InvoiceStatus', name: 'InvoiceStatus', entity: 'Invoice', repo: 'invoices-core', evidence: ev('src/InvoiceStatus.java', 3),
    dominant_file: 'src/service/InvoiceService.java',
    states: [
      { name: 'DRAFT', initial: true, tested: true },
      { name: 'ISSUED', tested: true },
      { name: 'PAID', final: true, tested: true },
      { name: 'REJECTED', tested: false },
    ],
    transitions: [
      { from: 'DRAFT', to: 'ISSUED', trigger: 'issue', guarded: true, dominant: true, confidence: 'alta', evidence: ev('src/service/InvoiceService.java', 56) },
      { from: 'ISSUED', to: 'PAID', trigger: 'markPaid', guarded: true, dominant: true, confidence: 'alta', evidence: ev('src/service/InvoiceService.java', 65) },
      { from: 'DRAFT', to: 'REJECTED', trigger: 'validate', guarded: true, dominant: true, confidence: 'alta', evidence: ev('src/service/InvoiceService.java', 29) },
      { from: 'ISSUED', to: 'DRAFT', trigger: 'reopenBroken', guarded: false, dominant: false, confidence: 'media', evidence: ev('src/jobs/InvoiceRepairJob.java', 23) },
    ],
    alerts: [
      { id: 'a1', repo: 'invoices-core', rule: 'state-off-pattern', severity: 'alto', title: 'Transición ISSUED → DRAFT en reopenBroken() no encaja con el patrón dominante', evidence: ev('src/jobs/InvoiceRepairJob.java', 23) },
      { id: 'a2', repo: 'invoices-core', rule: 'state-untested', severity: 'medio', title: 'El estado REJECTED no tiene pruebas que lo cubran.', evidence: { repo: 'invoices-core', path: 'src/test/InvoiceStatusTest.java' } },
    ],
  },
}

beforeEach(() => {
  localStorage.clear()
  mockFetch({
    '/api/me': { id: 1, login: 'dev', name: 'Dev', avatar_url: '', demo: true, has_token: false, scopes: '' },
    '/api/ai/status': { enabled: false, message: 'x', checked: [] },
    '/api/workspaces/acme': ws,
    '/api/workspaces/acme/topology': { nodes: [], edges: [] },
    '/api/workspaces/acme/state-machines': machines,
    '/api/workspaces/acme/state-machines/core%3Asm%3AInvoiceStatus': detail,
  })
})

const render = (path = '/w/acme/states') => renderAt(<StatesPage />, path, '/w/:workspace/states/:machine?')

describe('StatesPage', () => {
  it('defaults to the first machine and draws its states and transitions', async () => {
    render()
    expect(await screen.findByRole('img', { name: /Máquina de estados InvoiceStatus: 4 estados y 4 transiciones; 1 fuera del patrón dominante/ })).toBeInTheDocument()
    expect(screen.getByText(/Entidad «Invoice» · enum InvoiceStatus en invoices-core/)).toBeInTheDocument()
    expect(screen.getByText('4 estados · 4 transiciones')).toBeInTheDocument()
    expect(screen.getByRole('img', { name: 'Estado inicial' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /^De DRAFT a ISSUED al issue\(\)$/ })).toBeInTheDocument()
    // Off-pattern + unguarded transition is announced as such.
    expect(screen.getByRole('button', { name: 'De ISSUED a DRAFT al reopenBroken() (fuera del patrón dominante), sin guardia' })).toBeInTheDocument()
    // Untested and final states are marked.
    expect(within(document.querySelector('[data-state="REJECTED"]') as HTMLElement).getByText('sin tests')).toBeInTheDocument()
    expect(within(document.querySelector('[data-state="PAID"]') as HTMLElement).getByText('final')).toBeInTheDocument()
  })

  it('lists machines, alerts and the transitions table with evidence', async () => {
    render('/w/acme/states/core:sm:InvoiceStatus')
    expect(await screen.findByText('Máquinas de estado detectadas (2)')).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /Invoice.*InvoiceStatus · invoices-core/ })).toHaveAttribute('aria-pressed', 'true')
    const alerts = await screen.findByRole('list', { name: 'Alertas' })
    expect(within(alerts).getByText('Alto')).toBeInTheDocument()
    expect(within(alerts).getByText('Medio')).toBeInTheDocument()
    expect(within(alerts).getByRole('button', { name: 'InvoiceStatusTest.java' })).toBeInTheDocument()
    const table = screen.getByRole('table')
    expect(within(table).getAllByRole('row')).toHaveLength(5)
    expect(within(table).getByText('fuera de patrón')).toBeInTheDocument()
    expect(within(table).getByRole('button', { name: 'InvoiceService.java:56' })).toBeInTheDocument()
    expect(within(table).getByText('No')).toBeInTheDocument()
  })

  it('selects a transition from the table and highlights its label in the diagram', async () => {
    render('/w/acme/states/core:sm:InvoiceStatus')
    await userEvent.click(await screen.findByRole('button', { name: /Ver en el diagrama: ISSUED → PAID/ }))
    expect(screen.getByRole('button', { name: /^De ISSUED a PAID al markPaid\(\)$/ })).toHaveAttribute('aria-pressed', 'true')
  })
})

describe('layoutMachine', () => {
  it('puts the main lifecycle on the first row and branches below their predecessor', () => {
    const l = layoutMachine(detail.machine)
    expect(['DRAFT', 'ISSUED', 'PAID'].map((n) => [l.states[n].row, l.states[n].col])).toEqual([[0, 0], [0, 1], [0, 2]])
    expect([l.states.REJECTED.row, l.states.REJECTED.col]).toEqual([1, 0])
    expect(l.edges).toHaveLength(4)
    expect(l.initial).toBeDefined()
  })
})

describe('StatesPage · SQL e IA', () => {
  const sqlDetail: MachineDetail = {
    repo: 'svc', lang: 'Go',
    machine: {
      id: 'svc:sm:sql:jobs.status', name: 'jobs.status', entity: 'jobs', repo: 'svc', source: 'sql', evidence: ev('migrations/1.sql', 3),
      ai: { provider: 'agy', added: 1 },
      states: [{ name: 'pending', initial: true, tested: true }, { name: 'running', tested: true }, { name: 'deleted', final: true, tested: false }],
      transitions: [
        { from: 'pending', to: 'running', trigger: 'Start', guarded: true, dominant: true, confidence: 'alta', evidence: ev('jobs.go', 10) },
        { from: '*', to: 'deleted', trigger: 'Delete', guarded: false, dominant: true, confidence: 'media', evidence: ev('jobs.go', 20) },
        { from: 'running', to: 'pending', trigger: 'Requeue', guarded: true, dominant: true, confidence: 'baja', evidence: ev('jobs.go', 30), ai: true, note: 'Reencola si falla' },
      ],
      alerts: [],
    },
  }

  it('draws «cualquier estado» for unguarded writes and marks AI transitions', async () => {
    mockFetch({
      '/api/me': { id: 1, login: 'dev', name: 'Dev', avatar_url: '', demo: true, has_token: false, scopes: '' },
      '/api/ai/status': { enabled: true, provider: 'agy', message: '', checked: [] },
      '/api/workspaces/acme': ws,
      '/api/workspaces/acme/topology': { nodes: [], edges: [] },
      '/api/workspaces/acme/state-machines': [{ id: 'svc:sm:sql:jobs.status', name: 'jobs.status', entity: 'jobs', repo: 'svc', states: 3, transitions: 3, alerts: 0, source: 'sql', ai: true }],
      '/api/workspaces/acme/state-machines/ai': { gap_files: 2, dynamic: 1, ai: { provider: 'agy', model: 'g', generated_at: '2026-12-16T00:00:00Z', added: 1, rejected: 2 } },
      '/api/workspaces/acme/state-machines/svc%3Asm%3Asql%3Ajobs.status': sqlDetail,
    })
    render('/w/acme/states/svc%3Asm%3Asql%3Ajobs.status')
    expect(await screen.findByText(/Entidad «jobs» · columna jobs.status \(SQL\) en svc/)).toBeInTheDocument()
    expect(screen.getByText('cualquier estado', { selector: '[data-state="*"]' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /^De cualquier estado a deleted al Delete\(\), sin guardia$/ })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: /^De running a pending al Requeue\(\), inferida por IA$/ })).toBeInTheDocument()
    expect(screen.getByText('Reencola si falla')).toBeInTheDocument()
    // Completed: a compact note, no call to action.
    expect(screen.getByRole('status')).toHaveTextContent(/La IA agregó 1 transición, comprobada contra el código.*descartó 2 que no se pudieron comprobar/)
    expect(screen.queryByRole('button', { name: /Completar con IA/ })).not.toBeInTheDocument()
  })

  it('offers «Completar con IA» when the code changes states no machine explains, even with no machines', async () => {
    mockFetch({
      '/api/me': { id: 1, login: 'dev', name: 'Dev', avatar_url: '', demo: true, has_token: false, scopes: '' },
      '/api/ai/status': { enabled: true, provider: 'agy', message: '', checked: [] },
      '/api/workspaces/acme': { ...ws, machines: [] },
      '/api/workspaces/acme/topology': { nodes: [], edges: [] },
      '/api/workspaces/acme/state-machines': [],
      '/api/workspaces/acme/state-machines/ai': { gap_files: 3, dynamic: 0, gaps: [{ repo: 'svc', path: 'login.go', line: 4, why: '3 escrituras o comparaciones de estado sin máquina' }] },
    })
    render()
    expect(await screen.findByText(/No se detectaron máquinas de estado/)).toBeInTheDocument()
    const box = await screen.findByRole('region', { name: 'Completar con IA' })
    expect(within(box).getByText(/3 archivos cambian estados con texto en el código/)).toBeInTheDocument()
    expect(within(box).getByText(/3 escrituras o comparaciones/)).toBeInTheDocument()
    expect(within(box).getByRole('button', { name: /Completar con IA/ })).toBeEnabled()
  })
})

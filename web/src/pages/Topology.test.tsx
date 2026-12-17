import { useEffect } from 'react'
import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeAll, beforeEach, describe, expect, it } from 'vitest'
import { mockFetch, renderAt } from '../test/utils'
import { useHighlights } from '../components/Highlight'
import type { FlowSummary, Topology } from '../api/types'
import TopologyPage, { defaultNode } from './Topology'
import { layoutTopology } from './topology/layoutTopology'
import { EdgeInspector } from './topology/TopologyInspector'

// React Flow needs these browser APIs, missing in jsdom.
beforeAll(() => {
  class RO { observe() {} unobserve() {} disconnect() {} }
  globalThis.ResizeObserver ??= RO as unknown as typeof ResizeObserver
  class DM { m22 = 1; constructor() {} }
  ;(globalThis as { DOMMatrixReadOnly?: unknown }).DOMMatrixReadOnly ??= DM
})

const ws = {
  slug: 'acme', name: 'acme', demo: true, result_id: 3, languages: ['Go', 'Java'],
  repos: [], flows: [{ id: 'createinvoice', critical: true }], machines: [{ id: 'invoices-core:sm:InvoiceStatus', name: 'InvoiceStatus' }],
}
const ev = (repo: string, path: string, line?: number) => ({ repo, path, line })
const topo: Topology = {
  nodes: [
    { id: 'repo:api-gateway', kind: 'repo', label: 'api-gateway', repo: 'api-gateway', lang: 'Go', runtime: 'Go 1.23', subtitle: 'Go · 5 rutas', owners: ['@acme/plataforma'], inputs: ['HTTP desde web-portal'], outputs: ['gRPC a invoices-core'], evidence: [ev('api-gateway', 'internal/routes/invoices.go', 23)], findings: [] },
    {
      id: 'repo:invoices-core', kind: 'repo', label: 'invoices-core', repo: 'invoices-core', lang: 'Java', runtime: 'Java 21', subtitle: 'Java · Spring', owners: ['@acme/facturacion'],
      inputs: ['gRPC desde api-gateway'], outputs: ['Kafka · factura.emitida'],
      evidence: [ev('invoices-core', 'src/grpc/InvoiceGrpcService.java', 20), ev('invoices-core', 'deploy/k8s/invoices.yaml')],
      findings: [
        { id: 'f1', repo: 'invoices-core', rule: 'dual-write', severity: 'alto', title: 'Escribe en BD y publica sin outbox.', evidence: ev('invoices-core', 'src/service/InvoiceService.java', 77) },
        { id: 'f2', repo: 'invoices-core', rule: 'no-timeout', severity: 'medio', title: 'Cliente sin deadline.', evidence: ev('invoices-core', 'src/client/Client.java', 9) },
      ],
    },
    { id: 'repo:shared-contracts', kind: 'repo', label: 'shared-contracts', repo: 'shared-contracts', lang: 'Protobuf', subtitle: 'Protobuf · 2 .proto', inputs: [], outputs: [], evidence: [], findings: [] },
    { id: 'infra:kafka', kind: 'infra', label: 'Kafka', subtitle: '1 tópico', topics: ['factura.emitida'], inputs: ['Kafka · factura.emitida'], outputs: [], evidence: [], findings: [] },
  ],
  edges: [
    { id: 'e1', from: 'repo:api-gateway', to: 'repo:invoices-core', kind: 'sync', protocol: 'gRPC', label: 'gRPC', routes: ['InvoiceService/CreateInvoice'], confidence: 'alta', evidence: [ev('api-gateway', 'internal/clients/clients.go', 16)] },
    { id: 'e2', from: 'repo:invoices-core', to: 'infra:kafka', kind: 'async', protocol: 'Kafka', label: 'publica', topics: ['factura.emitida'], confidence: 'alta', evidence: [] },
    { id: 'e3', from: 'repo:api-gateway', to: 'repo:shared-contracts', kind: 'dep', protocol: 'código', label: 'importa .proto', confidence: 'alta', evidence: [] },
  ],
}
const flows: FlowSummary[] = [
  { id: 'getpayment', name: 'GetPayment', detected_name: 'GetPayment', ai_named: false, trigger: '', kind: 'http', repos: ['billing-service'], steps: 2, critical: false, confidence: 'alta' },
  { id: 'createinvoice', name: 'CreateInvoice', detected_name: 'CreateInvoice', ai_named: false, trigger: '', kind: 'http', repos: ['web-portal', 'api-gateway', 'invoices-core'], steps: 6, critical: true, confidence: 'alta' },
]

beforeEach(() => {
  localStorage.clear()
  mockFetch({
    '/api/me': { id: 1, login: 'dev', name: 'Dev', avatar_url: '', demo: true, has_token: false, scopes: '' },
    '/api/ai/status': { enabled: false, message: 'IA desactivada', checked: [] },
    '/api/workspaces/acme': ws,
    '/api/workspaces/acme/topology': topo,
    '/api/workspaces/acme/flows': flows,
  })
})

function SetHighlights() {
  const { setHighlights } = useHighlights()
  useEffect(() => { setHighlights([{ ids: ['repo:shared-contracts'], role: 'source' }, { ids: ['repo:api-gateway', 'repo:invoices-core'], role: 'affected' }]) }, [setHighlights])
  return null
}

const inspector = async (name: string) => screen.findByRole('complementary', { name: `Detalle de ${name}` })

describe('TopologyPage', () => {
  it('selects the node with most findings and shows its inputs, outputs, owners, evidence and findings', async () => {
    renderAt(<TopologyPage />, '/w/acme/topology', '/w/:workspace/topology')
    const panel = await inspector('invoices-core')
    const q = within(panel)
    expect(q.getByText('Seleccionado')).toBeInTheDocument()
    expect(q.getByRole('heading', { name: 'invoices-core' })).toBeInTheDocument()
    expect(q.getByText('Java 21 · Spring')).toBeInTheDocument()
    expect(q.getByText('gRPC desde api-gateway')).toBeInTheDocument()
    expect(q.getByText('factura.emitida').tagName).toBe('CODE')
    expect(q.getByText('@acme/facturacion')).toBeInTheDocument()
    expect(q.getByRole('button', { name: 'InvoiceGrpcService.java:20' })).toBeInTheDocument()
    expect(q.getByRole('button', { name: 'deploy/k8s/invoices.yaml' })).toBeInTheDocument()
    expect(q.getByText('Hallazgos (2)')).toBeInTheDocument()
    expect(q.getByText('Alto')).toBeInTheDocument()
    expect(q.getByText('Escribe en BD y publica sin outbox.')).toBeInTheDocument()
    expect(q.getByRole('button', { name: 'InvoiceService.java:77' })).toBeInTheDocument()
    // Links to the critical flow that involves the repo and to its state machine.
    expect(q.getByRole('link', { name: 'Ver secuencia' })).toHaveAttribute('href', '/w/acme/sequence/createinvoice')
    expect(q.getByRole('link', { name: 'Ver estados' })).toHaveAttribute('href', '/w/acme/states/invoices-core%3Asm%3AInvoiceStatus')
    expect(screen.getByText('4 nodos · 3 conexiones')).toBeInTheDocument()
    expect(screen.getByText('Dependencia de código')).toBeInTheDocument()
  })

  it('opens the cited file from a finding', async () => {
    const fetch = mockFetch({
      '/api/me': { id: 1, login: 'dev', name: 'Dev', avatar_url: '', demo: true, has_token: false, scopes: '' },
      '/api/workspaces/acme': ws,
      '/api/workspaces/acme/topology': topo,
      '/api/workspaces/acme/flows': flows,
      '/api/files': { repo: 'invoices-core', path: 'src/service/InvoiceService.java', commit_sha: 'abc', start: 1, end: 1, total: 1, lines: ['class InvoiceService {}'] },
    })
    renderAt(<TopologyPage />, '/w/acme/topology', '/w/:workspace/topology')
    const panel = await inspector('invoices-core')
    await userEvent.click(within(panel).getByRole('button', { name: 'InvoiceService.java:77' }))
    expect(await screen.findByRole('dialog', { name: 'invoices-core/src/service/InvoiceService.java' })).toBeInTheDocument()
    expect(fetch.mock.calls.some(([u]) => String(u).startsWith('/api/files?repo=invoices-core&path=src%2Fservice%2FInvoiceService.java'))).toBe(true)
  })

  it('selects another node from the map', async () => {
    const { container } = renderAt(<TopologyPage />, '/w/acme/topology', '/w/:workspace/topology')
    await inspector('invoices-core')
    let node: Element | null = null
    await waitFor(() => { node = container.querySelector('.react-flow__node[data-id="infra:kafka"]'); expect(node).not.toBeNull() })
    fireEvent.click(node!)
    const panel = await inspector('Kafka')
    expect(within(panel).getByText('Tópicos')).toBeInTheDocument()
    expect(within(panel).getByText('Hallazgos (0)')).toBeInTheDocument()
    expect(within(panel).getByText('Sin hallazgos en este nodo.')).toBeInTheDocument()
  })

  it('shows the agent highlights and their legend', async () => {
    const { container } = renderAt(<><SetHighlights /><TopologyPage /></>, '/w/acme/topology', '/w/:workspace/topology')
    expect(await screen.findByText('3 nodos resaltados por el agente')).toBeInTheDocument()
    expect(screen.getByText('Origen del cambio')).toBeInTheDocument()
    expect(screen.getByText('Afectado')).toBeInTheDocument()
    expect(screen.queryByText('Síncrono')).not.toBeInTheDocument()
    await waitFor(() => expect(container.querySelector('.react-flow__node[data-id="repo:shared-contracts"] .gv-node.is-source')).not.toBeNull())
    expect(container.querySelector('.react-flow__node[data-id="repo:api-gateway"] .gv-node.is-affected')).not.toBeNull()
    expect(container.querySelector('.react-flow__node[data-id="infra:kafka"] .gv-node.is-dimmed')).not.toBeNull()
    await userEvent.click(screen.getByRole('button', { name: 'Quitar resaltado' }))
    expect(await screen.findByText('4 nodos · 3 conexiones')).toBeInTheDocument()
  })
})

describe('topology layout', () => {
  it('defaults to the node with most findings', () => {
    expect(defaultNode(topo)).toBe('repo:invoices-core')
    expect(defaultNode({ nodes: [topo.nodes[3]!, topo.nodes[0]!].map((n) => ({ ...n, findings: [] })), edges: [] })).toBe('repo:api-gateway')
  })

  it('places services left to right, infra on the right and a code-only library under its dependent', async () => {
    const { boxes, routes } = await layoutTopology(topo)
    const b = (id: string) => boxes.get(id)!
    expect(b('repo:api-gateway').x).toBeLessThan(b('repo:invoices-core').x)
    expect(b('repo:invoices-core').x).toBeLessThan(b('infra:kafka').x)
    expect(b('repo:shared-contracts').x).toBe(b('repo:api-gateway').x)
    expect(b('repo:shared-contracts').y).toBeGreaterThan(b('repo:api-gateway').y)
    expect(routes.get('e1')?.points.length).toBeGreaterThan(1)
  })
})

describe('EdgeInspector', () => {
  it('says where an address of medium confidence comes from', () => {
    const nodes = new Map(topo.nodes.map((n) => [n.id, n]))
    const edge = { ...topo.edges[0]!, protocol: 'HTTP', confidence: 'media' as const, notes: ['dirección tomada del valor por defecto de ORDERS_URL'] }
    renderAt(<EdgeInspector edge={edge} nodes={nodes} slug="acme" ws={ws as never} onBack={() => {}} />, '/w/acme/topology', '/w/:workspace/topology')
    const panel = screen.getByRole('complementary', { name: /Conexión de api-gateway a invoices-core/ })
    expect(within(panel).getByText('Media')).toBeInTheDocument()
    expect(within(panel).getByText('dirección tomada del valor por defecto de ORDERS_URL')).toBeInTheDocument()
  })
})

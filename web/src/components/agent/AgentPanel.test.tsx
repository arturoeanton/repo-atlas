import { afterEach, describe, expect, it, vi } from 'vitest'
import { act, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router-dom'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { FileViewerProvider } from '../FileViewer'
import { HighlightProvider, useHighlights } from '../Highlight'
import { AgentPanel, type AgentPanelProps } from './AgentPanel'

const ENABLED = { enabled: true, provider: 'agy', model: 'gemini-2.5-pro', message: 'ok', checked: [] }
const DISABLED = { enabled: false, message: 'Sin proveedor de IA: configura agy o LM Studio.', checked: [] }

const sse = (events: Record<string, unknown>[]) =>
  events.map((e) => `event: ${e.type}\ndata: ${JSON.stringify(e)}\n\n`).join('')

const ANSWER = 'El campo 7 es `tax_breakdown`. Lo usan **4 repos**:\n\n- billing-service falla [billing-service/src/InvoiceIssuedConsumer.cs:31]\n- gateway [node:repo:api-gateway]\n- inventado [ghost/x.go:3]'

function streamOf(text: string, opts: { hold?: boolean } = {}, signal?: AbortSignal | null) {
  const enc = new TextEncoder()
  return new ReadableStream<Uint8Array>({
    start(c) {
      // split in two chunks mid-event to exercise buffering
      const mid = Math.floor(text.length / 2)
      c.enqueue(enc.encode(text.slice(0, mid)))
      c.enqueue(enc.encode(text.slice(mid)))
      if (!opts.hold) c.close()
      // like a real fetch body: aborting the request errors the pending read
      signal?.addEventListener('abort', () => c.error(new DOMException('Aborted', 'AbortError')))
    },
  })
}

function mockApi(status: unknown, agentBody?: string, opts: { hold?: boolean } = {}) {
  const calls: { url: string; body?: unknown }[] = []
  const fn = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = typeof input === 'string' ? input : input.toString()
    calls.push({ url, body: init?.body ? JSON.parse(String(init.body)) : undefined })
    if (url.startsWith('/api/ai/status')) return new Response(JSON.stringify(status), { status: 200, headers: { 'Content-Type': 'application/json' } })
    if (url.endsWith('/agent')) {
      const stream = streamOf(agentBody ?? '', opts, init?.signal)
      return new Response(stream, { status: 200, headers: { 'Content-Type': 'text/event-stream' } })
    }
    return new Response(JSON.stringify({ error: 'no mock' }), { status: 404 })
  })
  vi.stubGlobal('fetch', fn)
  return calls
}

function HighlightProbe() {
  const { highlights } = useHighlights()
  return <output data-testid="hl">{JSON.stringify(highlights)}</output>
}

function setup(props: Partial<AgentPanelProps> = {}) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  const onClose = vi.fn()
  render(
    <QueryClientProvider client={qc}>
      <MemoryRouter>
        <FileViewerProvider>
          <HighlightProvider>
            <AgentPanel workspace="acme" view="topology" node="repo:shared-contracts" commit="4d81c0e9a1b2" onClose={onClose} {...props} />
            <HighlightProbe />
          </HighlightProvider>
        </FileViewerProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  )
  return { onClose }
}

const DONE = {
  type: 'done', answer: ANSWER, verified: true, cached: false,
  citations: [{ repo: 'billing-service', path: 'services/billing/src/InvoiceIssuedConsumer.cs', line_start: 31, line_end: 31 }, { node_id: 'repo:api-gateway' }],
  steps: [], highlights: [{ ids: ['repo:shared-contracts'], role: 'source' }, { ids: ['repo:billing-service'], role: 'affected' }],
}

afterEach(() => { vi.unstubAllGlobals() })

describe('AgentPanel', () => {
  it('shows header, context and disabled state when AI is off', async () => {
    mockApi(DISABLED)
    const { onClose } = setup()
    expect(screen.getByText('Agente de arquitectura')).toBeInTheDocument()
    expect(screen.getByText('Solo lectura · responde con citas al código')).toBeInTheDocument()
    expect(screen.getByText('Topología · acme')).toBeInTheDocument()
    expect(screen.getByText('shared-contracts')).toBeInTheDocument()
    expect(screen.getByText('· commit 4d81c0e')).toBeInTheDocument()
    expect(await screen.findByText('El agente no está disponible')).toBeInTheDocument()
    expect(screen.getByText(DISABLED.message)).toBeInTheDocument()
    expect(screen.getByLabelText('Pregunta al agente')).toBeDisabled()
    expect(screen.getByRole('button', { name: 'Enviar' })).toBeDisabled()
    await userEvent.click(screen.getByRole('button', { name: 'Ocultar el agente' }))
    expect(onClose).toHaveBeenCalled()
  })

  it('streams steps, answer, citations and highlights', async () => {
    const body = sse([
      { type: 'status', provider: 'agy', model: 'gemini-2.5-pro' },
      { type: 'step', step: { tool: 'query_graph', summary: 'consumidores de invoice.proto → 4 repos' } },
      { type: 'step', step: { tool: 'read_file', summary: 'InvoiceIssuedConsumer.cs:20-45' } },
      { type: 'highlight', highlight: { ids: ['repo:shared-contracts'], role: 'source' } },
      { type: 'delta', text: ANSWER.slice(0, 20) },
      { type: 'delta', text: ANSWER.slice(20) },
      DONE,
    ])
    const calls = mockApi(ENABLED, body)
    setup()
    expect(await screen.findByText('agy · gemini-2.5-pro')).toBeInTheDocument()
    // suggestion uses the selected node label
    expect(screen.getByRole('button', { name: '¿Qué se rompe si cambio shared-contracts?' })).toBeInTheDocument()

    const box = screen.getByLabelText('Pregunta al agente')
    await userEvent.type(box, '¿Qué se rompe si renombro el campo 7?{Enter}')

    expect(await screen.findByText('2 consultas al análisis')).toBeInTheDocument()
    expect(screen.getByText('query_graph · consumidores de invoice.proto → 4 repos')).toBeInTheDocument()
    await screen.findByText('Verificado · 2 citas')
    expect(screen.getByText('tax_breakdown').tagName).toBe('CODE')
    expect(screen.getByText('4 repos').tagName).toBe('B')
    // file citation → CodeRef with the full validated path
    const ref = screen.getByRole('button', { name: 'InvoiceIssuedConsumer.cs:31' })
    expect(ref).toHaveAttribute('title', 'billing-service/services/billing/src/InvoiceIssuedConsumer.cs:31')
    // node citation → chip; unvalidated citation is not clickable
    const nodeChip = screen.getByRole('button', { name: 'api-gateway' })
    expect(screen.queryByRole('button', { name: 'x.go:3' })).toBeNull()
    expect(screen.getByText('x.go:3')).toHaveAttribute('title', expect.stringContaining('no verificada'))
    expect(screen.queryByText('no verificado')).toBeNull()

    // highlights from done
    expect(JSON.parse(screen.getByTestId('hl').textContent!)).toEqual(DONE.highlights)
    await userEvent.click(nodeChip)
    expect(JSON.parse(screen.getByTestId('hl').textContent!)).toEqual([{ ids: ['repo:api-gateway'], role: 'source' }])
    await userEvent.click(screen.getByRole('button', { name: 'Limpiar resaltado' }))
    expect(screen.getByTestId('hl').textContent).toBe('[]')
    expect(screen.getByRole('link', { name: 'Ver impacto como secuencia' })).toHaveAttribute('href', '/w/acme/sequence')

    const req = calls.find((c) => c.url === '/api/workspaces/acme/agent')!.body as Record<string, unknown>
    expect(req).toEqual({ message: '¿Qué se rompe si renombro el campo 7?', context: { view: 'topology', node: 'repo:shared-contracts', commit: '4d81c0e9a1b2' }, history: [] })
    expect(screen.getByText('Seguir preguntando')).toBeInTheDocument()

    // follow-up sends previous turn as history
    await userEvent.click(screen.getByRole('button', { name: '¿De qué depende shared-contracts?' }))
    await waitFor(() => expect(calls.filter((c) => c.url.endsWith('/agent'))).toHaveLength(2))
    const req2 = calls.filter((c) => c.url.endsWith('/agent'))[1].body as { history: unknown[] }
    expect(req2.history).toEqual([{ role: 'user', content: '¿Qué se rompe si renombro el campo 7?' }, { role: 'assistant', content: ANSWER }])
  })

  it('marks unverified answers', async () => {
    mockApi(ENABLED, sse([{ type: 'delta', text: 'Creo que depende de Kafka.' }, { type: 'done', answer: 'Creo que depende de Kafka.', citations: [], verified: false, steps: [], highlights: [] }]))
    setup({ view: 'states', node: undefined, machine: 'Invoice' })
    await screen.findByText('Estados · acme')
    fireEvent.change(screen.getByLabelText('Pregunta al agente'), { target: { value: 'hola' } })
    await userEvent.click(screen.getByRole('button', { name: 'Enviar' }))
    expect(await screen.findByText('no verificado')).toBeInTheDocument()
    expect(screen.getByText('Creo que depende de Kafka.')).toBeInTheDocument()
  })

  it('shows stream errors and supports cancel', async () => {
    mockApi(ENABLED, sse([{ type: 'step', step: { tool: 'query_graph', summary: 'x' } }]), { hold: true })
    setup()
    const box = await screen.findByLabelText('Pregunta al agente')
    await waitFor(() => expect(box).not.toBeDisabled())
    fireEvent.change(box, { target: { value: 'larga' } })
    fireEvent.keyDown(box, { key: 'Enter' })
    expect(await screen.findByText(/^1 consulta al análisis/)).toBeInTheDocument()
    const stop = screen.getByRole('button', { name: 'Detener respuesta' })
    await act(async () => { stop.click() })
    expect(await screen.findByText('Respuesta cancelada.')).toBeInTheDocument()
    expect(within(screen.getByRole('complementary')).getByRole('button', { name: 'Enviar' })).toBeInTheDocument()
  })

  it('shows the error event message', async () => {
    mockApi(ENABLED, sse([{ type: 'error', message: 'El proveedor de IA (agy) falló: timeout' }]))
    setup()
    const box = await screen.findByLabelText('Pregunta al agente')
    await waitFor(() => expect(box).not.toBeDisabled())
    fireEvent.change(box, { target: { value: 'hola' } })
    fireEvent.keyDown(box, { key: 'Enter' })
    expect(await screen.findByRole('alert')).toHaveTextContent('timeout')
  })
})

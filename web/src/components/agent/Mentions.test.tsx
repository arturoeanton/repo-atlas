import { afterEach, describe, expect, it, vi } from 'vitest'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router-dom'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { FileViewerProvider } from '../FileViewer'
import { HighlightProvider } from '../Highlight'
import { AgentPanel } from './AgentPanel'
import { liveMentions, mentionTrigger } from './MentionInput'

const ITEMS = [
  { kind: 'table', id: 'postgres:invoices', label: 'invoices', detail: 'tabla' },
  { kind: 'endpoint', id: 'billing:POST /invoices', label: 'POST /invoices', detail: 'CreateInvoice', repo: 'billing' },
  { kind: 'file', id: 'billing:internal/invoice/service.go', label: 'service.go', detail: 'internal/invoice/service.go', repo: 'billing' },
]

function mockApi() {
  const calls: { url: string; body?: unknown }[] = []
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = typeof input === 'string' ? input : input.toString()
    calls.push({ url, body: init?.body ? JSON.parse(String(init.body)) : undefined })
    const json = (v: unknown) => new Response(JSON.stringify(v), { status: 200, headers: { 'Content-Type': 'application/json' } })
    if (url.startsWith('/api/ai/status')) return json({ enabled: true, provider: 'agy', model: 'g', message: '', checked: [] })
    if (url.includes('/mentions')) {
      const q = new URL(url, 'http://x').searchParams.get('q') ?? ''
      return json({ items: ITEMS.filter((i) => i.label.toLowerCase().includes(q.toLowerCase())) })
    }
    if (url.endsWith('/agent')) return new Response('event: done\ndata: {"type":"done","answer":"ok","verified":true}\n\n', { status: 200, headers: { 'Content-Type': 'text/event-stream' } })
    return json({})
  }))
  return calls
}

function setup() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  render(
    <QueryClientProvider client={qc}><MemoryRouter><FileViewerProvider><HighlightProvider>
      <AgentPanel workspace="acme" view="data" />
    </HighlightProvider></FileViewerProvider></MemoryRouter></QueryClientProvider>,
  )
}

afterEach(() => vi.unstubAllGlobals())

describe('mentionTrigger', () => {
  it('opens on @ at a word start and not inside e-mails', () => {
    expect(mentionTrigger('qué hace @inv', 13)).toEqual({ start: 9, query: 'inv' })
    expect(mentionTrigger('@', 1)).toEqual({ start: 0, query: '' })
    expect(mentionTrigger('escribe a ana@corp.com', 22)).toBeNull()
    expect(mentionTrigger('@invoices y algo', 16)).toBeNull() // a space closed it
    expect(mentionTrigger('mira @POST /inv', 15)).toEqual({ start: 5, query: 'POST /inv' }) // routes keep going
  })
  it('keeps only mentions still in the text', () => {
    const ms = [{ kind: 'table' as const, id: 't', label: 'invoices' }, { kind: 'repo' as const, id: 'r', label: 'billing' }]
    expect(liveMentions('qué guarda @invoices', ms).map((m) => m.id)).toEqual(['t'])
  })
})

describe('«@» en el chat', () => {
  it('suggests real references, picks with the keyboard and sends their exact ids', async () => {
    const calls = mockApi()
    setup()
    const box = await screen.findByRole('combobox', { name: 'Pregunta al agente' })
    await waitFor(() => expect(box).toBeEnabled())
    await userEvent.type(box, '¿Quién escribe en @inv')
    const list = await screen.findByRole('listbox', { name: 'Referencias' })
    await within(list).findByRole('option', { name: /invoices.*Tabla/ })
    expect(box).toHaveAttribute('aria-expanded', 'true')
    expect(within(list).getAllByRole('option')[0]).toHaveAttribute('aria-selected', 'true')
    await userEvent.keyboard('{ArrowDown}')
    expect(within(list).getAllByRole('option')[1]).toHaveAttribute('aria-selected', 'true')
    await userEvent.keyboard('{ArrowUp}{Enter}')
    expect(box).toHaveValue('¿Quién escribe en @invoices ')
    expect(screen.queryByRole('listbox')).not.toBeInTheDocument()
    await userEvent.type(box, 'y desde dónde?{Enter}')
    await waitFor(() => expect(calls.some((c) => c.url.endsWith('/agent'))).toBe(true))
    const sent = calls.find((c) => c.url.endsWith('/agent'))!.body as { message: string; mentions: unknown }
    expect(sent.message).toBe('¿Quién escribe en @invoices y desde dónde?')
    expect(sent.mentions).toEqual([{ kind: 'table', id: 'postgres:invoices' }])
    // The question bubble shows the reference as a pill.
    expect(await screen.findByText('@invoices', { selector: '.agent-q-mention' })).toBeInTheDocument()
  })

  it('Esc closes the list without sending, and a removed mention is not sent', async () => {
    const calls = mockApi()
    setup()
    const box = await screen.findByRole('combobox', { name: 'Pregunta al agente' })
    await waitFor(() => expect(box).toBeEnabled())
    await userEvent.type(box, '@serv')
    await screen.findByRole('option', { name: /service\.go/ })
    await userEvent.keyboard('{Escape}')
    expect(screen.queryByRole('listbox')).not.toBeInTheDocument()
    expect(calls.some((c) => c.url.endsWith('/agent'))).toBe(false)
    await userEvent.clear(box)
    await userEvent.click(screen.getByRole('button', { name: 'Agregar una referencia con @' }))
    expect(box).toHaveValue('@')
    await userEvent.type(box, 'POST')
    await userEvent.click(await screen.findByRole('option', { name: /POST \/invoices/ }))
    await userEvent.clear(box)
    await userEvent.type(box, 'sin referencias{Enter}')
    await waitFor(() => expect(calls.some((c) => c.url.endsWith('/agent'))).toBe(true))
    expect((calls.find((c) => c.url.endsWith('/agent'))!.body as { mentions?: unknown }).mentions).toBeUndefined()
  })
})

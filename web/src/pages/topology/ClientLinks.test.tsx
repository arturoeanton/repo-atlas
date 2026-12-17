import { describe, expect, it, vi, beforeEach } from 'vitest'
import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { FlowSummary, GraphNode, TopologyClient } from '../../api/types'
import { ClientLinks } from './ClientLinks'

const node = (repo: string): GraphNode => ({ id: `repo:${repo}`, kind: 'repo', label: repo, repo, subtitle: '', inputs: [], outputs: [], evidence: [], findings: [] })
const client: TopologyClient = {
  repo: 'catalog', type: 'IRepositoryClient', package: 'Acme.Library.Contracts', methods: ['QueryAsync'], calls: 118,
  evidence: [{ repo: 'catalog', path: 'Controllers/A.cs', line: 73 }],
  suggest: { repo: 'DataGateway', key: 'DataGateway:BaseUri', evidence: { repo: 'catalog', path: 'appsettings.json', snippet: 'DataGateway:BaseUri = http://localhost:3003' } },
}

const wrap = (ui: React.ReactNode) => render(<QueryClientProvider client={new QueryClient()}>{ui}</QueryClientProvider>)

describe('ClientLinks', () => {
  beforeEach(() => { vi.restoreAllMocks() })

  it('shows the suggestion with its reason and confirms it', async () => {
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockResolvedValue(new Response('{"ok":true}', { status: 200 }))
    wrap(<ClientLinks slug="w" clients={[client]} repos={[node('catalog'), node('DataGateway')]} canEdit />)
    expect(screen.getByText(/no se dibuja como acceso a una base de datos/)).toBeTruthy()
    expect(screen.getByText('DataGateway:BaseUri = http://localhost:3003')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: 'Confirmar' }))
    await waitFor(() => expect(fetchMock).toHaveBeenCalled())
    const [url, init] = fetchMock.mock.calls[0]!
    expect(url).toBe('/api/workspaces/w/links')
    expect(JSON.parse(String((init as RequestInit).body))).toEqual({ from: 'catalog', client: 'IRepositoryClient', to: 'DataGateway', entry: '' })
  })

  it('does not offer to confirm to someone who cannot edit', () => {
    wrap(<ClientLinks slug="w" clients={[client]} repos={[node('DataGateway')]} canEdit={false} />)
    expect(screen.queryByRole('button', { name: 'Confirmar' })).toBeNull()
    expect(screen.getByText(/Solo el dueño/)).toBeTruthy()
  })

  it('shows a declared target and who declared it', () => {
    wrap(<ClientLinks slug="w" clients={[{ ...client, suggest: undefined, target: 'DataGateway', target_by: 'ana' }]} repos={[node('DataGateway')]} canEdit />)
    expect(screen.getByText('DataGateway')).toBeTruthy()
    expect(screen.getByText(/declarado por ana/)).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Quitar' })).toBeTruthy()
  })

  const flow = (repo: string, trigger: string): FlowSummary => ({ id: repo + trigger, name: trigger, detected_name: trigger, ai_named: false, trigger, kind: 'http', repos: [repo], steps: 1, critical: false, confidence: 'alta', repo })

  it('lets the owner say which endpoint of the target receives the calls', async () => {
    const fetchMock = vi.spyOn(globalThis, 'fetch').mockResolvedValue(new Response('{"ok":true}', { status: 200 }))
    wrap(<ClientLinks slug="w" clients={[{ ...client, suggest: undefined, target: 'DataGateway', target_by: 'código' }]} repos={[node('DataGateway')]} canEdit
      flows={[flow('DataGateway', 'POST /data/{name}'), flow('DataGateway', 'GET /health'), flow('catalog', 'GET /products')]} />)
    expect(screen.getByText(/la secuencia sigue dentro de ese servicio/)).toBeTruthy()
    const select = screen.getByRole('combobox') as HTMLSelectElement
    expect([...select.options].map((o) => o.value)).toEqual(['', 'GET /health', 'POST /data/{name}'])
    fireEvent.change(select, { target: { value: 'POST /data/{name}' } })
    fireEvent.click(screen.getByRole('button', { name: 'Guardar' }))
    await waitFor(() => expect(fetchMock).toHaveBeenCalled())
    expect(JSON.parse(String((fetchMock.mock.calls[0]![1] as RequestInit).body))).toEqual({ from: 'catalog', client: 'IRepositoryClient', to: 'DataGateway', entry: 'POST /data/{name}' })
  })

  it('shows the declared endpoint, and the one learned from another repo', () => {
    wrap(<ClientLinks slug="w" clients={[{ ...client, suggest: undefined, target: 'DataGateway', target_by: 'código', target_entry: 'POST /data/{name}', learned_from: 'billing' }]} repos={[node('DataGateway')]} canEdit />)
    expect(screen.getByText('POST /data/{name}')).toBeTruthy()
    expect(screen.getByText(/aprendido de billing/)).toBeTruthy()
    expect(screen.queryByRole('combobox')).toBeNull()
  })
})

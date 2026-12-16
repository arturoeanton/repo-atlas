import { describe, expect, it, vi, beforeEach } from 'vitest'
import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { GraphNode, TopologyClient } from '../../api/types'
import { ClientLinks } from './ClientLinks'

const node = (repo: string): GraphNode => ({ id: `repo:${repo}`, kind: 'repo', label: repo, repo, subtitle: '', inputs: [], outputs: [], evidence: [], findings: [] })
const client: TopologyClient = {
  repo: 'catalog', type: 'IRepositoryClient', package: 'Siigo.Library.Contracts', methods: ['QueryAsync'], calls: 118,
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
    expect(JSON.parse(String((init as RequestInit).body))).toEqual({ from: 'catalog', client: 'IRepositoryClient', to: 'DataGateway' })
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
})

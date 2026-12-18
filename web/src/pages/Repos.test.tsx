import { afterEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Route, Routes } from 'react-router-dom'
import { mockFetch, renderAt } from '../test/utils'
import type { ReposResponse, RepoRow } from '../api/types'
import ReposPage from './Repos'
import { healthTone, langLabels } from './repos/RepoRowView'

const row = (over: Partial<RepoRow>): RepoRow => ({
  id: 1, full_name: 'acme/x', owner: 'acme', name: 'x', description: '', private: true, languages: [], analyzed_at: null,
  health: null, critical_findings: 0, demo: false, pushed_at: null, ...over,
})

const fixture: ReposResponse = {
  repos: [
    row({ id: 1, full_name: 'acme/api-gateway', name: 'api-gateway', description: 'Entrada pública', languages: ['Go'], runtime: 'Go 1.23', kind: 'service', kind_label: 'Servicio', analyzed_at: new Date(Date.now() - 2 * 3600e3).toISOString(), health: 91, workspace: 'acme' }),
    row({ id: 2, full_name: 'acme/billing', name: 'billing', languages: ['C#'], runtime: '.NET 8', kind: 'service', kind_label: 'Servicio', analyzed_at: new Date().toISOString(), health: 68, critical_findings: 2, workspace: 'acme' }),
    row({ id: 3, full_name: 'acme/platform', name: 'platform', languages: ['TypeScript', 'Go'], kind: 'monorepo', kind_label: 'Monorepo · 10 paquetes', analyzed_at: new Date().toISOString(), health: 77, workspace: 'acme' }),
    row({ id: 4, full_name: 'acme/design-tokens', name: 'design-tokens', private: false, languages: ['JavaScript'] }),
  ],
  total: 11, orgs: ['acme', 'labs'], analyzed: 3, monorepos: 1, monorepo_tools: ['Turborepo', 'go.work'],
  languages: ['C#', 'Go', 'JavaScript', 'TypeScript'], critical_findings: 2, critical_repos: 1, synced_at: null,
}
const me = { id: 1, login: 'octo', name: 'Octo', avatar_url: '', demo: false, has_token: true, scopes: 'repo' }

const ui = (
  <Routes>
    <Route path="/repos" element={<ReposPage />} />
    <Route path="/w/:ws/topology" element={<div>pantalla topología</div>} />
  </Routes>
)

afterEach(() => { vi.unstubAllGlobals() })

describe('ReposPage', () => {
  it('renders indicators and rows from the API', async () => {
    mockFetch({ '/api/me': me, '/api/repos': fixture })
    renderAt(ui, '/repos', '/*')
    expect(await screen.findByText('3 / 11')).toBeInTheDocument()
    expect(screen.getByText('8 pendientes')).toBeInTheDocument()
    expect(screen.getByText('Turborepo, go.work')).toBeInTheDocument()
    expect(screen.getByText('C#, Go, JavaScript, TypeScript')).toBeInTheDocument()
    expect(screen.getByText('en 1 repositorio')).toBeInTheDocument()
    expect(screen.getByText(/octo · 11 repos en 2 organizaciones · sin sincronizar/)).toBeInTheDocument()

    const rows = screen.getAllByRole('row').slice(1)
    expect(rows).toHaveLength(4)
    const gw = within(rows[0]!)
    expect(gw.getByText('acme/api-gateway')).toBeInTheDocument()
    expect(gw.getByText('Go 1.23')).toBeInTheDocument()
    expect(gw.getByText('91')).toHaveClass('repo-health', 'good')
    expect(gw.getByText('hace 2 h')).toBeInTheDocument()
    expect(gw.getByRole('link', { name: /Ver mapa/ })).toHaveAttribute('href', '/w/acme/topology')
    expect(within(rows[1]!).getByText('C# · .NET 8')).toBeInTheDocument()
    expect(within(rows[1]!).getByText('68')).toHaveClass('poor')
    expect(within(rows[2]!).getByRole('link', { name: /Ver mapa/ })).toHaveAttribute('href', '/r/platform/packages?ws=acme')

    const unanalyzed = within(rows[3]!)
    expect(unanalyzed.getByText('Sin analizar')).toBeInTheDocument()
    expect(unanalyzed.getByText('Público')).toBeInTheDocument()
    expect(unanalyzed.getAllByText('—').length).toBeGreaterThanOrEqual(2) // tipo y salud
    expect(unanalyzed.getByRole('button', { name: 'Analizar acme/design-tokens' })).toBeInTheDocument()
  })

  it('counts the selection in the analyze button and starts an analysis', async () => {
    const fn = mockFetch({ '/api/me': me, '/api/repos': fixture, '/api/analyses': { id: 9, workspace: 'mi-ws' } })
    renderAt(ui, '/repos', '/*')
    await screen.findByText('3 / 11')
    const btn = screen.getByRole('button', { name: 'Analizar seleccionados (0)' })
    expect(btn).toBeDisabled()
    await userEvent.click(screen.getByLabelText('Seleccionar acme/billing'))
    await userEvent.click(screen.getByLabelText('Seleccionar acme/design-tokens'))
    const go = screen.getByRole('button', { name: 'Analizar seleccionados (2)' })
    expect(go).toBeEnabled()
    await userEvent.click(screen.getByLabelText('Seleccionar todos'))
    expect(screen.getByRole('button', { name: 'Analizar seleccionados (4)' })).toBeInTheDocument()
    await userEvent.click(screen.getByLabelText('Seleccionar todos'))
    expect(screen.getByRole('button', { name: 'Analizar seleccionados (0)' })).toBeInTheDocument()

    await userEvent.click(screen.getByLabelText('Seleccionar acme/api-gateway'))
    await userEvent.click(screen.getByRole('button', { name: 'Analizar seleccionados (1)' }))
    expect(await screen.findByText('pantalla topología')).toBeInTheDocument()
    const call = fn.mock.calls.find(([u]) => String(u) === '/api/analyses')!
    expect(JSON.parse(String((call as unknown as [string, RequestInit])[1].body))).toEqual({ repo_ids: [1] })
  })

  it('imports a repo list: selects the matches and reports the rest', async () => {
    mockFetch({ '/api/me': me, '/api/repos': fixture })
    renderAt(ui, '/repos', '/*')
    await screen.findByText('3 / 11')
    await userEvent.click(screen.getByLabelText('Seleccionar acme/design-tokens')) // replaced by the import
    const file = new File(['https://github.com/acme/billing\nACME/API-GATEWAY.git\nacme/no-existe: nota\n'], 'lista.txt', { type: 'text/plain' })
    await userEvent.upload(screen.getByLabelText('Archivo con la lista de repositorios'), file)

    const dlg = await screen.findByRole('dialog', { name: 'Importación terminada' })
    expect(dlg).toHaveTextContent('Encontrados: 2')
    expect(dlg).toHaveTextContent('No encontrados: 1')
    expect(within(within(dlg).getByRole('list', { name: 'No encontrados' })).getAllByRole('listitem').map((li) => li.textContent)).toEqual(['acme/no-existe'])
    await userEvent.click(within(dlg).getByRole('button', { name: 'Aceptar' }))
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()

    expect(screen.getByRole('button', { name: 'Analizar seleccionados (2)' })).toBeEnabled()
    expect(screen.getByLabelText('Seleccionar acme/billing')).toBeChecked()
    expect(screen.getByLabelText('Seleccionar acme/api-gateway')).toBeChecked()
    expect(screen.getByLabelText('Seleccionar acme/design-tokens')).not.toBeChecked()
  })

  it('passes filters to the API and reads ?q= from the URL', async () => {
    const fn = mockFetch({ '/api/me': me, '/api/repos': fixture })
    renderAt(ui, '/repos?q=billing', '/*')
    await screen.findByText('3 / 11')
    expect(fn.mock.calls.some(([u]) => String(u) === '/api/repos?q=billing')).toBe(true)
    expect(screen.getByRole('searchbox', { name: 'Filtrar repositorios' })).toHaveValue('billing')
    await userEvent.click(screen.getByRole('button', { name: 'Privados' }))
    await waitFor(() => expect(fn.mock.calls.some(([u]) => String(u).includes('visibility=private'))).toBe(true))
    expect(screen.getByRole('button', { name: 'Privados' })).toHaveAttribute('aria-pressed', 'true')
    await userEvent.selectOptions(screen.getByLabelText('Organización'), 'labs')
    await waitFor(() => expect(fn.mock.calls.some(([u]) => String(u).includes('org=labs'))).toBe(true))
  })

  it('paginates client-side', async () => {
    const many = { ...fixture, repos: Array.from({ length: 10 }, (_, i) => row({ id: i + 1, full_name: `acme/r${i}`, name: `r${i}` })) }
    mockFetch({ '/api/me': me, '/api/repos': many })
    renderAt(ui, '/repos', '/*')
    expect(await screen.findByText(/Mostrando 8 de 10/)).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Cargar más' }))
    expect(screen.getByText(/Mostrando 10 de 10/)).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Cargar más' })).not.toBeInTheDocument()
  })

  it('shows the sync error inline', async () => {
    vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      if (url === '/api/me') return new Response(JSON.stringify(me))
      if (url === '/api/repos/sync') return new Response(JSON.stringify({ error: 'la sesión no tiene token de GitHub' }), { status: 400 })
      if (url.startsWith('/api/repos')) return new Response(JSON.stringify(fixture))
      return new Response('{}', { status: 404 })
    }))
    renderAt(ui, '/repos', '/*')
    await screen.findByText('3 / 11')
    await userEvent.click(screen.getByRole('button', { name: 'Sincronizar' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('la sesión no tiene token de GitHub')
  })

  it('disables sync for sessions without a GitHub token', async () => {
    mockFetch({ '/api/me': { ...me, demo: true, has_token: false }, '/api/repos': fixture })
    renderAt(ui, '/repos', '/*')
    await screen.findByText('3 / 11')
    expect(screen.getByRole('button', { name: 'Sincronizar' })).toBeDisabled()
    expect(screen.getByText(/sincronización no disponible/)).toBeInTheDocument()
  })
})

describe('helpers', () => {
  it('health thresholds', () => {
    expect([90, 85, 84, 70, 69].map(healthTone)).toEqual(['good', 'good', 'fair', 'fair', 'poor'])
  })
  it('runtime is attached to its language', () => {
    expect(langLabels(['Java'], 'Java 21')).toEqual(['Java 21'])
    expect(langLabels(['C#'], '.NET 8')).toEqual(['C# · .NET 8'])
    expect(langLabels(['Protobuf'], 'Go 1.23')).toEqual(['Protobuf'])
    expect(langLabels(['Python'])).toEqual(['Python'])
  })
})

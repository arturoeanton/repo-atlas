import { afterEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import SummaryPage from './Summary'
import { mockFetch, renderAt } from '../test/utils'
import type { RepoSummary, SummaryAI, SummaryCard } from '../api/types'

const repoInfo = (id: number, name: string) => ({ id, name, full_name: `acme/${name}`, commit_sha: 'abc', kind: 'service', monorepo: false, owners: [] })
const WS = { slug: 'acme', name: 'acme', demo: true, result_id: 1, languages: ['Go'], repos: [repoInfo(1, 'goscim')] }

const s = (text: string, verified = true) => {
  const cites = [...text.matchAll(/\[([\w.-]+)\/([^\]\s:]+):(\d+)\]/g)].map((m) => ({ repo: m[1], path: m[2], line_start: Number(m[3]) }))
  return { text, verified, citations: cites }
}

const card = (repo = 'goscim'): SummaryCard => ({
  repo, commit_sha: 'abc', kind: 'backend', kind_label: 'Servicio backend', kind_reason: 'expone rutas HTTP',
  kind_evidence: { repo, path: 'main.go', line: 129 },
  languages: [{ name: 'Go', lines: 24000, pct: 100 }], runtime: 'Go 1.26',
  frameworks: [{ label: 'gin', category: 'web', evidence: { repo, path: 'go.mod', line: 11 } }],
  run: [{ label: 'Binario Go `goscim`', category: 'runtime', evidence: { repo, path: 'main.go', line: 39 } }],
  entry_files: [{ label: 'scim/router.go', detail: '17 rutas', category: 'entry', evidence: { repo, path: 'scim/router.go', line: 27 } }],
  exposes: { http: 86, grpc: 0, consumers: 0, crons: 0, cli: 0, resources: [], services: [], topics: [], jobs: [], commands: [] },
  depends_on: [
    { kind: 'db', name: 'SQLite', target: 'infra:sqlite', evidence: { repo, path: 'scim/store_sqlite.go', line: 65 } },
    { kind: 'repo', name: 'billing', target: 'repo:billing', evidence: { repo, path: 'client.go', line: 3 } },
  ],
  vocabulary: [{ term: 'tenants', sources: ['ruta'], count: 28, evidence: { repo, path: 'scim/config.go', line: 119 } }],
  license: { label: 'MIT', evidence: { repo, path: 'LICENSE', line: 1 } },
  stats: { loc: 24133, files: 102, test_files: 46, has_tests: true, endpoints: 86, tables: 3 },
  start_reading: [{ path: 'main.go', line: 39, why: 'Punto de entrada: aquí arranca el proceso.' }],
  text: {
    headline: s(`${repo} es un servicio backend en Go (gin) que expone 86 rutas HTTP [${repo}/main.go:129].`),
    what_it_does: [s(`Expone 86 rutas HTTP [${repo}/scim/config.go:119].`)],
    how_it_works: [s(`Arranca en \`main.go\` [${repo}/main.go:39].`)],
    main_capabilities: [s(`\`/tenants\`: 28 rutas [${repo}/scim/config.go:119].`)],
    tech: 'Go 1.26 · gin · SQLite',
    start_reading: [{ path: 'main.go', line: 39, why: 'Punto de entrada: aquí arranca el proceso.' }],
    glossary: [{ term: 'tenants', meaning: 'Aparece como recurso HTTP [goscim/scim/config.go:119].', verified: true, citations: [{ repo: 'goscim', path: 'scim/config.go', line_start: 119 }] }],
  },
})

const AI: SummaryAI = {
  headline: s('goscim es un servidor SCIM 2.0 en Go para aprovisionar usuarios y grupos [goscim/README.md:9].'),
  what_it_does: [s('Expone una API SCIM 2.0 para aprovisionar usuarios desde Entra ID u Okta [goscim/README.md:86].'), s('Guarda los recursos en cualquier lado.', false)],
  how_it_works: [s('Las peticiones entran por gin en scim/router.go [goscim/scim/router.go:22].')],
  main_capabilities: [1, 2, 3, 4, 5].map((n) => s(`Capacidad ${n} [goscim/scim/op_bulk.go:${n}].`)),
  tech: 'Go 1.26 · gin',
  start_reading: [{ path: 'scim/router.go', why: 'Configura el router.' }],
  glossary: [{ term: 'Bulk', meaning: 'Operaciones en lote [goscim/scim/op_bulk.go:73].', verified: true, citations: [{ repo: 'goscim', path: 'scim/op_bulk.go', line_start: 73 }] }],
  provider: 'agy', model: 'Gemini', generated_at: '2026-12-16T00:00:00Z', verified_ratio: 0.92, dropped_citations: 1,
}

const AI_OFF = { enabled: false, message: 'IA desactivada: no hay ningún proveedor disponible.', checked: [] }
const AI_ON = { enabled: true, provider: 'agy', message: 'ok', checked: [] }

function setup(rows: RepoSummary[], ai: unknown = AI_OFF, ws: unknown = WS) {
  const routes: Record<string, unknown> = {
    '/api/me': { id: 1, login: 'demo', name: 'Demo', avatar_url: '', demo: true, has_token: false, scopes: '' },
    '/api/workspaces/acme': ws,
    '/api/workspaces/acme/summary': rows,
    '/api/ai/status': ai,
  }
  const fetch = mockFetch(routes)
  renderAt(<SummaryPage />, '/w/acme/summary', '/w/:workspace/summary')
  return { routes, fetch }
}

afterEach(() => vi.unstubAllGlobals())

describe('SummaryPage', () => {
  it('renders the deterministic summary when there is no AI', async () => {
    setup([{ repo: 'goscim', card: card(), ai: null, status: 'unavailable', note: 'IA desactivada: se muestra el resumen determinista.' }])
    const art = await screen.findByRole('article', { name: 'goscim' })
    expect(within(art).getByText('Servicio backend')).toBeInTheDocument()
    expect(within(art).getByText('Go 1.26')).toBeInTheDocument()
    expect(within(art).getByText(/es un servicio backend en Go \(gin\) que expone 86 rutas HTTP/)).toBeInTheDocument()
    // citations are clickable (open the file viewer)
    expect(within(art).getByRole('button', { name: 'main.go:129' })).toBeInTheDocument()
    expect(within(art).getByText('Resumen determinista (sin IA)')).toBeInTheDocument()
    expect(within(art).getByText('IA desactivada: se muestra el resumen determinista.')).toBeInTheDocument()
    // dependencies link to Datos / Topología
    expect(within(art).getByRole('link', { name: /SQLite/ })).toHaveAttribute('href', '/w/acme/data')
    expect(within(art).getByRole('link', { name: /billing/ })).toHaveAttribute('href', '/w/acme/topology')
    // stats footer
    const stats = within(art).getByRole('list', { name: 'Tamaño' })
    expect(stats).toHaveTextContent('24.133 líneas')
    expect(stats).toHaveTextContent('86 endpoints')
    expect(stats).toHaveTextContent('tests sí')
    const regen = within(art).getByRole('button', { name: /Regenerar con IA/ })
    await waitFor(() => expect(regen).toBeDisabled())
  })

  it('prefers the AI summary, flags unverified sentences and collapses long lists', async () => {
    setup([{ repo: 'goscim', card: card(), ai: AI, status: 'ready' }], AI_ON)
    const art = await screen.findByRole('article', { name: 'goscim' })
    expect(within(art).getByText(/servidor SCIM 2.0 en Go para aprovisionar usuarios y grupos/)).toBeInTheDocument()
    expect(within(art).getByRole('button', { name: 'README.md:9' })).toBeInTheDocument()
    expect(within(art).getAllByText('no verificado')).toHaveLength(1)
    expect(within(art).getByText('Redactado con IA · agy · 92 % de frases verificadas')).toBeInTheDocument()
    expect(within(art).queryByText(/es un servicio backend en Go/)).not.toBeInTheDocument()
    // 5 capabilities: 4 shown, the rest collapsed
    expect(within(art).queryByText(/Capacidad 5/)).not.toBeInTheDocument()
    await userEvent.setup().click(within(art).getByRole('button', { name: 'Ver 1 más' }))
    expect(within(art).getByText(/Capacidad 5/)).toBeInTheDocument()
    expect(within(art).getByRole('button', { name: 'scim/router.go' })).toBeInTheDocument()
  })

  it('shows a skeleton while pending and polls until the AI summary is ready', async () => {
    const { routes } = setup([{ repo: 'goscim', card: card(), ai: null, status: 'pending' }], AI_ON)
    const art = await screen.findByRole('article', { name: 'goscim' })
    expect(within(art).getByText('Generando resumen…')).toBeInTheDocument()
    expect(art).toHaveAttribute('aria-busy', 'true')
    expect(within(art).queryByText(/es un servicio backend/)).not.toBeInTheDocument()
    routes['/api/workspaces/acme/summary'] = [{ repo: 'goscim', card: card(), ai: AI, status: 'ready' }]
    expect(await within(art).findByText(/servidor SCIM 2.0 en Go/, undefined, { timeout: 6000 })).toBeInTheDocument()
    expect(within(art).queryByText('Generando resumen…')).not.toBeInTheDocument()
  }, 10000)

  it('regenerates with a POST and goes back to pending', async () => {
    const { routes, fetch } = setup([{ repo: 'goscim', card: card(), ai: AI, status: 'ready' }], AI_ON)
    const user = userEvent.setup()
    const art = await screen.findByRole('article', { name: 'goscim' })
    const regen = within(art).getByRole('button', { name: /Regenerar con IA/ })
    await waitFor(() => expect(regen).toBeEnabled())
    routes['/api/workspaces/acme/summary/goscim/generate'] = { repo: 'goscim', status: 'pending' }
    routes['/api/workspaces/acme/summary'] = [{ repo: 'goscim', card: card(), ai: AI, status: 'pending' }]
    await user.click(regen)
    expect(await within(art).findByText('Regenerando con IA…')).toBeInTheDocument()
    const calls = fetch.mock.calls as unknown as [string, RequestInit?][]
    expect(calls.some(([u, init]) => u === '/api/workspaces/acme/summary/goscim/generate' && init?.method === 'POST')).toBe(true)
    expect(within(art).getByRole('button', { name: /Regenerar con IA/ })).toBeDisabled()
  })

  it('lists several repos in a grid', async () => {
    const ws = { ...WS, repos: [repoInfo(1, 'goscim'), repoInfo(2, 'tienda-py')] }
    const { container } = { container: document.body }
    setup([
      { repo: 'goscim', card: card('goscim'), ai: AI, status: 'ready' },
      { repo: 'tienda-py', card: card('tienda-py'), ai: null, status: 'unavailable' },
    ], AI_OFF, ws)
    expect(await screen.findAllByRole('article')).toHaveLength(2)
    expect(container.querySelector('.sum-grid.multi')).not.toBeNull()
    expect(screen.getByText('Qué hace cada repositorio, para entenderlo en 30 segundos · 2 repositorios')).toBeInTheDocument()
    expect(within(screen.getByRole('article', { name: 'tienda-py' })).getByText(/tienda-py es un servicio backend/)).toBeInTheDocument()
  })
})

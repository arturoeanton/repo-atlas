import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeAll, beforeEach, describe, expect, it } from 'vitest'
import { mockFetch, renderAt } from '../test/utils'
import type { Monorepo, PackagesResponse } from '../api/types'
import PackagesPage from './Packages'
import { layoutPackages } from './packages/layoutPackages'

// React Flow needs these browser APIs, missing in jsdom.
beforeAll(() => {
  class RO { observe() {} unobserve() {} disconnect() {} }
  globalThis.ResizeObserver ??= RO as unknown as typeof ResizeObserver
  class DM { m22 = 1; constructor() {} }
  ;(globalThis as { DOMMatrixReadOnly?: unknown }).DOMMatrixReadOnly ??= DM
})

const ws = { slug: 'acme', name: 'acme', demo: true, result_id: 3, languages: ['Go', 'TypeScript'], repos: [], flows: [], machines: [] }
const R = 'platform-monorepo'
const pkg = (id: string, layer: string, lang: string, framework?: string) => ({ id, name: `@acme/${id.split('/')[1]}`, dir: id, lang, layer, framework, manifest: `${id}/package.json` })
const mono: Monorepo = {
  tools: ['go.work', 'pnpm', 'Turborepo'],
  tool_files: ['go.work', 'pnpm-workspace.yaml', 'turbo.json'],
  packages: [
    pkg('apps/admin', 'apps', 'TypeScript', 'React · Vite'),
    pkg('apps/web', 'apps', 'TypeScript', 'Next.js 15'),
    pkg('libs/go-common', 'go.work', 'Go', 'Go · módulo'),
    pkg('packages/auth', 'packages', 'TypeScript'),
    pkg('packages/legacy-utils', 'packages', 'TypeScript'),
    pkg('packages/ui', 'packages', 'TypeScript', 'React'),
    pkg('services/notifier', 'go.work', 'Go', 'Go · módulo'),
    pkg('services/worker', 'go.work', 'Go', 'Go · módulo'),
  ],
  edges: [
    { from: 'apps/admin', to: 'packages/auth', declared: true, imported: true, violation: true, evidence: [{ repo: R, path: 'apps/admin/src/session.ts', line: 1 }] },
    { from: 'apps/web', to: 'packages/ui', declared: true, imported: true, evidence: [{ repo: R, path: 'apps/web/app/page.tsx', line: 1 }] },
    { from: 'services/notifier', to: 'libs/go-common', declared: true, imported: true },
    { from: 'services/worker', to: 'libs/go-common', declared: true, imported: true },
  ],
  cycles: null,
  orphans: ['packages/legacy-utils'],
  violations: [{ id: 'v1', repo: R, rule: 'boundary-violation', severity: 'medio', title: 'apps/admin importa una ruta interna de packages/auth en lugar de su API pública.', node_id: 'apps/admin', evidence: { repo: R, path: 'apps/admin/src/session.ts', line: 1 } }],
  findings: [
    { id: 'v1', repo: R, rule: 'boundary-violation', severity: 'medio', title: 'apps/admin importa una ruta interna de packages/auth en lugar de su API pública.', node_id: 'apps/admin', evidence: { repo: R, path: 'apps/admin/src/session.ts', line: 1 } },
    { id: 'o1', repo: R, rule: 'orphan-package', severity: 'medio', title: 'packages/legacy-utils no lo importa ningún paquete.', node_id: 'packages/legacy-utils', evidence: { repo: R, path: 'packages/legacy-utils/package.json' } },
  ],
  languages: [{ name: 'TypeScript', files: 10, lines: 45, pct: 56.2 }, { name: 'Go', files: 3, lines: 35, pct: 43.7 }],
  layers: [{ id: 'apps', label: 'apps/', detail: 'pnpm · turbo' }, { id: 'go.work', label: 'go.work', detail: 'módulos Go' }, { id: 'packages', label: 'packages/', detail: 'librerías TS' }],
}
const resp = (monorepo: Monorepo | null, name = R): PackagesResponse => ({
  repo: { id: 5, name, full_name: `acme/${name}` }, commit_sha: 'abc', analyzed_at: new Date().toISOString(), kind: monorepo ? 'monorepo' : 'service', monorepo, inventory: { languages: [] },
})

beforeEach(() => {
  localStorage.clear()
  mockFetch({
    '/api/me': { id: 1, login: 'dev', name: 'Dev', avatar_url: '', demo: true, has_token: false, scopes: '' },
    '/api/ai/status': { enabled: false, message: 'IA desactivada', checked: [] },
    '/api/workspaces/acme': ws,
    [`/api/repos/${R}/packages`]: resp(mono),
    '/api/repos/api-gateway/packages': resp(null, 'api-gateway'),
  })
})

const render = (repo = R) => renderAt(<PackagesPage />, `/r/${repo}/packages?ws=acme`, '/r/:repo/packages')

describe('PackagesPage', () => {
  it('shows the detected workspace, counters, orphans, violations and findings', async () => {
    render()
    const panel = await screen.findByRole('complementary', { name: 'Resumen del monorepo' })
    const q = within(panel)
    expect(q.getByText('Workspace detectado')).toBeInTheDocument()
    for (const f of ['go.work', 'pnpm-workspace.yaml', 'turbo.json']) expect(q.getByText(f)).toBeInTheDocument()
    expect(q.getByText('TypeScript 56 %')).toBeInTheDocument()
    const row = (label: string) => q.getByText(label).parentElement!
    expect(row('Paquetes')).toHaveTextContent('8')
    expect(row('Ciclos de dependencia')).toHaveTextContent('0')
    expect(row('Paquetes huérfanos')).toHaveTextContent('1')
    expect(row('Límites violados')).toHaveTextContent('1')
    expect(q.getByText('apps/admin importa una ruta interna de packages/auth en lugar de su API pública.')).toBeInTheDocument()
    expect(q.getByText('packages/legacy-utils no lo importa ningún paquete.')).toBeInTheDocument()
    expect(q.getByRole('button', { name: 'session.ts:1' })).toBeInTheDocument()
    expect(q.getByRole('link', { name: 'Ver topología de servicios' })).toHaveAttribute('href', '/w/acme/topology')
    expect(screen.getByText('8 paquetes · 4 dependencias internas')).toBeInTheDocument()
    expect(screen.getByText('Límite violado')).toBeInTheDocument()
    expect(screen.getByText('Monorepo · go.work + pnpm + Turborepo · 8 paquetes · análisis hace un momento')).toBeInTheDocument()
  })

  it('selects an orphan package and shows its detail', async () => {
    render()
    const panel = await screen.findByRole('complementary', { name: 'Resumen del monorepo' })
    await userEvent.click(within(panel).getByRole('button', { name: 'packages/legacy-utils' }))
    expect(within(panel).getByRole('heading', { name: 'packages/legacy-utils' })).toBeInTheDocument()
    expect(within(panel).getByText('Seleccionado')).toBeInTheDocument()
    expect(within(panel).getByRole('button', { name: 'packages/legacy-utils/package.json' })).toBeInTheDocument()
    await userEvent.click(within(panel).getByRole('button', { name: 'Quitar selección' }))
    expect(within(panel).queryByText('Seleccionado')).not.toBeInTheDocument()
  })

  it('draws one band per layer with the packages inside', async () => {
    const { container } = render()
    await waitFor(() => expect(container.querySelectorAll('.react-flow__node .gv-node')).toHaveLength(8))
    expect(screen.getByText('apps/')).toBeInTheDocument()
    expect(screen.getByText('librerías TS')).toBeInTheDocument()
  })

  it('explains when the repo is not a monorepo', async () => {
    render('api-gateway')
    expect(await screen.findByRole('heading', { name: 'api-gateway no es un monorepo' })).toBeInTheDocument()
    expect(screen.queryByText('Grafo de paquetes')).not.toBeInTheDocument()
  })
})

describe('packages layout', () => {
  it('orders bands by imports and puts a band-internal library between its dependents', () => {
    const l = layoutPackages(mono)
    expect(l.bands.map((b) => b.id)).toEqual(['apps', 'packages', 'go.work'])
    const y = (id: string) => l.boxes.get(id)!.y
    expect(y('apps/web')).toBeLessThan(y('packages/ui'))
    expect(y('packages/ui')).toBeLessThan(y('libs/go-common'))
    expect(l.col.get('libs/go-common')).toBe(1)
    expect(l.col.get('packages/legacy-utils')).toBe(2)
  })
})

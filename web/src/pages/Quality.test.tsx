import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { mockFetch, renderAt } from '../test/utils'
import type { FixSuggestion, Inspection } from '../api/types'
import { normalizeInspection } from '../api/client'
import QualityPage from './Quality'

const ws = { slug: 'acme', name: 'acme', demo: true, result_id: 3, languages: ['Go', 'Java'], repos: [{ id: 1, name: 'orders', full_name: 'acme/orders', commit_sha: 'abc', kind: 'service', monorepo: false, owners: [] }] }

const quality: Inspection = {
  kind: 'quality',
  summary: {
    total: 2, alto: 1, medio: 0, bajo: 1,
    by_category: [{ id: 'error-handling', label: 'Manejo de errores', count: 1 }, { id: 'smell', label: 'Code smell', count: 1 }],
    by_repo: [{ repo: 'orders', count: 2, alto: 1 }],
    score: null,
  },
  categories: [{ id: 'error-handling', label: 'Manejo de errores', description: 'Errores ignorados o tragados' }, { id: 'smell', label: 'Code smell', description: '' }],
  findings: [
    {
      id: 'q:orders:todo:svc.go:3', rule: 'todo', category: 'smell', severity: 'bajo', confidence: 'alta', title: 'TODO pendiente',
      description: 'Queda trabajo sin terminar.', fix_hint: 'Crear un issue y enlazarlo.', repo: 'orders', evidence: { repo: 'orders', path: 'svc.go', line: 3 }, related: [],
    },
    {
      id: 'q:orders:ignored-error:store.go:17', rule: 'ignored-error', category: 'error-handling', severity: 'alto', confidence: 'media',
      title: 'Error ignorado al guardar el pedido', description: 'El error de Save se descarta con _.', fix_hint: 'Comprobar el error y propagarlo.',
      repo: 'orders', function: 'Store.Save', evidence: { repo: 'orders', path: 'internal/store.go', line: 17, snippet: '_ = tx.Save(order)' }, related: [],
    },
  ],
  attack_surface: { public_entries: [], unauthenticated: [], secrets: [] },
}

const fix: FixSuggestion = {
  finding_id: 'q:orders:ignored-error:store.go:17', summary: 'Propagar el error.', explanation: 'Ver [orders/internal/store.go:17].',
  patch: '@@ -17 +17,3 @@\n-_ = tx.Save(order)\n+if err := tx.Save(order); err != nil {\n+\treturn err\n+}', steps: [], tests: [], risks: '',
  citations: [{ repo: 'orders', path: 'internal/store.go', line: 17 }], verified: true, provider: 'lmstudio', model: 'qwen', cached: false,
}

const routes = (insp: unknown, ai = false) => ({
  '/api/me': { id: 1, login: 'dev', name: 'Dev', avatar_url: '', demo: true, has_token: false, scopes: '' },
  '/api/ai/status': ai ? { enabled: true, message: 'IA lista', checked: [] } : { enabled: false, message: 'Sin proveedor de IA', checked: [] },
  '/api/workspaces/acme': ws,
  '/api/workspaces/acme/quality': insp,
  '/api/workspaces/acme/findings/fix': fix,
})
const render = () => renderAt(<QualityPage />, '/w/acme/quality', '/w/:workspace/quality')
const findings = () => screen.getByRole('region', { name: 'Hallazgos' })

beforeEach(() => {
  localStorage.clear()
  mockFetch(routes(quality))
})

describe('QualityPage', () => {
  it('shows the summary without attack surface or attack text, and "—" for a null score', async () => {
    render()
    expect(await screen.findByText('Bugs probables y code smells detectados sin ejecutar el código · 1 repositorio')).toBeInTheDocument()
    expect(screen.getByRole('heading', { level: 1, name: 'Calidad del código · acme' })).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Calidad' })).toHaveAttribute('aria-current', 'page')
    const cards = await screen.findByRole('list', { name: 'Resumen' })
    expect(within(cards).getByLabelText('Puntuación')).toHaveTextContent('—')
    expect(within(cards).getByRole('button', { name: /^Medio: 0\./ })).toBeInTheDocument()
    expect(screen.queryByRole('region', { name: 'Superficie de ataque' })).toBeNull()
    const items = within(findings()).getAllByRole('listitem')
    expect(within(items[0]!).getByText('Error ignorado al guardar el pedido')).toBeInTheDocument()
    expect(within(items[0]!).getByText('Manejo de errores')).toBeInTheDocument()
    await userEvent.click(within(items[0]!).getByRole('button', { name: 'Error ignorado al guardar el pedido' }))
    expect(screen.queryByText('Cómo lo explotaría un atacante')).toBeNull()
    expect(screen.getByText('Comprobar el error y propagarlo.')).toBeInTheDocument()
    expect(screen.getByText('_ = tx.Save(order)')).toBeInTheDocument()
  })

  it('filters by category from the bars and by text', async () => {
    render()
    await screen.findByRole('list', { name: 'Resumen' })
    await userEvent.click(within(screen.getByRole('region', { name: 'Por categoría' })).getByRole('button', { name: /Code smell/ }))
    expect(within(findings()).getAllByRole('listitem')).toHaveLength(1)
    expect(within(findings()).getByText('1 de 2')).toBeInTheDocument()
    expect(within(findings()).getByText('TODO pendiente')).toBeInTheDocument()
    await userEvent.click(within(findings()).getByRole('button', { name: 'Quitar filtros' }))
    await userEvent.type(within(findings()).getByLabelText('Buscar en los hallazgos'), 'store.save')
    expect(within(findings()).getAllByRole('listitem')).toHaveLength(1)
  })

  it('renders a verified AI fix with the diff', async () => {
    mockFetch(routes(quality, true))
    render()
    await screen.findByRole('list', { name: 'Resumen' })
    await userEvent.click(screen.getByRole('button', { name: 'Error ignorado al guardar el pedido' }))
    const btn = screen.getByRole('button', { name: 'Sugerir arreglo con IA' })
    await waitFor(() => expect(btn).toBeEnabled())
    await userEvent.click(btn)
    expect(await screen.findByText('Propagar el error.')).toBeInTheDocument()
    expect(screen.getByText('citas verificadas')).toBeInTheDocument()
    expect(screen.queryByText('no verificado')).toBeNull()
    expect(screen.getByText('+if err := tx.Save(order); err != nil {')).toHaveClass('in-diff-add')
    expect(screen.getByText('-_ = tx.Save(order)')).toHaveClass('in-diff-del')
    // The explanation citation is a CodeRef chip (besides the row's own reference).
    expect(screen.getAllByRole('button', { name: 'store.go:17' }).some((b) => b.closest('.agent-cite'))).toBe(true)
  })

  it('empty state lists the quality checks', async () => {
    mockFetch(routes({ kind: 'quality', summary: { total: 0, alto: 0, medio: 0, bajo: 0, by_category: [], by_repo: [], score: 100 }, categories: [], findings: [], attack_surface: { public_entries: [], unauthenticated: [], secrets: [] } }))
    render()
    expect(await screen.findByText('No se detectaron problemas de calidad con las reglas actuales')).toBeInTheDocument()
    expect(screen.getByText('Consultas N+1')).toBeInTheDocument()
    expect(screen.getByText('TODO / FIXME')).toBeInTheDocument()
    expect(screen.queryByRole('region', { name: 'Superficie de ataque' })).toBeNull()
  })

  it('says so when the endpoint 404s', async () => {
    const base = mockFetch(routes(quality))
    vi.stubGlobal('fetch', async (input: RequestInfo | URL) => (String(input).endsWith('/quality')
      ? new Response(JSON.stringify({ error: 'not found' }), { status: 404 })
      : base(input)))
    render()
    expect(await screen.findByRole('alert')).toHaveTextContent('El servidor todavía no expone esta inspección de calidad')
  })
})

describe('normalizeInspection', () => {
  it('fills nulls, derives missing counts and strips secret snippets', () => {
    const n = normalizeInspection({
      findings: [{ ...quality.findings[0]!, related: null as never }],
      attack_surface: { public_entries: [], unauthenticated: [], secrets: [{ repo: 'r', kind: 'k', evidence: { repo: 'r', path: 'a', line: 1, snippet: 'TOKEN=x' } }] },
    }, 'quality')
    expect(n.kind).toBe('quality')
    expect(n.summary).toMatchObject({ total: 1, alto: 0, bajo: 1, score: null, by_category: [] })
    expect(n.findings[0]!.related).toEqual([])
    expect(n.attack_surface.secrets[0]!.evidence).not.toHaveProperty('snippet')
  })
})

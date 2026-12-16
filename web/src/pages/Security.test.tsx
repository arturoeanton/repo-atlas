import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Route, Routes, useLocation } from 'react-router-dom'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { mockFetch, renderAt } from '../test/utils'
import type { FixSuggestion, Inspection } from '../api/types'
import SecurityPage from './Security'

const ws = { slug: 'acme', name: 'acme', demo: true, result_id: 3, languages: ['Go'], repos: [{ id: 1, name: 'api-gateway', full_name: 'acme/api-gateway', commit_sha: 'abc', kind: 'service', monorepo: false, owners: [] }, { id: 2, name: 'billing', full_name: 'acme/billing', commit_sha: 'def', kind: 'service', monorepo: false, owners: [] }] }

const security: Inspection & { attack_surface: { secrets: unknown[] } } = {
  kind: 'security',
  summary: {
    total: 3, alto: 1, medio: 1, bajo: 1,
    by_category: [{ id: 'injection', label: 'Inyección', count: 1 }, { id: 'crypto', label: 'Criptografía', count: 1 }, { id: 'config', label: 'Configuración', count: 1 }],
    by_repo: [{ repo: 'api-gateway', count: 2, alto: 1 }, { repo: 'billing', count: 1, alto: 0 }],
    score: 72,
  },
  categories: [
    { id: 'injection', label: 'Inyección', description: 'Entrada del usuario en consultas o comandos' },
    { id: 'crypto', label: 'Criptografía', description: 'Algoritmos débiles' },
    { id: 'config', label: 'Configuración', description: 'Ajustes inseguros' },
  ],
  findings: [
    {
      id: 'sec:billing:weak-hash:internal/pw.go:9', rule: 'weak-hash', category: 'crypto', severity: 'medio', confidence: 'alta',
      title: 'Hash MD5 para contraseñas', description: 'MD5 es rápido y roto.', attack: 'Con la base filtrada, crackea los hashes en minutos.',
      cwe: 'CWE-328', fix_hint: 'Usar bcrypt o argon2id.', repo: 'billing', evidence: { repo: 'billing', path: 'internal/pw.go', line: 9 }, related: [],
    },
    {
      id: 'sec:api-gateway:sql-injection:internal/db/q.go:42', rule: 'sql-injection', category: 'injection', severity: 'alto', confidence: 'media',
      title: 'Consulta SQL armada concatenando la entrada del usuario', description: 'El nombre llega sin escapar a la consulta.',
      attack: "Enviaría name=' OR '1'='1 y obtendría todas las filas.", cwe: 'CWE-89', owasp: 'A03:2021 Inyección',
      fix_hint: 'Usar parámetros ($1/?) en lugar de concatenar.', repo: 'api-gateway', function: 'Handler.Search',
      evidence: { repo: 'api-gateway', path: 'internal/db/q.go', line: 42, line_end: 43, snippet: 'q := "SELECT * FROM users WHERE name = \'" + name + "\'"\nrows, err := db.Query(q)' },
      related: [{ repo: 'api-gateway', path: 'internal/http/routes.go', line: 10 }], entry: 'GET /v1/search',
    },
    {
      id: 'sec:api-gateway:debug:cmd/main.go:5', rule: 'debug-mode', category: 'config', severity: 'bajo', confidence: 'baja',
      title: 'Modo debug activado', description: 'gin en modo debug.', fix_hint: 'Usar gin.ReleaseMode.', repo: 'api-gateway',
      evidence: { repo: 'api-gateway', path: 'cmd/main.go', line: 5 }, related: [],
    },
  ],
  attack_surface: {
    public_entries: [
      { repo: 'api-gateway', trigger: 'POST /v1/invoices', auth: 'jwt', evidence: { repo: 'api-gateway', path: 'internal/http/routes.go', line: 12 } },
      { repo: 'api-gateway', trigger: 'GET /v1/search', auth: '', evidence: { repo: 'api-gateway', path: 'internal/http/routes.go', line: 10 } },
    ],
    unauthenticated: [{ repo: 'api-gateway', trigger: 'GET /debug/vars', evidence: { repo: 'api-gateway', path: 'cmd/main.go', line: 20 } }],
    // A misbehaving backend that leaks a value/snippet must not reach the screen.
    secrets: [{ repo: 'billing', kind: 'aws-key', value: 'AKIAIOSFODNN7EXAMPLE', evidence: { repo: 'billing', path: 'config/prod.yaml', line: 3, snippet: 'aws_key: AKIAIOSFODNN7EXAMPLE' } }],
  },
}

const fix: FixSuggestion = {
  finding_id: 'sec:api-gateway:sql-injection:internal/db/q.go:42',
  summary: 'Pasar el nombre como parámetro de la consulta.',
  explanation: 'La consulta en [api-gateway/internal/db/q.go:42] concatena `name`.',
  patch: '--- a/internal/db/q.go\n+++ b/internal/db/q.go\n@@ -42,2 +42,2 @@\n-q := "SELECT * FROM users WHERE name = \'" + name + "\'"\n+rows, err := db.Query("SELECT * FROM users WHERE name = $1", name)\n ctx := r.Context()',
  steps: ['Cambiar la consulta', 'Revisar otros usos'], tests: ['Buscar con una comilla simple devuelve 0 filas'],
  risks: 'Ninguno conocido.', citations: [{ repo: 'api-gateway', path: 'internal/db/q.go', line: 42 }],
  verified: false, provider: 'agy', model: 'Gemini (Antigravity)', cached: true,
}

const routes = (insp: unknown, ai = false) => ({
  '/api/me': { id: 1, login: 'dev', name: 'Dev', avatar_url: '', demo: true, has_token: false, scopes: '' },
  '/api/ai/status': ai ? { enabled: true, provider: 'agy', message: 'IA lista' } : { enabled: false, message: 'IA desactivada: configura un proveedor', checked: [] },
  '/api/workspaces/acme': ws,
  '/api/workspaces/acme/security': insp,
  '/api/workspaces/acme/findings/fix': fix,
})

function Where() { return <div data-testid="where">{useLocation().pathname}{useLocation().search}</div> }
const render = () => renderAt(
  <Routes><Route path="/w/:workspace/security" element={<SecurityPage />} /><Route path="/w/:workspace/topology" element={<Where />} /></Routes>,
  '/w/acme/security', '*',
)
const findingsSection = () => screen.getByRole('region', { name: 'Hallazgos' })
const rowOf = (title: string) => screen.getByRole('button', { name: title }).closest('li')!

beforeEach(() => {
  localStorage.clear()
  mockFetch(routes(security))
})

describe('SecurityPage', () => {
  it('shows title, tab, score, severity counts, categories and repos', async () => {
    render()
    expect(await screen.findByRole('heading', { level: 1, name: 'Seguridad · acme' })).toBeInTheDocument()
    expect(await screen.findByText('Análisis estático en seco: vulnerabilidades posibles, superficie de ataque y cómo corregirlas · 2 repositorios')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Seguridad' })).toHaveAttribute('aria-current', 'page')
    const tabs = within(screen.getByRole('navigation', { name: 'Vistas' })).getAllByRole('link').map((a) => a.textContent)
    expect(tabs).toEqual(['Resumen', 'Teoría', 'Topología', 'Secuencia', 'Estados', 'Datos', 'Clases', 'Casos de uso', 'Seguridad', 'Calidad', 'Métricas', 'Personas'])
    const cards = await screen.findByRole('list', { name: 'Resumen' })
    expect(within(cards).getByLabelText('Puntuación')).toHaveTextContent('72/100')
    expect(within(cards).getByRole('button', { name: /^Alto: 1\./ })).toBeInTheDocument()
    expect(within(cards).getByRole('button', { name: /^Medio: 1\./ })).toBeInTheDocument()
    const cats = screen.getByRole('region', { name: 'Por categoría' })
    expect(within(cats).getByRole('button', { name: /Inyección/ })).toHaveAttribute('title', 'Entrada del usuario en consultas o comandos')
    const repos = screen.getByRole('region', { name: 'Por repositorio' })
    expect(within(repos).getAllByRole('row').slice(1).map((r) => r.textContent)).toEqual(['api-gateway21', 'billing10'])
    // Sorted alto → bajo, with category, confidence, CWE/OWASP, entry and the code reference.
    const items = within(findingsSection()).getAllByRole('listitem')
    expect(items.map((li) => within(li).getByText(/^(Alto|Medio|Bajo)$/).textContent)).toEqual(['Alto', 'Medio', 'Bajo'])
    const first = within(items[0]!)
    expect(first.getByText('Inyección')).toBeInTheDocument()
    expect(first.getByText('confianza media')).toBeInTheDocument()
    expect(first.getByText('CWE-89')).toBeInTheDocument()
    expect(first.getByText('A03:2021 Inyección')).toBeInTheDocument()
    expect(first.getByText('GET /v1/search')).toBeInTheDocument()
    expect(first.getByRole('button', { name: 'q.go:42-43' })).toBeInTheDocument()
    expect(within(findingsSection()).getByText('3 de 3')).toBeInTheDocument()
  })

  it('filters by severity, category, repo and text', async () => {
    render()
    await screen.findByRole('list', { name: 'Resumen' })
    const sec = findingsSection()
    const count = () => within(sec).getAllByRole('listitem').length
    await userEvent.click(within(within(sec).getByRole('group', { name: 'Filtrar por severidad' })).getByRole('button', { name: 'Alto' }))
    expect(count()).toBe(1)
    expect(within(sec).getByText('1 de 3')).toBeInTheDocument()
    await userEvent.click(within(sec).getByRole('button', { name: 'Todas' }))
    await userEvent.selectOptions(within(sec).getByLabelText('Filtrar por repo'), 'api-gateway')
    expect(count()).toBe(2)
    await userEvent.selectOptions(within(sec).getByLabelText('Filtrar por categoría'), 'config')
    expect(count()).toBe(1)
    expect(within(sec).getByText('Modo debug activado')).toBeInTheDocument()
    await userEvent.click(within(sec).getByRole('button', { name: 'Quitar filtros' }))
    await userEvent.type(within(sec).getByLabelText('Buscar en los hallazgos'), 'cwe-328')
    expect(count()).toBe(1)
    expect(within(sec).getByText('Hash MD5 para contraseñas')).toBeInTheDocument()
    await userEvent.clear(within(sec).getByLabelText('Buscar en los hallazgos'))
    // Category bars and severity cards filter too.
    await userEvent.click(within(screen.getByRole('region', { name: 'Por categoría' })).getByRole('button', { name: /Criptografía/ }))
    expect(count()).toBe(1)
    expect(within(sec).getByLabelText('Filtrar por categoría')).toHaveValue('crypto')
    await userEvent.click(within(sec).getByRole('button', { name: 'Quitar filtros' }))
    await userEvent.click(screen.getByRole('button', { name: /^Bajo: 1\./ }))
    expect(count()).toBe(1)
    await userEvent.type(within(sec).getByLabelText('Buscar en los hallazgos'), 'nada')
    expect(within(sec).getByText('Ningún hallazgo coincide con los filtros.')).toBeInTheDocument()
  })

  it('shows the attack surface without ever showing a secret value', async () => {
    const { container } = render()
    const surf = await screen.findByRole('region', { name: 'Superficie de ataque' })
    const s = within(surf)
    expect(s.getByText('POST /v1/invoices')).toBeInTheDocument()
    expect(s.getByText('jwt')).toBeInTheDocument()
    expect(s.getAllByText('sin autenticación').length).toBe(2) // GET /v1/search (no auth) + GET /debug/vars
    expect(s.getByText('GET /debug/vars')).toBeInTheDocument()
    expect(s.getByText('aws-key')).toBeInTheDocument()
    expect(s.getByRole('button', { name: 'prod.yaml:3' })).toBeInTheDocument()
    expect(container.textContent).not.toContain('AKIAIOSFODNN7EXAMPLE')
  })

  it('expands a finding with the attack, snippet, related evidence, rule fix and an agent link', async () => {
    render()
    await screen.findByRole('list', { name: 'Resumen' })
    const toggle = screen.getByRole('button', { name: 'Consulta SQL armada concatenando la entrada del usuario' })
    expect(toggle).toHaveAttribute('aria-expanded', 'false')
    await userEvent.click(toggle)
    expect(toggle).toHaveAttribute('aria-expanded', 'true')
    const row = within(rowOf('Consulta SQL armada concatenando la entrada del usuario'))
    expect(row.getByText('Cómo lo explotaría un atacante')).toBeInTheDocument()
    expect(row.getByText("Enviaría name=' OR '1'='1 y obtendría todas las filas.")).toBeInTheDocument()
    expect(row.getByText('Arreglo sugerido (reglas)')).toBeInTheDocument()
    expect(row.getByText('Usar parámetros ($1/?) en lugar de concatenar.')).toBeInTheDocument()
    expect(row.getByText('Handler.Search')).toBeInTheDocument()
    expect(row.getByText('42')).toHaveClass('ln')
    expect(row.getByText('43')).toHaveClass('ln')
    expect(row.getByRole('button', { name: 'routes.go:10' })).toBeInTheDocument()
    await userEvent.click(row.getByRole('link', { name: 'Preguntar al agente' }))
    const where = await screen.findByTestId('where')
    const params = new URLSearchParams(where.textContent!.split('?')[1])
    expect(where.textContent).toMatch(/^\/w\/acme\/topology\?/)
    expect(params.get('ask')).toContain('[api-gateway/internal/db/q.go:42]')
  })

  it('disables the AI button with the status message when AI is off', async () => {
    render()
    await screen.findByRole('list', { name: 'Resumen' })
    await userEvent.click(screen.getByRole('button', { name: 'Hash MD5 para contraseñas' }))
    const row = within(rowOf('Hash MD5 para contraseñas'))
    const btn = row.getByRole('button', { name: 'Sugerir arreglo con IA' })
    await waitFor(() => expect(row.getByText('IA desactivada: configura un proveedor')).toBeInTheDocument())
    expect(btn).toBeDisabled()
    expect(btn).toHaveAccessibleDescription('IA desactivada: configura un proveedor')
    expect(row.getByText('RepoAtlas no aplica cambios: copia el patch y revísalo en tu repo.')).toBeInTheDocument()
  })

  it('requests an AI fix and renders the diff, steps, copy button and "no verificado"', async () => {
    const fetch = mockFetch(routes(security, true))
    const writeText = vi.fn(async () => undefined)
    Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })
    render()
    await screen.findByRole('list', { name: 'Resumen' })
    const title = 'Consulta SQL armada concatenando la entrada del usuario'
    await userEvent.click(screen.getByRole('button', { name: title }))
    const btn = within(rowOf(title)).getByRole('button', { name: 'Sugerir arreglo con IA' })
    await waitFor(() => expect(btn).toBeEnabled())
    await userEvent.click(btn)
    const row = within(rowOf(title))
    expect(await row.findByText('Pasar el nombre como parámetro de la consulta.')).toBeInTheDocument()
    const call = fetch.mock.calls.find(([u]) => String(u) === '/api/workspaces/acme/findings/fix')! as unknown[]
    const init = call[1] as RequestInit
    expect(init.method).toBe('POST')
    expect(JSON.parse(String(init.body))).toEqual({ id: fix.finding_id })
    expect(row.getByText('no verificado')).toBeInTheDocument()
    expect(row.getByText('desde caché')).toBeInTheDocument()
    expect(row.getByText('agy · Gemini (Antigravity)')).toBeInTheDocument()
    // Explanation citation becomes a clickable CodeRef chip.
    expect(row.getByRole('button', { name: 'q.go:42' })).toBeInTheDocument()
    const diff = row.getByLabelText('Patch sugerido')
    expect(within(diff).getByText(/^\+rows, err/)).toHaveClass('in-diff-add')
    expect(within(diff).getByText(/^-q := /)).toHaveClass('in-diff-del')
    expect(within(diff).getByText(/^@@/)).toHaveClass('in-diff-hunk')
    expect(row.getByText('Cambiar la consulta')).toBeInTheDocument()
    expect(row.getByText('Buscar con una comilla simple devuelve 0 filas')).toBeInTheDocument()
    expect(row.getByText('Ninguno conocido.')).toBeInTheDocument()
    await userEvent.click(row.getByRole('button', { name: 'Copiar patch' }))
    expect(writeText).toHaveBeenCalledWith(fix.patch)
    expect(await row.findByRole('button', { name: 'Copiado' })).toBeInTheDocument()
    // Collapse + expand keeps the suggestion without a new request.
    await userEvent.click(screen.getByRole('button', { name: title }))
    await userEvent.click(screen.getByRole('button', { name: title }))
    expect(within(rowOf(title)).getByText('Pasar el nombre como parámetro de la consulta.')).toBeInTheDocument()
    expect(fetch.mock.calls.filter(([u]) => String(u) === '/api/workspaces/acme/findings/fix')).toHaveLength(1)
  })

  it('shows a 503 from the fix endpoint inline', async () => {
    const base = mockFetch(routes(security, true))
    vi.stubGlobal('fetch', async (input: RequestInfo | URL) => (String(input).endsWith('/findings/fix')
      ? new Response(JSON.stringify({ error: 'IA no disponible' }), { status: 503 })
      : base(input)))
    render()
    await screen.findByRole('list', { name: 'Resumen' })
    await userEvent.click(screen.getByRole('button', { name: 'Modo debug activado' }))
    const btn = within(rowOf('Modo debug activado')).getByRole('button', { name: 'Sugerir arreglo con IA' })
    await waitFor(() => expect(btn).toBeEnabled())
    await userEvent.click(btn)
    expect(await within(rowOf('Modo debug activado')).findByRole('alert')).toHaveTextContent('No se pudo generar el arreglo: IA no disponible')
    expect(within(rowOf('Modo debug activado')).getByRole('button', { name: 'Reintentar' })).toBeInTheDocument()
  })

  it('shows an honest empty state listing what is checked, and normalizes null lists', async () => {
    mockFetch(routes({ kind: 'security', summary: { total: 0, alto: 0, medio: 0, bajo: 0, by_category: null, by_repo: null, score: null }, categories: null, findings: null, attack_surface: { public_entries: null, unauthenticated: null, secrets: null } }))
    render()
    expect(await screen.findByText('No se detectaron problemas de seguridad con las reglas actuales')).toBeInTheDocument()
    expect(screen.getByText(/no significa que no existan/)).toBeInTheDocument()
    expect(screen.getByText('Inyección SQL y de comandos')).toBeInTheDocument()
    expect(screen.getByText('Rutas sin autenticación')).toBeInTheDocument()
    expect(screen.getByText('No se detectaron entradas públicas, rutas sin autenticación ni secretos en el código analizado.')).toBeInTheDocument()
  })

  it('says so when the endpoint is not available yet', async () => {
    const base = mockFetch(routes(security))
    vi.stubGlobal('fetch', async (input: RequestInfo | URL) => (String(input).endsWith('/security')
      ? new Response(JSON.stringify({ error: 'not found' }), { status: 404 })
      : base(input)))
    render()
    expect(await screen.findByRole('alert')).toHaveTextContent('El servidor todavía no expone esta inspección de seguridad')
  })
})

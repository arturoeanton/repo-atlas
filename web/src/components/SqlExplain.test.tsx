import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it } from 'vitest'
import { mockFetch, renderAt } from '../test/utils'
import type { DbQuery } from '../api/types'
import { SqlExplain } from './SqlExplain'

const base: DbQuery = {
  id: 'q1', repo: 'svc', table_ids: ['t:appointments'], access: 'read', op: 'SELECT', orm: 'raw', function: 'Repo.Get',
  sql: 'SELECT a.id FROM appointments a JOIN users u ON u.id = a.doctor_id JOIN patients p ON p.id = a.patient_id WHERE a.id = $1',
  evidence: { repo: 'svc', path: 'repo.go', line: 10 },
  explain: {
    sentence: 'Lee id de appointments junto con users y patients cuando id es el parámetro $1 (parámetros: $1).',
    op: 'SELECT', tables: ['appointments', 'users', 'patients'], params: ['$1'], complex: true, complex_why: ['2 JOINs'],
    warnings: [{ rule: 'no-tenant', severity: 'bajo', text: 'No filtra por tenant_id: busca por id.' }],
  },
}
const routes = (enabled: boolean, ai: unknown = null) => ({
  '/api/me': { id: 1, login: 'dev', name: 'Dev', avatar_url: '', demo: true, has_token: false, scopes: '' },
  '/api/ai/status': { enabled, message: 'x', checked: [] },
  '/api/workspaces/acme/data-model/explain': { id: 'q1', complex: true, ai },
  '/api/workspaces/acme': { slug: 'acme', name: 'acme', demo: true, result_id: 7, repos: [], languages: [], flows: [] },
})
const render = (q: DbQuery = base) => renderAt(<SqlExplain q={q} />, '/w/acme/data', '/w/:workspace/data')

describe('SqlExplain', () => {
  it('shows the deterministic sentence and its warnings', async () => {
    mockFetch(routes(false))
    render({ ...base, explain: { ...base.explain!, complex: false } })
    expect(screen.getByText(/Lee id de appointments junto con users y patients/)).toBeInTheDocument()
    expect(screen.getByText('No filtra por tenant_id: busca por id.')).toBeInTheDocument()
    expect(screen.queryByRole('button', { name: 'Explicar con IA' })).not.toBeInTheDocument()
  })

  it('offers the AI only for complex queries and shows the verified answer marked IA', async () => {
    const fetch = mockFetch(routes(true))
    render()
    const btn = await screen.findByRole('button', { name: 'Explicar con IA' })
    expect(screen.getByText('Consulta compleja: 2 JOINs')).toBeInTheDocument()
    mockFetch(routes(true, { summary: 'Busca la cita de `appointments` por `id`.', steps: ['Une `users`.'], dropped: 1, provider: 'agy', model: 'm', generated_at: '' }))
    await userEvent.click(btn)
    const box = await screen.findByLabelText('Explicación de la IA')
    expect(box).toHaveTextContent('Busca la cita de appointments por id.')
    expect(box).toHaveTextContent('se descartó 1 oración que nombraba otras')
    expect(fetch).toHaveBeenCalled()
    // Regenerate asks again, bypassing the cache.
    const again = mockFetch(routes(true, { summary: 'Otra explicación de `appointments`.', steps: [], dropped: 0, provider: 'agy', model: 'm', generated_at: '' }))
    await userEvent.click(screen.getByRole('button', { name: 'Regenerar' }))
    expect(await screen.findByText(/Otra explicación de/)).toBeInTheDocument()
    const calls = again.mock.calls as unknown as [string, RequestInit | undefined][]
    const post = calls.find((c) => c[1]?.method === 'POST')
    expect(JSON.parse(post![1]!.body as string)).toEqual({ id: 'q1', regenerate: true })
    await userEvent.click(screen.getByRole('button', { name: 'Ocultar' }))
    expect(screen.getByRole('button', { name: 'Ver la explicación de la IA' })).toBeInTheDocument()
  })
})

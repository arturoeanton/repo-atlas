import { fireEvent, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Route, Routes, useLocation } from 'react-router-dom'
import { beforeEach, describe, expect, it } from 'vitest'
import { mockFetch, renderAt } from '../../test/utils'
import type { Inspection, InspectionFinding, Severity } from '../../api/types'
import SecurityPage from '../Security'
import { PAGE_SIZE } from './findings'

const ws = { slug: 'acme', name: 'acme', demo: true, result_id: 3, languages: ['Go'], repos: [{ id: 1, name: 'api', full_name: 'acme/api', commit_sha: 'abc', kind: 'service', monorepo: false, owners: [] }] }
const SEVS: Severity[] = ['alto', 'medio', 'bajo']

function bigInspection(n: number): Inspection {
  const findings: InspectionFinding[] = Array.from({ length: n }, (_, i) => ({
    id: `sec:api:xss:f${i}.ts:${i + 1}`, rule: 'xss', category: i % 2 ? 'xss' : 'injection', severity: SEVS[i % 3]!, confidence: 'media',
    title: `Hallazgo ${String(i).padStart(4, '0')}`, description: 'd', fix_hint: 'f', repo: 'api',
    evidence: { repo: 'api', path: `src/f${i}.ts`, line: i + 1 }, related: [],
  }))
  return {
    kind: 'security',
    summary: { total: n, alto: 0, medio: 0, bajo: 0, by_category: [], by_repo: [], score: 50 },
    categories: [{ id: 'injection', label: 'Inyección', description: '' }, { id: 'xss', label: 'XSS', description: '' }],
    findings,
    attack_surface: {
      public_entries: [
        { repo: 'api', trigger: 'gRPC Svc/Do', auth: 'sin determinar', evidence: { repo: 'api', path: 'a.go', line: 1 } },
        { repo: 'api', trigger: 'GET /old', auth: '—', evidence: { repo: 'api', path: 'a.go', line: 2 } },
        { repo: 'api', trigger: 'POST /open', auth: 'sin autenticación', evidence: { repo: 'api', path: 'a.go', line: 3 } },
      ],
      unauthenticated: [], secrets: [],
    },
  } as Inspection
}

function Where() { return <div data-testid="where">{useLocation().search}</div> }
const render = (path = '/w/acme/security') => renderAt(
  <Routes><Route path="/w/:workspace/security" element={<><SecurityPage /><Where /></>} /></Routes>, path, '*',
)
const section = () => screen.getByRole('region', { name: 'Hallazgos' })
const items = () => within(within(section()).getByRole('list', { name: /Hallazgos/ })).getAllByRole('listitem')

beforeEach(() => {
  mockFetch({
    '/api/me': { id: 1, login: 'dev', name: 'Dev', avatar_url: '', demo: true, has_token: false, scopes: '' },
    '/api/ai/status': { enabled: false, message: 'IA desactivada', checked: [] },
    '/api/workspaces/acme': ws,
    '/api/workspaces/acme/security': bigInspection(1200),
  })
})

describe('Inspection findings list', () => {
  it('renders 1,200 findings a page at a time', async () => {
    render()
    await screen.findByRole('list', { name: 'Resumen' })
    expect(items()).toHaveLength(PAGE_SIZE)
    expect(within(section()).getByText(`Mostrando ${PAGE_SIZE} de 1200`)).toBeInTheDocument()
    fireEvent.click(within(section()).getByRole('button', { name: `Mostrar ${PAGE_SIZE} más` }))
    expect(items()).toHaveLength(2 * PAGE_SIZE)
  }, 20_000)

  it('keeps the filters in the URL and reads them back (shareable links)', async () => {
    render('/w/acme/security?sev=alto&q=Hallazgo%2000')
    await screen.findByRole('list', { name: 'Resumen' })
    // 0000..0099 → ids divisible by 3 are alto: 34 of them.
    expect(items()).toHaveLength(34)
    expect(within(section()).getByLabelText('Buscar en los hallazgos')).toHaveValue('Hallazgo 00')
    await userEvent.selectOptions(within(section()).getByLabelText('Filtrar por categoría'), 'xss')
    expect(screen.getByTestId('where').textContent).toContain('cat=xss')
    expect(screen.getByTestId('where').textContent).toContain('sev=alto')
    await userEvent.click(within(section()).getByRole('button', { name: 'Quitar filtros' }))
    expect(screen.getByTestId('where').textContent).toBe('')
  }, 20_000)

  it('moves between findings with the keyboard', async () => {
    render('/w/acme/security?q=Hallazgo%20000')
    await screen.findByRole('list', { name: 'Resumen' })
    const toggles = within(section()).getAllByRole('button', { name: /^Hallazgo 000/ })
    toggles[0]!.focus()
    fireEvent.keyDown(toggles[0]!, { key: 'ArrowDown' })
    expect(document.activeElement).toBe(toggles[1])
    fireEvent.keyDown(toggles[1]!, { key: 'j' })
    expect(document.activeElement).toBe(toggles[2])
    fireEvent.keyDown(toggles[2]!, { key: 'k' })
    expect(document.activeElement).toBe(toggles[1])
    fireEvent.keyDown(toggles[1]!, { key: 'End' })
    expect(document.activeElement).toBe(toggles[toggles.length - 1])
    await userEvent.keyboard('{Enter}')
    expect(toggles[toggles.length - 1]).toHaveAttribute('aria-expanded', 'true')
  }, 20_000)

  it('names the undetermined auth bucket in Spanish, never "—"', async () => {
    render()
    const surf = await screen.findByRole('region', { name: 'Superficie de ataque' })
    expect(within(surf).getAllByText('sin determinar')).toHaveLength(2)
    expect(within(surf).queryByText('—')).toBeNull()
    expect(within(surf).getByText('sin autenticación')).toBeInTheDocument()
  })
})

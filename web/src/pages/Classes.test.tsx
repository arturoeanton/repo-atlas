import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeAll, beforeEach, describe, expect, it } from 'vitest'
import { mockFetch, renderAt } from '../test/utils'
import type { ClassBox, ClassView } from '../api/types'
import ClassesPage from './Classes'
import { classHeight, shownMembers, MAX_ROWS } from './classes/layout'
import { relSentence } from './classes/labels'

beforeAll(() => {
  class RO { observe() {} unobserve() {} disconnect() {} }
  globalThis.ResizeObserver ??= RO as unknown as typeof ResizeObserver
  class DM { m22 = 1; constructor() {} }
  ;(globalThis as { DOMMatrixReadOnly?: unknown }).DOMMatrixReadOnly ??= DM
})

const ws = { slug: 'acme', name: 'acme', demo: true, result_id: 3, languages: ['Java'], repos: [] }
const ev = (path: string, line: number) => ({ repo: 'invoices-core', path, line })
const box = (name: string, kind: ClassBox['kind'], pkg: string, extra: Partial<ClassBox> = {}): ClassBox => ({
  id: `invoices-core:${pkg}:${name}`, name, kind, repo: 'invoices-core', package: `invoices-core:${pkg}`, lang: 'Java',
  evidence: ev(`${pkg}/${name}.java`, 3), fields: [], methods: [], fields_known: true, ...extra,
})
const svc = box('InvoiceService', 'class', 'service', {
  fields: [{ name: 'repository', type: 'InvoiceRepository', vis: '-', line: 14 }, { name: 'taxCalculator', type: 'TaxCalculator', vis: '-', line: 16 }],
  methods: [{ name: 'create', params: 'Invoice inv', type: 'Invoice', vis: '+', line: 30 }, { name: 'COUNT', type: 'int', vis: '+', static: true, line: 9 }],
})
const tax = box('TaxCalculator', 'class', 'service', { methods: [{ name: 'compute', params: 'Money m', type: 'Money', vis: '+', line: 5 }] })
const repo = box('InvoiceRepository', 'interface', 'repository')
const view: ClassView = {
  packages: [
    { id: 'invoices-core:service', repo: 'invoices-core', dir: 'service', lang: 'Java', classes: 2, interfaces: 0, relations: 2 },
    { id: 'invoices-core:repository', repo: 'invoices-core', dir: 'repository', lang: 'Java', classes: 1, interfaces: 1, relations: 0 },
  ],
  index: [svc, tax, repo].map((c) => ({ id: c.id, name: c.name, kind: c.kind, package: c.package })),
  package: 'invoices-core:service', classes: [svc, tax], ghosts: [repo], total: 2,
  relations: [
    { id: 'r0', from: svc.id, to: repo.id, kind: 'association', label: 'repository', evidence: ev('service/InvoiceService.java', 14) },
    { id: 'r1', from: svc.id, to: tax.id, kind: 'association', label: 'taxCalculator', evidence: ev('service/InvoiceService.java', 16) },
  ],
}

const routes = (v: unknown) => ({
  '/api/me': { id: 1, login: 'dev', name: 'Dev', avatar_url: '', demo: true, has_token: false, scopes: '' },
  '/api/ai/status': { enabled: false, message: 'IA desactivada', checked: [] },
  '/api/workspaces/acme': ws,
  '/api/workspaces/acme/classes': v,
})

beforeEach(() => {
  localStorage.clear()
  mockFetch(routes(view))
})

const render = (q = '') => renderAt(<ClassesPage />, `/w/acme/classes${q}`, '/w/:workspace/classes')

describe('ClassesPage', () => {
  it('draws the package and opens the most connected type in the inspector', async () => {
    render()
    const aside = await screen.findByRole('complementary', { name: 'Detalle de InvoiceService' })
    expect(within(aside).getByText('Referencia a')).toBeInTheDocument()
    expect(within(aside).getByRole('button', { name: 'InvoiceRepository' })).toBeInTheDocument()
    expect(within(aside).getByText(/repository: InvoiceRepository/)).toBeInTheDocument()
    expect(screen.getByRole('combobox', { name: 'Paquete' })).toHaveValue('invoices-core:service')
    expect(screen.getByText(/2 tipos · 2 relaciones · 1 de otros paquetes/)).toBeInTheDocument()
  })

  it('searches every package and jumps to the type', async () => {
    const fetch = mockFetch(routes(view))
    render()
    await screen.findByRole('complementary', { name: 'Detalle de InvoiceService' })
    await userEvent.type(screen.getByRole('combobox', { name: 'Buscar un tipo' }), 'invoicerep')
    await userEvent.click(await screen.findByRole('option', { name: /InvoiceRepository/ }))
    await waitFor(() => expect(fetch.mock.calls.some(([u]) => String(u).includes('package=invoices-core%3Arepository'))).toBe(true))
  })

  it('explains an empty workspace', async () => {
    mockFetch(routes({ ...view, packages: [], index: [], classes: [], ghosts: [], relations: [], package: '' }))
    render()
    expect(await screen.findByText('No se encontraron tipos')).toBeInTheDocument()
  })
})

describe('class layout helpers', () => {
  it('keeps public members first when a class is long', () => {
    const ms = Array.from({ length: 12 }, (_, i) => ({ name: `m${i}`, vis: (i % 2 ? '+' : '-') as '+' | '-', line: i }))
    const { shown, hidden } = shownMembers(ms)
    expect(shown).toHaveLength(MAX_ROWS)
    expect(shown.filter((m) => m.vis === '+')).toHaveLength(6)
    expect(hidden).toBe(4)
    expect(classHeight(svc)).toBeGreaterThan(classHeight(tax))
  })
  it('says each relation in words', () => {
    const name = (id: string) => id.split(':').pop()!
    expect(relSentence(view.relations[0]!, name)).toBe('InvoiceService referencia a InvoiceRepository (campo repository)')
    expect(relSentence({ ...view.relations[0]!, kind: 'implements' }, name)).toBe('InvoiceService implementa InvoiceRepository')
  })
})

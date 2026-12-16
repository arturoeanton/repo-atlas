import { useEffect } from 'react'
import { fireEvent, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeAll, beforeEach, describe, expect, it, vi } from 'vitest'
import { mockFetch, renderAt } from '../test/utils'
import { useHighlights } from '../components/Highlight'
import type { DataModel } from '../api/types'
import DataModelPage from './DataModel'
import { explainQuery } from './datamodel/labels'
import { layoutER, visibleColumns } from './datamodel/layoutER'

// React Flow needs these browser APIs, missing in jsdom.
beforeAll(() => {
  class RO { observe() {} unobserve() {} disconnect() {} }
  globalThis.ResizeObserver ??= RO as unknown as typeof ResizeObserver
  class DM { m22 = 1; constructor() {} }
  ;(globalThis as { DOMMatrixReadOnly?: unknown }).DOMMatrixReadOnly ??= DM
})

const ws = { slug: 'acme', name: 'acme', demo: true, result_id: 3, languages: ['Java', 'Go'], repos: [] }
const ev = (repo: string, path: string, line?: number, snippet?: string) => ({ repo, path, line, snippet })
const col = (name: string, type: string, extra: Partial<DataModel['tables'][0]['columns'][0]> = {}) =>
  ({ name, type, pk: false, nullable: true, unique: false, fk: null, sensitive: '' as const, ...extra })

const model: DataModel = {
  databases: [
    { id: 'infra:postgres', kind: 'postgres', label: 'PostgreSQL', repos: ['invoices-core'], tables: 2 },
    { id: 'infra:mysql', kind: 'mysql', label: 'MySQL', repos: ['billing-service'], tables: 1 },
  ],
  tables: [
    {
      id: 'postgres:invoices', name: 'invoices', db: 'infra:postgres', entity: 'Invoice', sources: ['ddl', 'jpa'], defined_in: ['invoices-core'],
      readers: ['invoices-core'], writers: ['invoices-core'],
      columns: [
        col('id', 'uuid', { pk: true, nullable: false }),
        col('customer_id', 'uuid', { nullable: false, fk: { table: 'postgres:customers', column: 'id' } }),
        col('total', 'numeric(12,2)', { sensitive: 'financial' }),
      ],
      evidence: [ev('invoices-core', 'src/main/java/acme/Invoice.java', 12)],
    },
    {
      id: 'postgres:customers', name: 'customers', db: 'infra:postgres', entity: 'Customer', sources: ['ddl'], defined_in: ['invoices-core'],
      readers: ['invoices-core'], writers: [],
      columns: [col('id', 'uuid', { pk: true, nullable: false }), col('email', 'text', { sensitive: 'pii' })],
      evidence: [ev('invoices-core', 'db/migrations/001_init.sql', 3)],
    },
    {
      id: 'mysql:payments', name: 'payments', db: 'infra:mysql', entity: '', sources: ['sql'], defined_in: [],
      readers: ['billing-service'], writers: ['billing-service'], columns: [], evidence: [],
    },
  ],
  relations: [{
    id: 'postgres:invoices.customer_id->postgres:customers.id', from: 'postgres:invoices', from_column: 'customer_id', to: 'postgres:customers', to_column: 'id',
    kind: 'fk', cardinality: 'N:1', confidence: 'alta', evidence: ev('invoices-core', 'db/migrations/001_init.sql', 20),
  }],
  queries: [
    { id: 'q1', repo: 'invoices-core', table_ids: ['postgres:invoices'], access: 'write', op: 'INSERT', orm: 'jpa', sql: '', function: 'InvoiceService.create', evidence: ev('invoices-core', 'src/main/java/acme/InvoiceService.java', 57, 'repository.save(invoice);') },
    { id: 'q2', repo: 'invoices-core', table_ids: ['postgres:invoices', 'postgres:customers'], access: 'read', op: 'SELECT', orm: 'raw', sql: 'SELECT i.id, c.email FROM invoices i JOIN customers c ON c.id = i.customer_id', function: 'InvoiceRepo.listWithCustomer', evidence: ev('invoices-core', 'src/main/java/acme/InvoiceRepo.java', 30) },
    { id: 'q3', repo: 'billing-service', table_ids: ['mysql:payments'], access: 'write', op: 'UPDATE', orm: 'raw', sql: 'UPDATE payments SET status = ?', function: 'PaymentStore.markAll', evidence: ev('billing-service', 'internal/store/payments.go', 41) },
  ],
  sensitive: [
    { id: 's1', rule: 'pii-column', severity: 'medio', title: 'Columna con correo electrónico sin cifrar', table_id: 'postgres:customers', column: 'email', evidence: ev('invoices-core', 'db/migrations/001_init.sql', 7) },
    { id: 's2', rule: 'unbounded-write', severity: 'alto', title: 'UPDATE sin WHERE sobre payments', table_id: 'mysql:payments', evidence: ev('billing-service', 'internal/store/payments.go', 41) },
    { id: 's3', rule: 'select-star', severity: 'bajo', title: 'SELECT * en consulta de clientes', evidence: ev('invoices-core', 'src/main/java/acme/CustomerRepo.java', 9) },
  ],
  key_patterns: [],
}

const routes = (dm: unknown) => ({
  '/api/me': { id: 1, login: 'dev', name: 'Dev', avatar_url: '', demo: true, has_token: false, scopes: '' },
  '/api/ai/status': { enabled: false, message: 'IA desactivada', checked: [] },
  '/api/workspaces/acme': ws,
  '/api/workspaces/acme/data-model': dm,
})

beforeEach(() => {
  localStorage.clear()
  mockFetch(routes(model))
})

const render = () => renderAt(<DataModelPage />, '/w/acme/data', '/w/:workspace/data')
const inspector = (name: string) => screen.findByRole('complementary', { name: `Detalle de la tabla ${name}` })

describe('DataModelPage', () => {
  it('shows counts, the ER nodes with columns and the inspector of the default table', async () => {
    const { container } = render()
    expect(await screen.findByText('3 tablas · 1 relación · 3 consultas · 3 puntos sensibles · PostgreSQL, MySQL')).toBeInTheDocument()
    expect(screen.getByRole('link', { name: 'Datos' })).toHaveAttribute('aria-current', 'page')
    // Default: the table with most sensitive points (customers and payments tie at 1; customers has more queries).
    const panel = await inspector('customers')
    const q = within(panel)
    expect(q.getByText('Entidad Customer · PostgreSQL')).toBeInTheDocument()
    expect(q.getByText('email')).toBeInTheDocument()
    expect(q.getByText('PII')).toBeInTheDocument()
    await waitFor(() => expect(container.querySelector('.react-flow__node[data-id="postgres:invoices"]')).not.toBeNull())
    const node = container.querySelector('.react-flow__node[data-id="postgres:invoices"]')!
    expect(node.getAttribute('aria-label')).toBe('Tabla invoices, entidad Invoice, PostgreSQL, 3 columnas, 1 sensibles')
    expect(within(node as HTMLElement).getByText('customer_id')).toBeInTheDocument()
    expect(within(node as HTMLElement).getByText('FK')).toBeInTheDocument()
    expect(within(node as HTMLElement).getByText('Financiero')).toBeInTheDocument()
    // Database bands and filter.
    expect(screen.getByRole('button', { name: 'MySQL (1)' })).toBeInTheDocument()
    expect(screen.getByText('FK explícita')).toBeInTheDocument()
  })

  it('selecting a table shows its queries grouped by repo with a sentence and the cited code', async () => {
    const fetch = mockFetch({ ...routes(model), '/api/files': { repo: 'invoices-core', path: 'src/main/java/acme/InvoiceService.java', commit_sha: 'abc', start: 1, end: 1, total: 1, lines: ['class InvoiceService {}'] } })
    const { container } = render()
    await inspector('customers')
    let node: Element | null = null
    await waitFor(() => { node = container.querySelector('.react-flow__node[data-id="postgres:invoices"]'); expect(node).not.toBeNull() })
    fireEvent.click(node!)
    const panel = await inspector('invoices')
    expect(within(panel).getByRole('button', { name: 'FK a customers.id, seleccionar tabla' })).toBeInTheDocument()
    const qs = screen.getByRole('region', { name: /Consultas y mapeos/ })
    expect(within(qs).getByText('2 consultas · 1 de escritura')).toBeInTheDocument()
    expect(within(qs).getByText('Inserta filas en invoices desde InvoiceService.create (JPA).')).toBeInTheDocument()
    expect(within(qs).getByText('Lee invoices y customers desde InvoiceRepo.listWithCustomer (SQL directo).')).toBeInTheDocument()
    expect(within(qs).getByText('repository.save(invoice);')).toBeInTheDocument()
    expect(within(qs).getByText('INSERT')).toHaveAttribute('title', 'Escritura')
    await userEvent.click(within(qs).getByRole('button', { name: 'InvoiceService.java:57' }))
    expect(await screen.findByRole('dialog', { name: 'invoices-core/src/main/java/acme/InvoiceService.java' })).toBeInTheDocument()
    expect(fetch.mock.calls.some(([u]) => String(u).startsWith('/api/files?repo=invoices-core'))).toBe(true)
    // FK → target selects the referenced table.
    fireEvent.keyDown(document, { key: 'Escape' })
    await userEvent.click(within(panel).getByRole('button', { name: 'FK a customers.id, seleccionar tabla' }))
    expect(await inspector('customers')).toBeInTheDocument()
  })

  it('lists sensitive points from alto to bajo and selects the table on click', async () => {
    render()
    await inspector('customers')
    const sec = screen.getByRole('region', { name: 'Puntos sensibles' })
    const items = within(sec).getAllByRole('listitem')
    expect(items.map((li) => within(li).getByText(/Alto|Medio|Bajo/).textContent)).toEqual(['Alto', 'Medio', 'Bajo'])
    expect(within(items[0]!).getByText('UPDATE sin WHERE sobre payments')).toBeInTheDocument()
    expect(within(items[0]!).getByRole('button', { name: 'payments.go:41' })).toBeInTheDocument()
    await userEvent.click(within(items[0]!).getByRole('button', { name: 'payments' }))
    const panel = await inspector('payments')
    expect(within(panel).getByText('Columnas no declaradas: la tabla solo aparece en consultas.')).toBeInTheDocument()
    expect(within(panel).getByText('Solo en consultas')).toBeInTheDocument()
  })

  it('filters all queries by repo, access and table', async () => {
    render()
    await inspector('customers')
    const sec = screen.getByRole('region', { name: 'Todas las consultas' })
    const rows = () => within(sec).getAllByRole('row').slice(1)
    expect(rows()).toHaveLength(3)
    await userEvent.click(within(sec).getByRole('button', { name: 'Escritura' }))
    expect(rows()).toHaveLength(2)
    await userEvent.selectOptions(within(sec).getByLabelText('Filtrar por repo'), 'billing-service')
    expect(rows()).toHaveLength(1)
    expect(within(sec).getByText('PaymentStore.markAll')).toBeInTheDocument()
    expect(within(sec).getByText('1 de 3')).toBeInTheDocument()
    await userEvent.click(within(sec).getByRole('button', { name: 'Todas' }))
    await userEvent.selectOptions(within(sec).getByLabelText('Filtrar por repo'), '')
    await userEvent.type(within(sec).getByLabelText('Filtrar por tabla'), 'custom')
    expect(rows()).toHaveLength(1)
    expect(within(sec).getByText('InvoiceRepo.listWithCustomer')).toBeInTheDocument()
    await userEvent.clear(within(sec).getByLabelText('Filtrar por tabla'))
    await userEvent.type(within(sec).getByLabelText('Filtrar por tabla'), 'nada')
    expect(within(sec).getByText('Ninguna consulta coincide con los filtros.')).toBeInTheDocument()
  })

  it('styles the tables highlighted by the agent', async () => {
    function SetHL() {
      const { setHighlights } = useHighlights()
      useEffect(() => { setHighlights([{ ids: ['postgres:invoices'], role: 'source' }]) }, [setHighlights])
      return null
    }
    const { container } = renderAt(<><SetHL /><DataModelPage /></>, '/w/acme/data', '/w/:workspace/data')
    expect(await screen.findByText('1 tabla resaltada por el agente')).toBeInTheDocument()
    await waitFor(() => expect(container.querySelector('.react-flow__node[data-id="postgres:invoices"] .er-node.is-selected')).not.toBeNull())
    expect(container.querySelector('.react-flow__node[data-id="postgres:customers"] .er-node.is-dimmed')).not.toBeNull()
  })

  it('explains what is detected when there are no tables, and normalizes null lists', async () => {
    mockFetch(routes({ databases: null, tables: null, relations: null, queries: null, sensitive: null }))
    render()
    expect(await screen.findByText('No se encontró un modelo de datos')).toBeInTheDocument()
    expect(screen.getByText('Modelos GORM, Prisma, SQLAlchemy, TypeORM y Django')).toBeInTheDocument()
    expect(screen.getByText(/0 tablas · 0 relaciones · 0 consultas · 0 puntos sensibles/)).toBeInTheDocument()
  })

  it('says so when the endpoint is not available yet', async () => {
    const base = mockFetch(routes(model))
    vi.stubGlobal('fetch', async (input: RequestInfo | URL) => (String(input).endsWith('/data-model')
      ? new Response(JSON.stringify({ error: 'not found' }), { status: 404 })
      : base(input)))
    render()
    expect(await screen.findByRole('alert')).toHaveTextContent('El servidor todavía no expone el modelo de datos')
  })
})

const coverage = {
  data_files: 4, covered_files: 2, gap_files: 2, needs_ai: true, query_only: ['mysql:payments'], unlinked_fks: [],
  gaps: [{ repo: 'billing-service', path: 'models/payment.js', line: 3, lines: 40, signals: ['Mongoose'], score: 15 }],
}
const aiModel: DataModel = {
  ...model,
  tables: [
    ...model.tables.map((t) => (t.id === 'postgres:customers'
      ? { ...t, columns: [...t.columns, col('phone', 'text', { ai: true, evidence: ev('invoices-core', 'src/main/java/acme/Customer.java', 14) })] }
      : t)),
    {
      id: 'postgres:refunds', name: 'refunds', db: 'infra:postgres', entity: 'Refund', sources: [], defined_in: ['invoices-core'], readers: [], writers: [], ai: true,
      columns: [col('invoice_id', 'uuid', { ai: true, fk: { table: 'postgres:invoices', column: 'id' }, evidence: ev('invoices-core', 'models/refund.js', 4) })],
      evidence: [ev('invoices-core', 'models/refund.js', 2)],
    },
  ],
  relations: [...model.relations, {
    id: 'postgres:refunds.invoice_id->postgres:invoices.id', from: 'postgres:refunds', from_column: 'invoice_id', to: 'postgres:invoices', to_column: 'id',
    kind: 'orm', cardinality: 'N:1', confidence: 'media', evidence: ev('invoices-core', 'models/refund.js', 4), ai: true,
  }],
  coverage,
  ai: { provider: 'agy', model: 'gemini', generated_at: '2026-12-16T10:00:00Z', pct: 27, tables: 1, columns: 2, relations: 1, dropped: 3, note: '' },
}

describe('DataModelPage · IA', () => {
  it('shows the AI pill with the percentage and marks AI tables, columns and relations', async () => {
    mockFetch(routes(aiModel))
    const { container } = render()
    const pill = await screen.findByText('Completado en un 27 % con IA · agy')
    expect(pill.getAttribute('title')).toMatch(/verificó contra el código.*3 propuestas sin evidencia se descartaron/)
    expect(screen.getByText('IA (verificado contra el código)')).toBeInTheDocument()
    // No coverage notice once the completion exists.
    expect(screen.queryByText('El análisis determinista no cubre todo el modelo')).not.toBeInTheDocument()
    await waitFor(() => expect(container.querySelector('.react-flow__node[data-id="postgres:refunds"] .er-node.is-ai')).not.toBeNull())
    const node = container.querySelector('.react-flow__node[data-id="postgres:refunds"]')!
    expect(node.getAttribute('aria-label')).toContain('agregada por IA')
    expect(within(node as HTMLElement).getByText('IA')).toBeInTheDocument()
    // Inspector: "Origen" column with the IA badge and the cited line of the column.
    const panel = await inspector('customers')
    expect(within(panel).getByRole('columnheader', { name: 'Origen' })).toBeInTheDocument()
    const row = within(panel).getByRole('rowheader', { name: 'phone' }).closest('tr')!
    expect(within(row).getByText('IA')).toBeInTheDocument()
    expect(within(row).getByRole('button', { name: 'Customer.java:14' })).toBeInTheDocument()
    expect(within(within(panel).getByRole('rowheader', { name: 'email' }).closest('tr')!).getByText('Código')).toBeInTheDocument()
  })

  it('says «Generado en un 100 % con IA» when the whole diagram comes from AI', async () => {
    mockFetch(routes({ ...aiModel, ai: { ...aiModel.ai, pct: 100 } }))
    render()
    expect(await screen.findByText('Generado en un 100 % con IA · agy')).toBeInTheDocument()
  })

  it('offers to complete with AI when coverage needs it, then refetches the merged model', async () => {
    let completed = false
    const calls: string[] = []
    const base = mockFetch({ ...routes(model), '/api/ai/status': { enabled: true, provider: 'agy', message: 'IA activa', checked: [] } })
    vi.stubGlobal('fetch', async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input)
      if (url.endsWith('/data-model/ai')) {
        calls.push(`${init?.method} ${url}`)
        completed = true
        return new Response(JSON.stringify(aiModel), { status: 200 })
      }
      if (url.endsWith('/data-model')) return new Response(JSON.stringify(completed ? aiModel : { ...model, coverage }), { status: 200 })
      return base(input)
    })
    render()
    const notice = await screen.findByRole('region', { name: 'Cobertura del modelo de datos' })
    expect(within(notice).getByText(/2 archivos con señales de datos sin tablas y 1 tabla vista solo en consultas/)).toBeInTheDocument()
    expect(within(notice).getByRole('button', { name: 'billing-service/models/payment.js:3' })).toBeInTheDocument()
    const btn = within(notice).getByRole('button', { name: 'Completar con IA' })
    await waitFor(() => expect(btn).toBeEnabled())
    await userEvent.click(btn)
    expect(await screen.findByText('Completado en un 27 % con IA · agy')).toBeInTheDocument()
    expect(calls).toEqual(['POST /api/workspaces/acme/data-model/ai'])
    expect(screen.queryByRole('region', { name: 'Cobertura del modelo de datos' })).not.toBeInTheDocument()
  })

  it('disables the AI button when AI is off, and offers «Generar con IA» on an empty model', async () => {
    mockFetch(routes({ databases: [], tables: [], relations: [], queries: [], sensitive: [], coverage: { ...coverage, query_only: [] } }))
    render()
    expect(await screen.findByText('No se encontró un modelo de datos')).toBeInTheDocument()
    const btn = screen.getByRole('button', { name: 'Generar con IA' })
    expect(btn).toBeDisabled()
    expect(screen.getByText('La IA está desactivada: no hay ningún proveedor disponible.')).toBeInTheDocument()
  })
})

describe('DataModelPage · NoSQL', () => {
  const nosql: DataModel = {
    ...model,
    databases: [...model.databases, { id: 'infra:mongodb', kind: 'mongodb', label: 'MongoDB', repos: ['invoices-core'], tables: 1 }, { id: 'infra:redis', kind: 'redis', label: 'Redis', repos: ['invoices-core'], tables: 0 }],
    tables: [...model.tables, {
      id: 'mongodb:events', name: 'events', db: 'infra:mongodb', kind: 'collection', entity: 'Event', sources: ['mongodb'], defined_in: ['invoices-core'],
      readers: ['invoices-core'], writers: [], columns: [], evidence: [ev('invoices-core', 'src/events.js', 3)],
    }],
    key_patterns: [
      { id: 'redis:session:*', pattern: 'session:*', structure: 'string', ttl: false, commands: ['SET', 'GET'], readers: ['invoices-core'], writers: ['invoices-core'], evidence: [ev('invoices-core', 'cache/cache.go', 6)] },
      { id: 'redis:jobs', pattern: 'jobs', structure: 'list', ttl: true, commands: ['LPUSH'], readers: [], writers: ['invoices-core'], evidence: [] },
    ],
  }

  it('labels collections in the ER and lists Redis key patterns apart', async () => {
    mockFetch(routes(nosql))
    const { container } = render()
    await inspector('customers')
    await waitFor(() => expect(container.querySelector('.react-flow__node[data-id="mongodb:events"]')).not.toBeNull())
    const node = container.querySelector('.react-flow__node[data-id="mongodb:events"]') as HTMLElement
    expect(node.getAttribute('aria-label')).toMatch(/^Colección events/)
    expect(within(node).getByText('colección')).toBeInTheDocument()
    expect(within(node).getByText('Campos no declarados')).toBeInTheDocument()
    const sec = screen.getByRole('region', { name: 'Claves de Redis' })
    expect(within(sec).getByText('2 patrones · 1 sin TTL')).toBeInTheDocument()
    const row = within(sec).getByRole('rowheader', { name: 'session:*' }).closest('tr')!
    expect(within(row).getByText('No')).toBeInTheDocument()
    expect(within(row).getByRole('button', { name: 'cache.go:6' })).toBeInTheDocument()
    fireEvent.click(node)
    expect(within(await inspector('events')).getByText('Colección seleccionada')).toBeInTheDocument()
  })

  it('shows only the key patterns when there are no tables', async () => {
    mockFetch(routes({ ...nosql, tables: [], relations: [], queries: [], sensitive: [] }))
    render()
    expect(await screen.findByRole('region', { name: 'Claves de Redis' })).toBeInTheDocument()
    expect(screen.queryByText('No se encontró un modelo de datos')).not.toBeInTheDocument()
  })
})

describe('data model helpers', () => {
  it('keeps keys and sensitive columns visible when capping columns', () => {
    const cols = Array.from({ length: 12 }, (_, i) => col(`c${i}`, 'text'))
    cols[11] = col('secret_token', 'text', { sensitive: 'secret' })
    const { shown, hidden } = visibleColumns({ ...model.tables[0]!, columns: [col('id', 'uuid', { pk: true }), ...cols] })
    expect(shown).toHaveLength(8)
    expect(hidden).toBe(5)
    expect(shown[0]!.name).toBe('id')
    expect(shown.some((c) => c.name === 'secret_token')).toBe(true)
  })

  it('explains ORM-only writes without inventing a function', () => {
    const q = { ...model.queries[0]!, op: 'ORM' as const, function: '' }
    expect(explainQuery(q, (id) => id.split(':')[1]!)).toBe('Escribe en invoices (JPA).')
  })

  it('lays out referencing tables left of referenced ones, one band per database', async () => {
    const l = await layoutER(model)
    expect(l.boxes.get('postgres:invoices')!.x).toBeLessThan(l.boxes.get('postgres:customers')!.x)
    expect(l.bands.map((b) => b.label)).toEqual(['PostgreSQL', 'MySQL'])
    expect(l.boxes.get('mysql:payments')!.y).toBeGreaterThan(l.bands[1]!.box.y)
  })
})

describe('big data models', () => {
  // 150 tables in 3 databases, ~260 relations, 32 columns each.
  const N = 150
  const id = (i: number) => `db${i % 3}:tbl_${i}`
  const bigModel: DataModel = {
    databases: [0, 1, 2].map((k) => ({ id: `infra:db${k}`, kind: 'postgres', label: `Base ${k}`, repos: ['core'], tables: N / 3 })),
    tables: Array.from({ length: N }, (_, i) => ({
      id: id(i), name: `tbl_${i}`, db: `infra:db${i % 3}`, entity: `Entity${i}`, sources: ['ddl'], defined_in: ['core'], readers: [], writers: [], evidence: [],
      columns: [
        col('id', 'bigint', { pk: true, nullable: false }),
        ...(i >= 3 ? [col('parent_id', 'bigint', { fk: { table: id(i - 3), column: 'id' } })] : []),
        ...Array.from({ length: 30 }, (_, j) => col(i === 77 && j === 0 ? 'special_col' : `field_${j}`, 'text')),
      ],
    })),
    relations: [],
    queries: [], sensitive: [], key_patterns: [],
  }
  const rel = (a: number, b: number) => ({ id: `${id(a)}->${id(b)}`, from: id(a), from_column: 'parent_id', to: id(b), to_column: 'id', kind: 'fk' as const, cardinality: 'N:1' as const, confidence: 'alta' as const, evidence: ev('core', 'db/schema.sql', 1) })
  for (let i = 3; i < N; i++) {
    bigModel.relations.push(rel(i, i - 3))
    if (i >= 6 && i % 2 === 0) bigModel.relations.push(rel(i, i - 6))
    if (i % 5 === 0 && i > 6) bigModel.relations.push(rel(i, i % 3))
  }
  const fixedId = (i: number) => bigModel.tables[i]!.id
  const nodeIds = (c: HTMLElement) => [...c.querySelectorAll('.react-flow__node[data-id]')].map((n) => n.getAttribute('data-id')!).filter((x) => !x.startsWith('band:') && !x.startsWith('label:'))

  beforeEach(() => { mockFetch(routes(bigModel)) })

  it('draws only the most connected tables first, in keys-only mode, and can show them all', async () => {
    const { container } = render()
    expect(await screen.findByRole('button', { name: `Mostrar todas (${N})` })).toBeInTheDocument()
    await waitFor(() => expect(nodeIds(container).length).toBeGreaterThan(0))
    const first = nodeIds(container)
    expect(first.length).toBeLessThanOrEqual(41)
    expect(screen.getByText(/Mostrando las 40 más conectadas/)).toBeInTheDocument()
    // Hubs (most relations) are in; keys-only columns: no plain fields drawn.
    expect(first).toContain(fixedId(0))
    expect(screen.getByRole('button', { name: 'Solo claves' })).toHaveAttribute('aria-pressed', 'true')
    const node = container.querySelector(`.react-flow__node[data-id="${fixedId(0)}"]`) as HTMLElement
    expect(within(node).queryByText('field_0')).not.toBeInTheDocument()
    expect(within(node).getByText('+30 columnas')).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: `Mostrar todas (${N})` }))
    await waitFor(() => expect(nodeIds(container)).toHaveLength(N))
    await userEvent.click(screen.getByRole('button', { name: 'Mostrar solo las principales' }))
    await waitFor(() => expect(nodeIds(container).length).toBeLessThanOrEqual(41))
  })

  it('search filters the tables by name, entity or column', async () => {
    const { container } = render()
    await waitFor(() => expect(nodeIds(container).length).toBeGreaterThan(0))
    await userEvent.type(screen.getByRole('searchbox', { name: 'Buscar tablas' }), 'special')
    await waitFor(() => expect(nodeIds(container)).toEqual([fixedId(77)]))
    expect(screen.getByText('1 tabla coincide')).toBeInTheDocument()
    await userEvent.clear(screen.getByRole('searchbox', { name: 'Buscar tablas' }))
    await userEvent.type(screen.getByRole('searchbox', { name: 'Buscar tablas' }), 'Entity14')
    await waitFor(() => expect(nodeIds(container).sort()).toEqual([fixedId(14), ...Array.from({ length: 10 }, (_, k) => fixedId(140 + k))].sort()))
    await userEvent.clear(screen.getByRole('searchbox', { name: 'Buscar tablas' }))
    await userEvent.type(screen.getByRole('searchbox', { name: 'Buscar tablas' }), 'zzz')
    expect(await screen.findByText('Ninguna tabla coincide con «zzz».')).toBeInTheDocument()
    await userEvent.click(screen.getByRole('button', { name: 'Limpiar búsqueda' }))
    await waitFor(() => expect(nodeIds(container).length).toBe(40))
  })

  it('focus mode shows the table and its direct neighbors only, and can be exited', async () => {
    const { container } = render()
    await waitFor(() => expect(nodeIds(container).length).toBeGreaterThan(0))
    // Enter in the search focuses the best match.
    await userEvent.type(screen.getByRole('searchbox', { name: 'Buscar tablas' }), 'tbl_77{Enter}')
    await inspector('tbl_77')
    await waitFor(() => expect(nodeIds(container).sort()).toEqual([fixedId(74), fixedId(77), fixedId(80)].sort()))
    expect(screen.getByText(/y 2 tablas relacionadas/)).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Solo tbl_77 y relacionadas' })).toHaveAttribute('aria-pressed', 'true')
    // Clicking a neighbor moves the focus to it.
    fireEvent.click(container.querySelector(`.react-flow__node[data-id="${fixedId(80)}"]`)!)
    await inspector('tbl_80')
    await waitFor(() => expect(nodeIds(container).sort()).toEqual([2, 74, 77, 80, 83, 86].map(fixedId).sort()))
    await userEvent.click(screen.getByRole('button', { name: 'Volver a todas' }))
    await waitFor(() => expect(nodeIds(container).length).toBeGreaterThan(3))
    expect(screen.getByRole('button', { name: 'Solo tbl_80 y relacionadas' })).toHaveAttribute('aria-pressed', 'false')
  })
})

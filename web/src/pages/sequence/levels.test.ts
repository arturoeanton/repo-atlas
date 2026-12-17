import { describe, expect, it } from 'vitest'
import type { Flow, FlowStep, Participant } from '../../api/types'
import { nativeLevel, project, remap } from './levels'

const ev = (path: string, line: number) => ({ repo: 'catalog', path, line, snippet: '' })
const cmp = (name: string, repo = 'catalog'): Participant => ({ id: `cmp:${repo}:${name}`, label: name, kind: 'component', repo, lang: 'C#' })
const actor: Participant = { id: 'actor:client', label: 'Cliente', kind: 'actor' }
const pg: Participant = { id: 'infra:postgres', label: 'PostgreSQL', kind: 'infra' }
const gw: Participant = { id: 'repo:gateway', label: 'gateway', kind: 'repo', repo: 'gateway' }
const step = (n: number, from: string, to: string, label: string, kind: FlowStep['kind'], line: number, fns: Partial<FlowStep> = {}): FlowStep =>
  ({ n, from, to, label, kind, confidence: 'alta', evidence: ev('Api/Products.cs', line), ...fns })
const arrows = (f: Flow) => f.steps.map((s) => `${s.n} ${s.from} -> ${s.to} ${s.label}`)

// One repo: the analysis draws it class by class.
const local: Flow = {
  id: 'f1', name: 'Get', detected_name: 'Get', entry_id: 'e1', kind: 'http', trigger: 'GET /products/{id}', repos: ['catalog'], infra: ['PostgreSQL'],
  functions: {}, confidence: 'alta', critical: false,
  participants: [actor, cmp('ProductsController'), cmp('ProductService'), pg],
  steps: [
    step(1, 'actor:client', 'cmp:catalog:ProductsController', 'GET /products/{id}', 'call', 12, { handler: 'Get', to_fn: 'Get' }),
    step(2, 'cmp:catalog:ProductsController', 'cmp:catalog:ProductService', 'ProductService.Find()', 'call', 14, { from_fn: 'Get', to_fn: 'Find' }),
    step(3, 'cmp:catalog:ProductService', 'infra:postgres', 'SQL · select · products', 'call', 41, { from_fn: 'Load' }),
    step(4, 'cmp:catalog:ProductsController', 'actor:client', '404 Not Found', 'error', 16),
  ],
}
// The detail adds the call that stays inside ProductService.
local.detail = {
  participants: local.participants,
  steps: [
    local.steps[0]!, local.steps[1]!,
    step(3, 'cmp:catalog:ProductService', 'cmp:catalog:ProductService', 'ProductService.Load()', 'call', 30, { from_fn: 'Find', to_fn: 'Load' }),
    { ...local.steps[2]!, n: 4 }, { ...local.steps[3]!, n: 5 },
  ],
}

// Two repos: the analysis draws it service by service and keeps the detail.
const cross: Flow = {
  ...local, id: 'f2', cross_repo: true, repos: ['catalog', 'gateway'],
  participants: [{ id: 'repo:catalog', label: 'catalog', kind: 'repo', repo: 'catalog' }, gw],
  steps: [
    step(1, 'repo:catalog', 'repo:gateway', 'IRepositoryClient.QueryAsync()', 'call', 33),
    step(2, 'repo:gateway', 'repo:catalog', 'respuesta', 'return', 33),
  ],
  detail: {
    participants: [actor, cmp('ProductsController'), cmp('ProductService'), gw],
    steps: [
      step(1, 'actor:client', 'cmp:catalog:ProductsController', 'GET /products/{id}', 'call', 12, { handler: 'Get', to_fn: 'Get' }),
      step(2, 'cmp:catalog:ProductsController', 'cmp:catalog:ProductService', 'ProductService.Find()', 'call', 14, { from_fn: 'Get', to_fn: 'Find' }),
      step(3, 'cmp:catalog:ProductService', 'repo:gateway', 'IRepositoryClient.QueryAsync()', 'call', 33, { from_fn: 'Find' }),
      step(4, 'repo:gateway', 'cmp:catalog:ProductService', 'respuesta', 'return', 33, { to_fn: 'Find' }),
    ],
  },
}

describe('sequence levels', () => {
  it('a flow is drawn as analyzed at its own level', () => {
    expect(nativeLevel(local)).toBe('class')
    expect(nativeLevel(cross)).toBe('service')
    expect(project(local, 'class').flow).toBe(local)
    expect(project(cross, 'service').flow).toBe(cross)
  })

  it('service by service: one lifeline per repo, nothing that stays inside one', () => {
    const v = project(local, 'service')
    expect(arrows(v.flow)).toEqual([
      '1 actor:client -> repo:catalog GET /products/{id}',
      '2 repo:catalog -> infra:postgres SQL · select · products',
      '3 repo:catalog -> actor:client 404 Not Found',
    ])
    expect(v.flow.participants.map((p) => `${p.id}/${p.kind}`)).toEqual(['actor:client/actor', 'repo:catalog/repo', 'infra:postgres/infra'])
    // What was found on the query stays on the query.
    expect(remap({ 3: 'n+1', 2: 'x' }, v.origin)).toEqual({ 2: 'n+1' })
  })

  it('class by class: the detail of a flow that crosses repos', () => {
    const v = project(cross, 'class')
    expect(arrows(v.flow)).toEqual([
      '1 actor:client -> cmp:catalog:ProductsController GET /products/{id}',
      '2 cmp:catalog:ProductsController -> cmp:catalog:ProductService ProductService.Find()',
      '3 cmp:catalog:ProductService -> repo:gateway IRepositoryClient.QueryAsync()',
      '4 repo:gateway -> cmp:catalog:ProductService respuesta',
    ])
    expect(remap({ 1: 'sin timeout' }, v.origin)).toEqual({ 3: 'sin timeout' })
    expect(v.same).toBe(false)
  })

  it('method by method: each function is a lifeline, also inside a class', () => {
    const v = project(local, 'method')
    expect(arrows(v.flow)).toEqual([
      '1 actor:client -> cmp:catalog:ProductsController#Get GET /products/{id}',
      '2 cmp:catalog:ProductsController#Get -> cmp:catalog:ProductService#Find ProductService.Find()',
      '3 cmp:catalog:ProductService#Find -> cmp:catalog:ProductService#Load ProductService.Load()',
      '4 cmp:catalog:ProductService#Load -> infra:postgres SQL · select · products',
      '5 cmp:catalog:ProductsController#Get -> actor:client 404 Not Found',
    ])
    const find = v.flow.participants.find((p) => p.id.endsWith('#Find'))!
    expect([find.label, find.subtitle, find.kind]).toEqual(['Find()', 'ProductService · catalog', 'component'])
    expect(remap({ 3: 'n+1' }, v.origin)).toEqual({ 4: 'n+1' })
    expect(arrows(project(cross, 'method').flow)[2]).toBe('3 cmp:catalog:ProductService#Find -> repo:gateway IRepositoryClient.QueryAsync()')
  })

  it('says so when a level has nothing finer to show', () => {
    const old: Flow = { ...cross, detail: undefined }
    expect(project(old, 'class').same).toBe(true)
    expect(project(old, 'class').flow).toBe(old)
    const plain: Flow = { ...local, detail: undefined, steps: local.steps.map((s) => ({ ...s, from_fn: undefined, to_fn: undefined, handler: undefined })) }
    expect(project(plain, 'method').same).toBe(true)
  })
})

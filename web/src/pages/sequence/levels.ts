import type { Flow, FlowStep, Participant } from '../../api/types'

/** How fine a sequence is read: service to service (the architect's view),
 *  class to class, or method to method (the engineer's). */
export type Level = 'service' | 'class' | 'method'

export const LEVELS: { value: Level; label: string; title: string }[] = [
  { value: 'service', label: 'Servicios', title: 'De servicio a servicio: qué repos, bases y sistemas participan' },
  { value: 'class', label: 'Clases', title: 'De clase a clase: los componentes del código que recorre el flujo' },
  { value: 'method', label: 'Métodos', title: 'De método a método: qué función llama a cuál' },
]

/** The level the analysis itself draws a flow at: one that crosses repos is
 *  read service by service, one that stays in a repo class by class. */
export function nativeLevel(flow: Flow): Level {
  return flow.cross_repo ? 'service' : 'class'
}

export interface Projection {
  flow: Flow
  /** step number shown → step number of the flow as analyzed (findings and
   *  queries are attached to those) */
  origin: Map<number, number>
  /** the level asked for has nothing finer to show in this flow */
  same: boolean
}

const keyOf = (s: FlowStep) => `${s.kind}|${s.label}|${s.evidence?.path ?? ''}|${s.evidence?.line ?? 0}`

/** project redraws a flow at a level. Nothing is invented: each level only
 *  groups or splits the steps the analysis found. */
export function project(flow: Flow, level: Level): Projection {
  const native = nativeLevel(flow)
  const identity = (same = false): Projection => ({ flow, origin: new Map((flow.steps ?? []).map((s) => [s.n, s.n])), same })
  // The finest steps the analysis keeps: the detail (class by class, with
  // the calls inside each class) when there is one, else the flow itself.
  const fine = flow.detail ?? { participants: flow.participants ?? [], steps: flow.steps ?? [] }
  const originOf = () => {
    const byKey = new Map<string, number>()
    for (const s of flow.steps ?? []) if (!byKey.has(keyOf(s))) byKey.set(keyOf(s), s.n)
    return (s: FlowStep) => (flow.detail ? byKey.get(keyOf(s)) : s.n)
  }
  const build = (participants: Participant[], steps: FlowStep[], src: FlowStep[]): Projection => {
    const from = originOf()
    const origin = new Map<number, number>()
    const out = steps.map((s, i) => {
      const o = from(src[i])
      if (o !== undefined) origin.set(i + 1, o)
      return { ...s, n: i + 1 }
    })
    const used = new Set(out.flatMap((s) => [s.from, s.to]))
    return { flow: { ...flow, participants: participants.filter((p) => used.has(p.id)), steps: out }, origin, same: false }
  }

  if (level === 'service') {
    if (native === 'service') return identity()
    // One lifeline per repo; what stays inside a repo is not an arrow.
    const parts = new Map<string, Participant>()
    const to = new Map<string, string>()
    for (const p of fine.participants) {
      if (p.kind !== 'component' || !p.repo) { parts.set(p.id, p); continue }
      const id = `repo:${p.repo}`
      to.set(p.id, id)
      if (!parts.has(id)) parts.set(id, { id, label: p.repo, kind: 'repo', lang: p.lang, repo: p.repo, subtitle: 'servicio' })
    }
    const steps: FlowStep[] = [], src: FlowStep[] = []
    for (const s of fine.steps) {
      const a = to.get(s.from) ?? s.from, b = to.get(s.to) ?? s.to
      if (a === b) continue
      steps.push({ ...s, from: a, to: b })
      src.push(s)
    }
    return build([...parts.values()], steps, src)
  }

  if (level === 'class') {
    if (native === 'class') return identity()
    if (!flow.detail) return identity(true)
    const between = fine.steps.filter((s) => s.from !== s.to)
    return build(fine.participants, between, between)
  }

  // Method by method: each function of a component is its own lifeline.
  const byId = new Map(fine.participants.map((p) => [p.id, p]))
  const parts = new Map<string, Participant>()
  const last = new Map<string, string>()
  let split = false
  const end = (id: string, fn: string | undefined): string => {
    const p = byId.get(id)
    if (!p) return id
    const name = p.kind === 'component' ? fn ?? last.get(id) : undefined
    if (!name) { parts.set(id, p); return id }
    last.set(id, name)
    split = true
    const mid = `${id}#${name}`
    if (!parts.has(mid)) parts.set(mid, { ...p, id: mid, label: `${name}()`, subtitle: `${p.label} · ${p.repo ?? ''}`.replace(/ · $/, '') })
    return mid
  }
  const steps = fine.steps.map((s) => {
    const from = end(s.from, s.from_fn)
    const to = end(s.to, s.to_fn ?? (s.kind === 'call' || s.kind === 'event' ? s.handler : undefined))
    return { ...s, from, to }
  })
  if (!split) return { ...project(flow, 'class'), same: true }
  // Lifelines in the order the flow reaches them.
  const order: Participant[] = []
  const seen = new Set<string>()
  for (const s of steps) for (const id of [s.from, s.to]) if (!seen.has(id) && parts.has(id)) { seen.add(id); order.push(parts.get(id)!) }
  return build(order, steps, fine.steps)
}

/** remap moves what is keyed by the analyzed step number to the numbers of a
 *  projection. */
export function remap<T>(by: Record<string, T> | undefined, origin: Map<number, number>): Record<string, T> {
  const out: Record<string, T> = {}
  if (!by) return out
  for (const [n, o] of origin) if (by[String(o)] !== undefined && out[String(n)] === undefined) out[String(n)] = by[String(o)]
  return out
}

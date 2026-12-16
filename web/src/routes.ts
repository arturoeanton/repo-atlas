// Route chunks: every view is code-split (xyflow + elkjs only load with the graph views).
// The same loaders prefetch a tab's chunk on hover/focus.
import { lazy } from 'react'
import type React from 'react'

export const loaders = {
  login: () => import('./pages/Login'),
  repos: () => import('./pages/Repos'),
  summary: () => import('./pages/Summary'),
  theory: () => import('./pages/Theory'),
  topology: () => import('./pages/Topology'),
  sequence: () => import('./pages/Sequence'),
  states: () => import('./pages/States'),
  data: () => import('./pages/DataModel'),
  classes: () => import('./pages/Classes'),
  'use-cases': () => import('./pages/UseCases'),
  security: () => import('./pages/Security'),
  quality: () => import('./pages/Quality'),
  metrics: () => import('./pages/Metrics'),
  people: () => import('./pages/People'),
  packages: () => import('./pages/Packages'),
} as const

export type RouteKey = keyof typeof loaders

const prefetched = new Set<RouteKey>()
/** Loads a view's chunk ahead of navigation (once). */
export function prefetchRoute(k: RouteKey) {
  if (prefetched.has(k)) return
  prefetched.add(k)
  void loaders[k]().catch(() => prefetched.delete(k))
}

export const Pages = Object.fromEntries(
  Object.entries(loaders).map(([k, load]) => [k, lazy(load)]),
) as unknown as { [K in RouteKey]: React.LazyExoticComponent<() => React.ReactElement> }

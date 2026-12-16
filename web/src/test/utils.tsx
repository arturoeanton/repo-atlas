import type { ReactElement } from 'react'
import { render } from '@testing-library/react'
import { MemoryRouter, Route, Routes } from 'react-router-dom'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { vi } from 'vitest'
import { FileViewerProvider } from '../components/FileViewer'
import { HighlightProvider } from '../components/Highlight'

/** Mocks fetch: keys are URL prefixes (longest match wins), values are JSON bodies. */
export function mockFetch(routes: Record<string, unknown>) {
  const fn = vi.fn(async (input: RequestInfo | URL) => {
    const url = typeof input === 'string' ? input : input.toString()
    const key = Object.keys(routes).filter((k) => url.startsWith(k)).sort((a, b) => b.length - a.length)[0]
    if (key === undefined) return new Response(JSON.stringify({ error: `no mock for ${url}` }), { status: 404 })
    return new Response(JSON.stringify(routes[key]), { status: 200, headers: { 'Content-Type': 'application/json' } })
  })
  vi.stubGlobal('fetch', fn)
  return fn
}

/** Renders a page at a route with all providers. */
export function renderAt(ui: ReactElement, path: string, pattern: string) {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(
    <QueryClientProvider client={qc}>
      <MemoryRouter initialEntries={[path]}>
        <FileViewerProvider>
          <HighlightProvider>
            <Routes><Route path={pattern} element={ui} /></Routes>
          </HighlightProvider>
        </FileViewerProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  )
}

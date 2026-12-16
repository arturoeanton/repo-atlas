import { afterEach, describe, expect, it, vi } from 'vitest'
import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { Route, Routes } from 'react-router-dom'
import { mockFetch, renderAt } from '../test/utils'
import LoginPage from './Login'

const ui = (
  <Routes>
    <Route path="/login" element={<LoginPage />} />
    <Route path="/repos" element={<div>pantalla repos</div>} />
    <Route path="/w/:ws/topology" element={<div>pantalla topología</div>} />
  </Routes>
)

const cfg = (over: Partial<{ oauth: boolean; token_login: boolean; dev_token: boolean; demo: boolean }> = {}) =>
  ({ oauth: true, token_login: true, dev_token: false, demo: false, ...over })

/** Like mockFetch but lets a route answer with an HTTP error, and records POST bodies. */
function mockWithError(routes: Record<string, unknown>, errors: Record<string, [number, string]>) {
  const fn = vi.fn(async (input: RequestInfo | URL) => {
    const url = typeof input === 'string' ? input : input.toString()
    const ek = Object.keys(errors).find((k) => url.startsWith(k))
    if (ek) return new Response(JSON.stringify({ error: errors[ek]![1] }), { status: errors[ek]![0] })
    const key = Object.keys(routes).filter((k) => url.startsWith(k)).sort((a, b) => b.length - a.length)[0]
    if (key === undefined) return new Response(JSON.stringify({ error: 'no autenticado' }), { status: 401 })
    return new Response(JSON.stringify(routes[key]), { status: 200 })
  })
  vi.stubGlobal('fetch', fn)
  return fn
}

afterEach(() => { vi.unstubAllGlobals() })

describe('LoginPage', () => {
  it('renders the mock copy and a real GitHub OAuth link', async () => {
    mockFetch({ '/api/auth/config': cfg() })
    renderAt(ui, '/login', '/*')
    expect(screen.getByRole('heading', { name: 'Iniciar sesión' })).toBeInTheDocument()
    expect(screen.getByText('gh auth token | repoatlas login')).toBeInTheDocument()
    const gh = await screen.findByRole('link', { name: 'Continuar con GitHub' })
    expect(gh).toHaveAttribute('href', '/api/auth/github')
    expect(screen.queryByRole('button', { name: 'Entrar en modo desarrollo' })).not.toBeInTheDocument()
  })

  it('disables GitHub OAuth when the server has no OAuth app and shows the dev button', async () => {
    mockFetch({ '/api/auth/config': cfg({ oauth: false, demo: true }) })
    renderAt(ui, '/login', '/*')
    expect(await screen.findByRole('button', { name: 'Entrar en modo desarrollo' })).toBeInTheDocument()
    expect(screen.getByRole('button', { name: 'Continuar con GitHub' })).toBeDisabled()
    expect(screen.queryByRole('link', { name: 'Continuar con GitHub' })).not.toBeInTheDocument()
  })

  it('shows the ?error= message', async () => {
    mockFetch({ '/api/auth/config': cfg() })
    renderAt(ui, '/login?error=oauth', '/*')
    expect(screen.getByRole('alert')).toHaveTextContent('GitHub no autorizó el acceso')
  })

  it('posts the pasted token and shows the API error', async () => {
    const fn = mockWithError({ '/api/auth/config': cfg() }, { '/api/auth/token': [401, 'token de GitHub inválido'] })
    renderAt(ui, '/login', '/*')
    await userEvent.type(screen.getByLabelText(/O pega el token de/), '  gho_abc  ')
    await userEvent.click(screen.getByRole('button', { name: 'Conectar' }))
    expect(await screen.findByRole('alert')).toHaveTextContent('token de GitHub inválido')
    const call = fn.mock.calls.find(([u]) => String(u) === '/api/auth/token')!
    const init = (call as unknown as [string, RequestInit])[1]
    expect(init.method).toBe('POST')
    expect(JSON.parse(String(init.body))).toEqual({ token: 'gho_abc' })
    expect((init.headers as Record<string, string>)['X-Requested-With']).toBe('repoatlas')
  })

  it('asks for a token instead of posting an empty one', async () => {
    const fn = mockFetch({ '/api/auth/config': cfg() })
    renderAt(ui, '/login', '/*')
    await userEvent.click(screen.getByRole('button', { name: 'Conectar' }))
    expect(screen.getByRole('alert')).toHaveTextContent('Pega el token')
    expect(fn.mock.calls.some(([u]) => String(u) === '/api/auth/token')).toBe(false)
  })

  it('dev login navigates to ?next=', async () => {
    let logged = false
    const fn = vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input)
      if (url === '/api/auth/config') return new Response(JSON.stringify(cfg({ demo: true })))
      if (url === '/api/auth/dev') { logged = true; return new Response(JSON.stringify({ login: 'demo' })) }
      if (url === '/api/me') return logged ? new Response(JSON.stringify({ id: 1, login: 'demo' })) : new Response('{"error":"x"}', { status: 401 })
      return new Response('{}', { status: 404 })
    })
    vi.stubGlobal('fetch', fn)
    renderAt(ui, '/login?next=%2Fw%2Facme%2Ftopology', '/*')
    await userEvent.click(await screen.findByRole('button', { name: 'Entrar en modo desarrollo' }))
    expect(await screen.findByText('pantalla topología')).toBeInTheDocument()
  })

  it('ignores external ?next= targets', async () => {
    mockFetch({ '/api/auth/config': cfg(), '/api/auth/token': { login: 'x' }, '/api/me': { id: 1, login: 'x' } })
    renderAt(ui, '/login?next=%2F%2Fevil.example', '/*')
    // Already signed in (useMe succeeds): redirected to the safe default.
    expect(await screen.findByText('pantalla repos')).toBeInTheDocument()
  })
})

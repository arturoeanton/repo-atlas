import { Suspense, type ReactElement } from 'react'
import { Link, Navigate, Route, Routes } from 'react-router-dom'
import { RequireAuth } from './components/RequireAuth'
import { Loading } from './components/Status'
import { Pages } from './routes'

const authed = (el: ReactElement) => <RequireAuth>{el}</RequireAuth>

/** Unknown route: a calm 404 with a way back. */
export function NotFoundPage() {
  return (
    <main className="page" style={{ minHeight: '100vh', background: 'var(--bg)' }}>
      <div className="card ra-notfound" role="alert">
        <h1 className="page-title" style={{ fontSize: 22 }}>Página no encontrada</h1>
        <p>La dirección no corresponde a ninguna vista de RepoAtlas.</p>
        <Link className="btn btn-sm" to="/repos">Ir a Repositorios</Link>
      </div>
    </main>
  )
}

export function AppRoutes() {
  const P = Pages
  const UseCases = P['use-cases']
  return (
    <Suspense fallback={<main className="page"><Loading label="Cargando la vista…" /></main>}>
      <Routes>
        <Route path="/" element={<Navigate to="/repos" replace />} />
        <Route path="/login" element={<P.login />} />
        <Route path="/repos" element={authed(<P.repos />)} />
        <Route path="/w/:workspace" element={<Navigate to="summary" replace />} />
        <Route path="/w/:workspace/summary" element={authed(<P.summary />)} />
        <Route path="/w/:workspace/topology" element={authed(<P.topology />)} />
        <Route path="/w/:workspace/sequence" element={authed(<P.sequence />)} />
        <Route path="/w/:workspace/sequence/:flow" element={authed(<P.sequence />)} />
        <Route path="/w/:workspace/states" element={authed(<P.states />)} />
        <Route path="/w/:workspace/states/:machine" element={authed(<P.states />)} />
        <Route path="/w/:workspace/data" element={authed(<P.data />)} />
        <Route path="/w/:workspace/classes" element={authed(<P.classes />)} />
        <Route path="/w/:workspace/theory" element={authed(<P.theory />)} />
        <Route path="/w/:workspace/use-cases" element={authed(<UseCases />)} />
        <Route path="/w/:workspace/security" element={authed(<P.security />)} />
        <Route path="/w/:workspace/quality" element={authed(<P.quality />)} />
        <Route path="/w/:workspace/metrics" element={authed(<P.metrics />)} />
        <Route path="/w/:workspace/people" element={authed(<P.people />)} />
        <Route path="/r/:repo/packages" element={authed(<P.packages />)} />
        <Route path="*" element={<NotFoundPage />} />
      </Routes>
    </Suspense>
  )
}

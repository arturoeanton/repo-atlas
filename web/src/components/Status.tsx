// Shared loading / error states: one look for every view.
import { ApiError, errorMessage } from '../api/client'

/** Skeleton card with a visible label (announced politely). */
export function Loading({ label = 'Cargando…' }: { label?: string }) {
  return (
    <div className="card ra-loading" role="status" aria-live="polite">
      <div className="ra-sk" aria-hidden="true"><span /><span /><span /></div>
      <p>{label}</p>
    </div>
  )
}

/** Error with a human message and «Reintentar» when retrying can help. */
export function QueryError({ error, onRetry, what }: { error: unknown; onRetry?: () => void; what?: string }) {
  const status = error instanceof ApiError ? error.status : 0
  const retryable = !!onRetry && status !== 401 && status !== 403 && status !== 404
  return (
    <div className="error-box ra-error" role="alert">
      <span>{what ? `No se pudo cargar ${what}: ` : ''}{errorMessage(error)}</span>
      {retryable && <button type="button" className="btn btn-sm" onClick={onRetry}>Reintentar</button>}
    </div>
  )
}

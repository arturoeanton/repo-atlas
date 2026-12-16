import { useState } from 'react'
import { errorMessage } from '../api/client'
import { Icon } from './Icon'
import { useMenu } from './useMenu'

export const reportURL = (workspace: string, ext: 'md' | 'html' | 'pdf') =>
  `/api/workspaces/${encodeURIComponent(workspace)}/report.${ext}`

/** filename from Content-Disposition, or a sensible default. */
function filenameOf(res: Response, fallback: string) {
  const m = /filename="([^"]+)"/.exec(res.headers.get('Content-Disposition') ?? '')
  return m?.[1] ?? fallback
}

/** Downloads a report through fetch (session cookie) → blob → <a download>. */
export async function downloadReport(workspace: string, ext: 'md' | 'pdf') {
  const res = await fetch(reportURL(workspace, ext), { credentials: 'same-origin', headers: { 'X-Requested-With': 'repoatlas' } })
  if (!res.ok) {
    let msg = `Error ${res.status}`
    try {
      const body = await res.json()
      msg = body.message ?? body.error ?? msg
    } catch { /* not JSON */ }
    throw new Error(msg)
  }
  const blob = await res.blob()
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = filenameOf(res, `repoatlas-${workspace}.${ext}`)
  document.body.appendChild(a)
  a.click()
  a.remove()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}

type Busy = '' | 'pdf' | 'md'

/** «Exportar informe»: the whole analysis as PDF, Markdown or a printable HTML page. */
export function ReportMenu({ workspace }: { workspace: string }) {
  const { open, setOpen, ref, button, onKeyDown } = useMenu()
  const [busy, setBusy] = useState<Busy>('')
  const [error, setError] = useState('')

  const run = async (ext: 'pdf' | 'md') => {
    setOpen(false)
    setError('')
    setBusy(ext)
    try {
      await downloadReport(workspace, ext)
    } catch (e) {
      setError(errorMessage(e))
    } finally {
      setBusy('')
    }
  }

  const item = { border: 0, justifyContent: 'flex-start', gap: 10, height: 'auto', padding: '8px 10px', textAlign: 'left' as const, width: '100%' }
  const sub = { display: 'block', fontSize: 12, fontWeight: 400, color: 'var(--text-2)' }
  return (
    <div ref={ref} style={{ position: 'relative' }} onKeyDown={onKeyDown}>
      <button ref={button} type="button" className="btn" aria-haspopup="menu" aria-expanded={open} onClick={() => setOpen(!open)} disabled={busy !== ''}>
        <Icon name="file" />
        <span>{busy === 'pdf' ? 'Generando PDF…' : busy === 'md' ? 'Generando…' : 'Exportar informe'}</span>
      </button>
      {open && (
        <div className="card" role="menu" aria-label="Exportar informe" style={{ position: 'absolute', right: 0, top: 46, padding: 6, zIndex: 30, minWidth: 280, display: 'flex', flexDirection: 'column', gap: 2, boxShadow: '0 8px 24px rgba(14,17,22,.12)' }}>
          <button type="button" role="menuitem" className="btn btn-sm" style={item} onClick={() => run('pdf')}>
            <Icon name="download" />
            <span><span>Informe completo · PDF</span><span style={sub}>A4, listo para compartir</span></span>
          </button>
          <button type="button" role="menuitem" className="btn btn-sm" style={item} onClick={() => run('md')}>
            <Icon name="download" />
            <span><span>Informe completo · Markdown</span><span style={sub}>Con diagramas Mermaid y citas</span></span>
          </button>
          <a role="menuitem" className="btn btn-sm" style={item} href={reportURL(workspace, 'html')} target="_blank" rel="noopener noreferrer" onClick={() => setOpen(false)}>
            <Icon name="globe" />
            <span><span>Ver informe (HTML)</span><span style={sub}>Se abre en una pestaña nueva</span></span>
          </a>
        </div>
      )}
      {busy === 'pdf' && (
        <div role="status" className="card" style={{ position: 'absolute', right: 0, top: 46, padding: '8px 12px', zIndex: 20, minWidth: 280, fontSize: 13, color: 'var(--text-2)', boxShadow: '0 8px 24px rgba(14,17,22,.12)' }}>
          Generando PDF… puede tardar ~20 s
        </div>
      )}
      {error && (
        <div role="alert" className="error-box" style={{ position: 'absolute', right: 0, top: 46, zIndex: 20, width: 340, fontSize: 13, display: 'flex', gap: 8, alignItems: 'flex-start', boxShadow: '0 8px 24px rgba(14,17,22,.12)' }}>
          <Icon name="alert" />
          <span style={{ flex: 1 }}>{error}</span>
          <button type="button" aria-label="Cerrar" onClick={() => setError('')} style={{ border: 0, background: 'transparent', color: 'inherit', cursor: 'pointer', padding: 0 }}><Icon name="close" size={14} /></button>
        </div>
      )}
    </div>
  )
}

import { useEffect, useRef, useState, type KeyboardEvent } from 'react'
import { errorMessage } from '../api/client'
import { Icon } from './Icon'
import { useDialog } from './useDialog'

type Ext = 'md' | 'html' | 'pdf'

/**
 * Sections of the report, in its order: ids from internal/report/build.go
 * (Build) and internal/api/summary.go (repos-resumen). The theory has no
 * section of its own: its sentence, critical chain and key files are part of
 * the executive summary.
 */
export const REPORT_SECTIONS: [string, string][] = [
  ['resumen', 'Resumen ejecutivo y teoría'],
  ['repos-resumen', 'Qué hace cada repo'],
  ['topologia', 'Topología'],
  ['endpoints', 'Catálogo de endpoints'],
  ['flujos', 'Flujos y secuencias'],
  ['estados', 'Máquinas de estado'],
  ['casos-de-uso', 'Casos de uso'],
  ['datos', 'Modelo de datos'],
  ['seguridad', 'Seguridad'],
  ['calidad', 'Calidad'],
  ['metricas', 'Métricas'],
  ['monorepo', 'Monorepo'],
  ['personas', 'Personas y contexto'],
  ['apendice', 'Apéndice: método y límites'],
]
const ALL = REPORT_SECTIONS.map(([id]) => id)

/** Report URL; sections is omitted when it is the whole report. */
export const reportURL = (workspace: string, ext: Ext, sections?: string[]) => {
  const base = `/api/workspaces/${encodeURIComponent(workspace)}/report.${ext}`
  return sections && sections.length < ALL.length ? `${base}?sections=${encodeURIComponent(sections.join(','))}` : base
}

/** filename from Content-Disposition, or a sensible default. */
function filenameOf(res: Response, fallback: string) {
  const m = /filename="([^"]+)"/.exec(res.headers.get('Content-Disposition') ?? '')
  return m?.[1] ?? fallback
}

/** Downloads a report through fetch (session cookie) → blob → <a download>. */
export async function downloadReport(workspace: string, ext: 'md' | 'pdf', sections?: string[]) {
  const res = await fetch(reportURL(workspace, ext, sections), { credentials: 'same-origin', headers: { 'X-Requested-With': 'repoatlas' } })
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

const FORMATS: { ext: Ext; title: string; sub: string; icon: string }[] = [
  { ext: 'pdf', title: 'PDF', sub: 'A4, listo para compartir', icon: 'download' },
  { ext: 'md', title: 'Markdown', sub: 'Con diagramas Mermaid y citas', icon: 'download' },
  { ext: 'html', title: 'HTML', sub: 'Se abre en una pestaña nueva', icon: 'globe' },
]

/** «Exportar informe»: a dialog to pick the format and the sections. */
export function ReportMenu({ workspace }: { workspace: string }) {
  const [open, setOpen] = useState(false)
  const [busy, setBusy] = useState<'' | 'pdf' | 'md'>('')
  const [error, setError] = useState('')

  const run = async (ext: Ext, sections: string[]) => {
    setOpen(false)
    setError('')
    if (ext === 'html') {
      window.open(reportURL(workspace, 'html', sections), '_blank', 'noopener,noreferrer')
      return
    }
    setBusy(ext)
    try {
      await downloadReport(workspace, ext, sections)
    } catch (e) {
      setError(errorMessage(e))
    } finally {
      setBusy('')
    }
  }

  return (
    <div style={{ position: 'relative' }}>
      <button type="button" className="btn" aria-haspopup="dialog" onClick={() => setOpen(true)} disabled={busy !== ''}>
        <Icon name="file" />
        <span>{busy === 'pdf' ? 'Generando PDF…' : busy === 'md' ? 'Generando…' : 'Exportar informe'}</span>
      </button>
      {open && <ReportDialog onClose={() => setOpen(false)} onExport={(ext, sections) => void run(ext, sections)} />}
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

function ReportDialog({ onClose, onExport }: { onClose: () => void; onExport: (ext: Ext, sections: string[]) => void }) {
  const dialog = useDialog<HTMLDivElement>(onClose)
  const [ext, setExt] = useState<Ext>('pdf')
  const [picked, setPicked] = useState<Set<string>>(() => new Set(ALL))
  const all = picked.size === ALL.length
  const allRef = useRef<HTMLInputElement>(null)
  useEffect(() => { if (allRef.current) allRef.current.indeterminate = picked.size > 0 && !all }, [picked, all])

  const toggle = (id: string) => setPicked((p) => {
    const n = new Set(p)
    if (n.has(id)) n.delete(id)
    else n.add(id)
    return n
  })
  // Arrow keys move the choice between the format cards (radio group).
  const formatKeys = (e: KeyboardEvent<HTMLDivElement>) => {
    const step = e.key === 'ArrowRight' || e.key === 'ArrowDown' ? 1 : e.key === 'ArrowLeft' || e.key === 'ArrowUp' ? -1 : 0
    if (!step) return
    e.preventDefault()
    const i = (FORMATS.findIndex((f) => f.ext === ext) + step + FORMATS.length) % FORMATS.length
    setExt(FORMATS[i]!.ext)
    e.currentTarget.querySelectorAll<HTMLElement>('[role="radio"]')[i]?.focus()
  }

  return (
    <div className="modal-backdrop" onClick={onClose}>
      <div ref={dialog} tabIndex={-1} className="modal report-dlg" role="dialog" aria-modal="true" aria-labelledby="rd-title" onClick={(e) => e.stopPropagation()}>
        <div className="modal-head">
          <h2 id="rd-title">Exportar informe</h2>
          <button type="button" className="icon-btn" aria-label="Cerrar" onClick={onClose}><Icon name="close" /></button>
        </div>
        <div className="report-dlg-body">
          <div className="report-dlg-label" id="rd-format">Formato</div>
          <div role="radiogroup" aria-labelledby="rd-format" className="report-formats" onKeyDown={formatKeys}>
            {FORMATS.map((f) => (
              <button key={f.ext} type="button" role="radio" aria-checked={ext === f.ext} tabIndex={ext === f.ext ? 0 : -1}
                className={`report-format${ext === f.ext ? ' on' : ''}`} onClick={() => setExt(f.ext)}>
                <Icon name={f.icon} size={20} />
                <b>{f.title}</b>
                <span>{f.sub}</span>
              </button>
            ))}
          </div>

          <fieldset className="report-sections">
            <legend className="report-dlg-label">Secciones</legend>
            <label className="report-all">
              <input ref={allRef} type="checkbox" checked={all} onChange={() => setPicked(all ? new Set() : new Set(ALL))} />
              Seleccionar todas
            </label>
            <div className="report-section-grid">
              {REPORT_SECTIONS.map(([id, label]) => (
                <label key={id}>
                  <input type="checkbox" checked={picked.has(id)} onChange={() => toggle(id)} />
                  {label}
                </label>
              ))}
            </div>
          </fieldset>
        </div>
        <div className="report-dlg-foot">
          <span className="muted">{picked.size} de {ALL.length} secciones</span>
          <button type="button" className="btn" onClick={onClose}>Cancelar</button>
          <button type="button" className="btn btn-primary" disabled={!picked.size}
            onClick={() => onExport(ext, ALL.filter((id) => picked.has(id)))}>
            {ext === 'html' ? 'Abrir informe' : 'Exportar'}
          </button>
        </div>
      </div>
    </div>
  )
}

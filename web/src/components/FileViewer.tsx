import { createContext, useCallback, useContext, useEffect, useState, type ReactNode } from 'react'
import { errorMessage, fetchFile } from '../api/client'
import { useDialog } from './useDialog'
import type { FileResponse } from '../api/types'
import { Icon } from './Icon'
import { FileOwnership, LineOrigin } from './FileOwnership'

interface Target { repo: string; path: string; line?: number; lineEnd?: number }
const Ctx = createContext<(t: Target) => void>(() => undefined)

/** Opens cited files (repo/path:line) in a modal with the analyzed source. */
export function FileViewerProvider({ children }: { children: ReactNode }) {
  const [target, setTarget] = useState<Target | null>(null)
  const open = useCallback((t: Target) => setTarget(t), [])
  return (
    <Ctx.Provider value={open}>
      {children}
      {target && <FileModal target={target} onClose={() => setTarget(null)} />}
    </Ctx.Provider>
  )
}

export const useOpenFile = () => useContext(Ctx)

function FileModal({ target, onClose }: { target: Target; onClose: () => void }) {
  const [data, setData] = useState<FileResponse | null>(null)
  const [err, setErr] = useState('')
  // Secret-shaped values come masked; «Mostrar» asks for the file as stored.
  const [reveal, setReveal] = useState(false)
  useEffect(() => {
    fetchFile(target.repo, target.path, undefined, undefined, reveal).then(setData).catch((e: unknown) => setErr(errorMessage(e)))
  }, [target.repo, target.path, reveal])
  const dialog = useDialog<HTMLDivElement>(onClose)
  useEffect(() => {
    if (data && target.line) document.getElementById(`L${target.line}`)?.scrollIntoView({ block: 'center' })
  }, [data, target.line])
  const lo = target.line ?? 0
  const hi = target.lineEnd ?? lo
  // «Quién lo trajo»: the cited line, or the one whose number was clicked.
  const [picked, setPicked] = useState<number | null>(null)
  const sel = picked ?? (lo || null)
  return (
    <div className="modal-backdrop" onClick={onClose}>
      <div ref={dialog} tabIndex={-1} className="modal" role="dialog" aria-modal="true" aria-label={`${target.repo}/${target.path}`} onClick={(e) => e.stopPropagation()}>
        <div className="modal-head">
          <div style={{ minWidth: 0 }}>
            <div className="mono" style={{ fontSize: 13, fontWeight: 500, overflow: 'hidden', textOverflow: 'ellipsis' }}>{target.repo}/{target.path}{lo ? `:${lo}` : ''}</div>
            {data && <div className="muted" style={{ fontSize: 12 }}>commit {data.commit_sha.slice(0, 12)} · {data.total} líneas</div>}
            {data && (data.masked ?? 0) > 0 && !reveal && (
              <div className="muted" style={{ fontSize: 12 }}>
                {data.masked === 1 ? '1 línea con un secreto oculto' : `${data.masked} líneas con secretos ocultos`} ·{' '}
                <button type="button" style={{ background: 'none', border: 0, padding: 0, font: 'inherit', color: 'var(--accent)', cursor: 'pointer' }} onClick={() => setReveal(true)}>Mostrar</button>
              </div>
            )}
            {data && <FileOwnership repo={target.repo} path={target.path} />}
          </div>
          <button type="button" className="icon-btn" aria-label="Cerrar" onClick={onClose}><Icon name="close" /></button>
        </div>
        {err && <div className="error-box" role="alert" style={{ margin: 16 }}>{err}</div>}
        {data && (
          // Keyboard: focus the code and move with the arrows; the panel below
          // shows who brought the chosen line (the mouse clicks the number).
          <pre className="code-view" style={{ flex: '1 1 auto', minHeight: 0 }} tabIndex={0}
            aria-label={`Código de ${target.path}. Flechas arriba y abajo eligen una línea; debajo se muestra quién la trajo.`}
            onKeyDown={(e) => {
              const step = { ArrowDown: 1, ArrowUp: -1, PageDown: 20, PageUp: -20 }[e.key]
              const first = data.start, last = data.start + data.lines.length - 1
              let n: number | undefined
              if (step) n = Math.min(last, Math.max(first, (sel ?? first - (step > 0 ? 1 : -1)) + step))
              else if (e.key === 'Home') n = first
              else if (e.key === 'End') n = last
              if (n === undefined) return
              e.preventDefault()
              setPicked(n)
              document.getElementById(`L${n}`)?.scrollIntoView({ block: 'nearest' })
            }}>
            {data.lines.map((l, i) => {
              const n = data.start + i
              const cls = [n >= lo && n <= hi && lo > 0 ? 'hl' : '', picked === n ? 'sel' : ''].join(' ').trim() || undefined
              return <span key={n} id={`L${n}`} className={cls} style={{ display: 'block' }}><span className="ln ln-btn" title="¿Quién trajo esta línea?" onClick={() => setPicked(n)}>{n}</span>{l}{'\n'}</span>
            })}
          </pre>
        )}
        {data && sel && <LineOrigin repo={target.repo} path={target.path} line={sel} />}
      </div>
    </div>
  )
}

/** Clickable citation: file.ext:line. */
export function CodeRef({ repo, path, line, lineEnd, label, full }: { repo: string; path: string; line?: number; lineEnd?: number; label?: string; full?: boolean }) {
  const open = useOpenFile()
  const text = label ?? `${full ? `${repo}/${path}` : path.split('/').pop()}${line ? `:${line}${lineEnd && lineEnd !== line ? `-${lineEnd}` : ''}` : ''}`
  return (
    <button type="button" className="code-ref" onClick={() => open({ repo, path, line, lineEnd })} title={`${repo}/${path}${line ? `:${line}` : ''}`}>
      {text}
    </button>
  )
}

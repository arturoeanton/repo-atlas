import { useState } from 'react'
import { exportURL } from '../api/client'
import { Icon } from './Icon'
import { useMenu } from './useMenu'

/** Fetches an SVG of the API and downloads it rasterized as a PNG (at 2x). */
export async function downloadPNG(svgURL: string, name: string) {
  const svg = await (await fetch(svgURL, { credentials: 'same-origin' })).text()
  const img = new Image()
  const url = URL.createObjectURL(new Blob([svg], { type: 'image/svg+xml' }))
  await new Promise<void>((res, rej) => { img.onload = () => res(); img.onerror = () => rej(new Error('svg')); img.src = url })
  const canvas = document.createElement('canvas')
  canvas.width = img.width * 2
  canvas.height = img.height * 2
  const ctx = canvas.getContext('2d')!
  ctx.scale(2, 2)
  ctx.drawImage(img, 0, 0)
  URL.revokeObjectURL(url)
  const a = document.createElement('a')
  a.href = canvas.toDataURL('image/png')
  a.download = `${name}.png`
  a.click()
}

/** Exportar: SVG and Mermaid come from the API; PNG is rasterized here from the SVG. */
export function ExportMenu({ view, params }: { view: string; params: Record<string, string> }) {
  const { open, setOpen, ref, button, onKeyDown } = useMenu()
  const [busy, setBusy] = useState(false)
  const name = [view, params.id].filter(Boolean).join('-')
  const png = async () => {
    setBusy(true)
    try {
      await downloadPNG(exportURL(view, 'svg', params), name)
    } catch {
      // Rasterizing can fail in old browsers: SVG stays available.
    } finally {
      setBusy(false)
      setOpen(false)
    }
  }
  return (
    <div ref={ref} style={{ position: 'relative' }} onKeyDown={onKeyDown}>
      <button ref={button} type="button" className="btn" aria-haspopup="menu" aria-expanded={open} onClick={() => setOpen(!open)} disabled={busy}>
        <Icon name="download" /><span>Exportar</span>
      </button>
      {open && (
        <div className="card" role="menu" aria-label="Exportar diagrama" style={{ position: 'absolute', right: 0, top: 46, padding: 6, zIndex: 20, minWidth: 180, display: 'flex', flexDirection: 'column', boxShadow: '0 8px 24px rgba(14,17,22,.12)' }}>
          <a role="menuitem" className="btn btn-sm" style={{ border: 0 }} href={exportURL(view, 'svg', params)} download={`${name}.svg`} onClick={() => setOpen(false)}>SVG</a>
          <button type="button" role="menuitem" className="btn btn-sm" style={{ border: 0 }} onClick={png}>PNG</button>
          <a role="menuitem" className="btn btn-sm" style={{ border: 0 }} href={exportURL(view, 'mermaid', params)} download={`${name}.mmd`} onClick={() => setOpen(false)}>Mermaid</a>
        </div>
      )}
    </div>
  )
}

import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { ReportMenu } from './ReportMenu'

describe('ReportMenu', () => {
  let click: ReturnType<typeof vi.fn<() => void>>
  beforeEach(() => {
    click = vi.fn<() => void>()
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(click)
    URL.createObjectURL = vi.fn(() => 'blob:report')
    URL.revokeObjectURL = vi.fn()
  })
  afterEach(() => { vi.restoreAllMocks(); vi.unstubAllGlobals() })

  it('lists PDF, Markdown and HTML', async () => {
    render(<ReportMenu workspace="acme" />)
    await userEvent.click(screen.getByRole('button', { name: /Exportar informe/ }))
    expect(screen.getByRole('menuitem', { name: /Informe completo · PDF/ })).toBeInTheDocument()
    expect(screen.getByRole('menuitem', { name: /Informe completo · Markdown/ })).toBeInTheDocument()
    const html = screen.getByRole('menuitem', { name: /Ver informe \(HTML\)/ })
    expect(html).toHaveAttribute('href', '/api/workspaces/acme/report.html')
    expect(html).toHaveAttribute('target', '_blank')
  })

  it('downloads the PDF with the session cookie and shows progress', async () => {
    let resolve!: (r: Response) => void
    const fetchMock = vi.fn(() => new Promise<Response>((r) => { resolve = r }))
    vi.stubGlobal('fetch', fetchMock)
    render(<ReportMenu workspace="acme" />)
    await userEvent.click(screen.getByRole('button', { name: /Exportar informe/ }))
    await userEvent.click(screen.getByRole('menuitem', { name: /PDF/ }))
    expect(fetchMock).toHaveBeenCalledWith('/api/workspaces/acme/report.pdf', expect.objectContaining({ credentials: 'same-origin' }))
    expect(screen.getByRole('status')).toHaveTextContent('Generando PDF… puede tardar ~20 s')
    expect(screen.getByRole('button', { name: /Generando PDF/ })).toBeDisabled()
    resolve(new Response(new Blob(['%PDF-1.7']), { status: 200, headers: { 'Content-Type': 'application/pdf', 'Content-Disposition': 'attachment; filename="repoatlas-acme-2026-12-16.pdf"' } }))
    await waitFor(() => expect(click).toHaveBeenCalled())
    expect(screen.queryByRole('status')).not.toBeInTheDocument()
  })

  it('downloads the Markdown', async () => {
    const fetchMock = vi.fn(async () => new Response('# Informe', { status: 200, headers: { 'Content-Disposition': 'attachment; filename="repoatlas-acme-2026-12-16.md"' } }))
    vi.stubGlobal('fetch', fetchMock)
    render(<ReportMenu workspace="acme" />)
    await userEvent.click(screen.getByRole('button', { name: /Exportar informe/ }))
    await userEvent.click(screen.getByRole('menuitem', { name: /Markdown/ }))
    await waitFor(() => expect(click).toHaveBeenCalled())
    expect(fetchMock).toHaveBeenCalledWith('/api/workspaces/acme/report.md', expect.anything())
  })

  it('shows the 503 message when Chrome is missing', async () => {
    const message = 'Instalá Chromium o definí CHROME_PATH; mientras tanto usá Imprimir → Guardar como PDF sobre el informe HTML'
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ error: 'pdf_unavailable', message }), { status: 503, headers: { 'Content-Type': 'application/json' } })))
    render(<ReportMenu workspace="acme" />)
    await userEvent.click(screen.getByRole('button', { name: /Exportar informe/ }))
    await userEvent.click(screen.getByRole('menuitem', { name: /PDF/ }))
    expect(await screen.findByRole('alert')).toHaveTextContent(message)
    expect(click).not.toHaveBeenCalled()
    await userEvent.click(screen.getByRole('button', { name: 'Cerrar' }))
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })
})

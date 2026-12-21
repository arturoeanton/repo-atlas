import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { REPORT_SECTIONS, ReportMenu } from './ReportMenu'

describe('ReportMenu', () => {
  let click: ReturnType<typeof vi.fn<() => void>>
  beforeEach(() => {
    click = vi.fn<() => void>()
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(click)
    URL.createObjectURL = vi.fn(() => 'blob:report')
    URL.revokeObjectURL = vi.fn()
  })
  afterEach(() => { vi.restoreAllMocks(); vi.unstubAllGlobals() })

  const openDialog = async () => {
    await userEvent.click(screen.getByRole('button', { name: /Exportar informe/ }))
    return screen.getByRole('dialog', { name: 'Exportar informe' })
  }

  it('opens a dialog with the three formats and every section checked', async () => {
    render(<ReportMenu workspace="acme" />)
    const dlg = await openDialog()
    const formats = within(dlg).getAllByRole('radio')
    expect(formats.map((f) => f.textContent)).toEqual([expect.stringContaining('PDF'), expect.stringContaining('Markdown'), expect.stringContaining('HTML')])
    expect(within(dlg).getByRole('radio', { name: /PDF/ })).toHaveAttribute('aria-checked', 'true')
    await userEvent.click(within(dlg).getByRole('radio', { name: /Markdown/ }))
    expect(within(dlg).getByRole('radio', { name: /Markdown/ })).toHaveAttribute('aria-checked', 'true')
    expect(within(dlg).getByRole('radio', { name: /PDF/ })).toHaveAttribute('aria-checked', 'false')

    const boxes = within(dlg).getAllByRole('checkbox')
    expect(boxes).toHaveLength(REPORT_SECTIONS.length + 1)
    expect(boxes.every((b) => (b as HTMLInputElement).checked)).toBe(true)
    await userEvent.click(within(dlg).getByLabelText('Seleccionar todas'))
    expect(within(dlg).getAllByRole('checkbox').some((b) => (b as HTMLInputElement).checked)).toBe(false)
    expect(within(dlg).getByRole('button', { name: 'Exportar' })).toBeDisabled()
    await userEvent.click(within(dlg).getByLabelText('Topología'))
    expect((within(dlg).getByLabelText('Seleccionar todas') as HTMLInputElement).indeterminate).toBe(true)
    expect(within(dlg).getByText('1 de 14 secciones')).toBeInTheDocument()
    await userEvent.click(within(dlg).getByRole('button', { name: 'Cancelar' }))
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
  })

  it('downloads the whole PDF with the session cookie and shows progress', async () => {
    let resolve!: (r: Response) => void
    const fetchMock = vi.fn(() => new Promise<Response>((r) => { resolve = r }))
    vi.stubGlobal('fetch', fetchMock)
    render(<ReportMenu workspace="acme" />)
    const dlg = await openDialog()
    await userEvent.click(within(dlg).getByRole('button', { name: 'Exportar' }))
    expect(fetchMock).toHaveBeenCalledWith('/api/workspaces/acme/report.pdf', expect.objectContaining({ credentials: 'same-origin' }))
    expect(screen.queryByRole('dialog')).not.toBeInTheDocument()
    expect(screen.getByRole('status')).toHaveTextContent('Generando PDF… puede tardar ~20 s')
    expect(screen.getByRole('button', { name: /Generando PDF/ })).toBeDisabled()
    resolve(new Response('%PDF-1.7', { status: 200, headers: { 'Content-Type': 'application/pdf', 'Content-Disposition': 'attachment; filename="repoatlas-acme-2026-12-16.pdf"' } }))
    await waitFor(() => expect(click).toHaveBeenCalled())
    expect(screen.queryByRole('status')).not.toBeInTheDocument()
  })

  it('downloads the Markdown with only the chosen sections, in report order', async () => {
    const fetchMock = vi.fn(async () => new Response('# Informe', { status: 200, headers: { 'Content-Disposition': 'attachment; filename="repoatlas-acme-2026-12-16.md"' } }))
    vi.stubGlobal('fetch', fetchMock)
    render(<ReportMenu workspace="acme" />)
    const dlg = await openDialog()
    await userEvent.click(within(dlg).getByRole('radio', { name: /Markdown/ }))
    await userEvent.click(within(dlg).getByLabelText('Seleccionar todas'))
    await userEvent.click(within(dlg).getByLabelText('Seguridad'))
    await userEvent.click(within(dlg).getByLabelText('Topología'))
    await userEvent.click(within(dlg).getByRole('button', { name: 'Exportar' }))
    await waitFor(() => expect(click).toHaveBeenCalled())
    expect(fetchMock).toHaveBeenCalledWith('/api/workspaces/acme/report.md?sections=topologia%2Cseguridad', expect.anything())
  })

  it('opens the HTML in a new tab', async () => {
    const open = vi.spyOn(window, 'open').mockImplementation(() => null)
    render(<ReportMenu workspace="acme" />)
    const dlg = await openDialog()
    await userEvent.click(within(dlg).getByRole('radio', { name: /HTML/ }))
    await userEvent.click(within(dlg).getByLabelText('Personas y contexto'))
    await userEvent.click(within(dlg).getByRole('button', { name: 'Abrir informe' }))
    const url = String(open.mock.calls[0]![0])
    expect(url.startsWith('/api/workspaces/acme/report.html?sections=')).toBe(true)
    expect(decodeURIComponent(url)).not.toContain('personas')
    expect(open.mock.calls[0]![1]).toBe('_blank')
  })

  it('shows the 503 message when Chrome is missing', async () => {
    const message = 'Instalá Chromium o definí CHROME_PATH; mientras tanto usá Imprimir → Guardar como PDF sobre el informe HTML'
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ error: 'pdf_unavailable', message }), { status: 503, headers: { 'Content-Type': 'application/json' } })))
    render(<ReportMenu workspace="acme" />)
    const dlg = await openDialog()
    await userEvent.click(within(dlg).getByRole('button', { name: 'Exportar' }))
    expect(await screen.findByRole('alert')).toHaveTextContent(message)
    expect(click).not.toHaveBeenCalled()
    await userEvent.click(screen.getByRole('button', { name: 'Cerrar' }))
    expect(screen.queryByRole('alert')).not.toBeInTheDocument()
  })
})

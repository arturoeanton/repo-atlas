import { afterEach, describe, expect, it, vi } from 'vitest'
import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { CodeRef } from './FileViewer'
import { mockFetch, renderAt } from '../test/utils'

const FILE = { repo: 'billing', path: 'src/charge.go', commit_sha: 'abcdef123456', start: 1, end: 3, total: 3, lines: ['package billing', '', 'func Charge() {}'] }
const ana = { id: 'p1', name: 'Ana Pérez', login: 'anap' }
const juan = { id: 'p2', name: 'Juan Gómez' }
const CTX = {
  repo: 'billing', path: 'src/charge.go', available: true, window: { commits: 500, limit: 500, shallow: true },
  experts: [{ ...ana, share: 0.62 }, { ...juan, share: 0.38 }], declared_owners: [], source: 'file',
  last: { sha: 'a1b2c3d4', subject: 'Idempotencia en cobros', author: 'p1', date: new Date(Date.now() - 95 * 86_400_000).toISOString().slice(0, 10), person: ana },
}

afterEach(() => vi.unstubAllGlobals())
Element.prototype.scrollIntoView ??= vi.fn()

describe('FileViewer · Personas', () => {
  it('shows who knows the file and who brought the cited line, subtly', async () => {
    mockFetch({
      '/api/files': FILE,
      '/api/workspaces/acme/people/file': CTX,
      '/api/workspaces/acme/people/line': { ...CTX, line: 3, blamed: true, pre_window: false, commit: { sha: 'a1b2c3d4', subject: 'Primera versión de cobros', author: 'p2', date: '2026-02-01', person: juan } },
    })
    renderAt(<CodeRef repo="billing" path="src/charge.go" line={3} />, '/w/acme/people', '/w/:workspace/people')
    await userEvent.click(screen.getByRole('button', { name: 'charge.go:3' }))
    const own = await screen.findByTestId('file-ownership')
    expect(own).toHaveTextContent(/Conoce bien:.*Ana Pérez \(62 %\),.*Juan Gómez/)
    expect(own).toHaveTextContent('Última modificación: hace 3 meses · Idempotencia en cobros')
    const line = await screen.findByTestId('line-origin')
    expect(line).toHaveTextContent(/Línea 3 · Quién lo trajo:.*Juan Gómez ?· 1 feb 2026/)
    expect(line).toHaveTextContent('Contexto: Primera versión de cobros')
  })

  it('stays silent when there is no history', async () => {
    mockFetch({
      '/api/files': FILE,
      '/api/workspaces/acme/people/file': { ...CTX, available: false, experts: [], last: undefined },
    })
    renderAt(<CodeRef repo="billing" path="src/charge.go" />, '/w/acme/people', '/w/:workspace/people')
    await userEvent.click(screen.getByRole('button', { name: 'charge.go' }))
    expect(await screen.findByText('package billing')).toBeInTheDocument()
    expect(screen.queryByTestId('file-ownership')).not.toBeInTheDocument()
    expect(screen.queryByTestId('line-origin')).not.toBeInTheDocument()
  })

  it('lets keyboard users pick a line and see who brought it', async () => {
    mockFetch({
      '/api/files': FILE,
      '/api/workspaces/acme/people/file': CTX,
      '/api/workspaces/acme/people/line': { ...CTX, line: 2, blamed: true, pre_window: false, commit: { sha: 'a1b2c3d4', subject: 'Primera versión de cobros', author: 'p2', date: '2026-02-01', person: juan } },
    })
    renderAt(<CodeRef repo="billing" path="src/charge.go" line={3} />, '/w/acme/people', '/w/:workspace/people')
    await userEvent.click(screen.getByRole('button', { name: 'charge.go:3' }))
    const code = await screen.findByLabelText(/Código de src\/charge.go/)
    code.focus()
    await userEvent.keyboard('{ArrowUp}')
    expect(document.getElementById('L2')).toHaveClass('sel')
    expect(await screen.findByTestId('line-origin')).toHaveTextContent(/Línea 2/)
    await userEvent.keyboard('{End}')
    expect(document.getElementById('L3')).toHaveClass('sel')
  })
})

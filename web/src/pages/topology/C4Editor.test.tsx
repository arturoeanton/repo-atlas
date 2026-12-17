import { describe, expect, it, vi, beforeEach } from 'vitest'
import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import type { C4Edit, GraphNode } from '../../api/types'
import { C4Editor } from './C4Editor'

const node = (id: string, label: string): GraphNode => ({ id, kind: 'repo', label, subtitle: '', inputs: [], outputs: [], evidence: [], findings: [] })
const nodes = [node('c:orders', 'orders'), node('c:billing', 'billing')]
const wrap = (ui: React.ReactNode) => render(<QueryClientProvider client={new QueryClient()}>{ui}</QueryClientProvider>)
const sent = (m: ReturnType<typeof vi.spyOn>, i = 0) => JSON.parse(String((m.mock.calls[i]![1] as RequestInit).body))

describe('C4Editor', () => {
  beforeEach(() => { vi.restoreAllMocks() })

  it('renames the selected element', async () => {
    const f = vi.spyOn(globalThis, 'fetch').mockResolvedValue(new Response('{"ok":true}', { status: 200 }))
    wrap(<C4Editor slug="w" edits={[]} canEdit node={nodes[0]} nodes={nodes} level="containers" />)
    const rename = screen.getByRole('button', { name: 'Renombrar' }) as HTMLButtonElement
    expect(rename.disabled).toBe(true) // the same name is not a correction
    fireEvent.change(screen.getByLabelText('Nombre'), { target: { value: 'Pedidos' } })
    fireEvent.click(rename)
    await waitFor(() => expect(f).toHaveBeenCalled())
    expect(f.mock.calls[0]![0]).toBe('/api/workspaces/w/c4/edits')
    expect(sent(f)).toEqual({ kind: 'name', target: 'c:orders', text: 'Pedidos' })
  })

  it('declares a relation to another element', async () => {
    const f = vi.spyOn(globalThis, 'fetch').mockResolvedValue(new Response('{"ok":true}', { status: 200 }))
    wrap(<C4Editor slug="w" edits={[]} canEdit node={nodes[0]} nodes={nodes} level="containers" />)
    const declare = screen.getByRole('button', { name: 'Declarar relación' }) as HTMLButtonElement
    expect(declare.disabled).toBe(true)
    fireEvent.change(screen.getByLabelText('orders se relaciona con'), { target: { value: 'c:billing' } })
    fireEvent.change(screen.getByLabelText('Qué hace'), { target: { value: 'concilia pagos' } })
    fireEvent.click(declare)
    await waitFor(() => expect(f).toHaveBeenCalled())
    expect(sent(f)).toEqual({ kind: 'rel', target: 'c:orders', to: 'c:billing', text: 'concilia pagos' })
  })

  it('lists the corrections with who made them and removes one', async () => {
    const edits: C4Edit[] = [{ kind: 'name', target: 'c:orders', text: 'Pedidos', by: 'ana' }, { kind: 'rel', target: 'c:orders', to: 'c:billing', text: 'concilia pagos', by: 'ana' }]
    const f = vi.spyOn(globalThis, 'fetch').mockResolvedValue(new Response('{"ok":true}', { status: 200 }))
    wrap(<C4Editor slug="w" edits={edits} canEdit node={node('c:orders', 'Pedidos')} nodes={[node('c:orders', 'Pedidos'), nodes[1]!]} level="containers" />)
    expect(screen.getByText(/relación declarada/)).toBeTruthy()
    expect(screen.getAllByText(/por ana/).length).toBe(2)
    expect(screen.getByRole('button', { name: 'Volver al nombre del código' })).toBeTruthy()
    fireEvent.click(screen.getAllByRole('button', { name: 'Quitar' })[1]!)
    await waitFor(() => expect(f).toHaveBeenCalled())
    expect(sent(f)).toEqual({ kind: 'rel', target: 'c:orders', to: 'c:billing', remove: true })
  })

  it('shows what was corrected to a reader who cannot edit, and nothing when there is nothing', () => {
    const { unmount } = wrap(<C4Editor slug="w" edits={[{ kind: 'name', target: 'c:orders', text: 'Pedidos', by: 'ana' }]} canEdit={false} node={nodes[0]} nodes={nodes} level="containers" />)
    expect(screen.getByText('Pedidos')).toBeTruthy()
    expect(screen.queryByRole('button', { name: 'Quitar' })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Renombrar' })).toBeNull()
    unmount()
    const { container } = wrap(<C4Editor slug="w" edits={[]} canEdit={false} node={nodes[0]} nodes={nodes} level="containers" />)
    expect(container.textContent).toBe('')
  })

  it('shows the error of a refused correction', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(new Response('{"error":"solo el dueño del workspace puede corregir el modelo"}', { status: 403, headers: { 'Content-Type': 'application/json' } }))
    wrap(<C4Editor slug="w" edits={[]} canEdit node={nodes[0]} nodes={nodes} level="components" />)
    expect(screen.queryByRole('button', { name: 'Declarar relación' })).toBeNull() // relations are of the container level
    fireEvent.change(screen.getByLabelText('Nombre'), { target: { value: 'X2' } })
    fireEvent.click(screen.getByRole('button', { name: 'Renombrar' }))
    expect((await screen.findByRole('alert')).textContent).toMatch(/solo el dueño/)
  })
})

import { afterEach, describe, expect, it, vi } from 'vitest'
import { act, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router-dom'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { FileViewerProvider } from '../FileViewer'
import { HighlightProvider } from '../Highlight'
import { AgentPanel } from './AgentPanel'
import { setDockOpen, useAgentDock } from './session'

afterEach(() => vi.unstubAllGlobals())

function mock() {
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL) => {
    const url = String(input)
    if (url.startsWith('/api/ai/status')) return new Response(JSON.stringify({ enabled: true, provider: 'agy', model: 'g', message: '', checked: [] }), { status: 200 })
    if (url.endsWith('/agent')) return new Response('event: done\ndata: {"type":"done","answer":"Respuesta del agente","verified":true}\n\n', { status: 200, headers: { 'Content-Type': 'text/event-stream' } })
    return new Response('{}', { status: 200 })
  }))
}
const panel = (view: string) => {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  return render(<QueryClientProvider client={qc}><MemoryRouter><FileViewerProvider><HighlightProvider><AgentPanel workspace="dock-ws" view={view} /></HighlightProvider></FileViewerProvider></MemoryRouter></QueryClientProvider>)
}

describe('agente acoplado', () => {
  it('keeps the conversation when the view changes (the panel remounts)', async () => {
    mock()
    const first = panel('topology')
    const box = await screen.findByRole('combobox', { name: 'Pregunta al agente' })
    await waitFor(() => expect(box).toBeEnabled())
    await userEvent.type(box, '¿Qué hace billing?{Enter}')
    await screen.findByText('Respuesta del agente')
    await userEvent.type(box, 'borrador a medias')
    first.unmount()
    panel('data')
    expect(await screen.findByText('¿Qué hace billing?')).toBeInTheDocument()
    expect(screen.getByText('Respuesta del agente')).toBeInTheDocument()
    expect(screen.getByRole('combobox', { name: 'Pregunta al agente' })).toHaveValue('borrador a medias')
  })

  it('remembers whether the dock is open', () => {
    let state = true
    function Probe() { state = useAgentDock()[0]; return null }
    render(<Probe />)
    act(() => setDockOpen(false))
    expect(state).toBe(false)
    expect(localStorage.getItem('ra:agentDock')).toBe('closed')
    act(() => setDockOpen(true))
    expect(localStorage.getItem('ra:agentDock')).toBe('open')
    expect(state).toBe(true)
  })
})

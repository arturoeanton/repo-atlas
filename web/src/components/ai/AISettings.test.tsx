import { afterEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { AISettingsProvider, useOpenAISettings } from './AISettings'
import { mockFetch, renderAt } from '../../test/utils'
import type { AISettingsResponse } from '../../api/types'

const BASE: AISettingsResponse = {
  can_edit: true, source: 'env', agy_bridge: false,
  providers: ['agy', 'lmstudio', 'anthropic'], efforts: ['low', 'medium', 'high'],
  settings: { order: ['agy', 'lmstudio'], agy_model: '', agy_effort: 'low', agy_timeout_sec: 180, lmstudio_url: 'http://localhost:1234', lmstudio_model: '', anthropic_model: 'claude-sonnet-5-5' },
  anthropic_key: { set: false },
  status: { enabled: true, provider: 'agy', model: 'Gemini (Antigravity)', message: '', checked: [{ name: 'agy', ok: true }, { name: 'lmstudio', ok: true }] },
}
type Call = [string, RequestInit | undefined]
const calls = (f: { mock: { calls: unknown[] } }) => f.mock.calls as Call[]
const MODELS = { models: [{ id: 'qwen/qwen3.8-27b', loaded: true }, { id: 'google/gemma-4-31b' }] }

function Opener() {
  const open = useOpenAISettings()
  return <button type="button" onClick={open}>abrir</button>
}
const ui = () => renderAt(<AISettingsProvider><Opener /></AISettingsProvider>, '/', '/')

afterEach(() => vi.unstubAllGlobals())

describe('Configuración de IA', () => {
  it('reorders providers, picks a model, adds a key and saves it once, never showing it back', async () => {
    const fetch = mockFetch({ '/api/ai/settings': BASE, '/api/ai/models': MODELS })
    ui()
    await userEvent.click(screen.getByRole('button', { name: 'abrir' }))
    const d = await screen.findByRole('dialog', { name: 'Inteligencia artificial' })
    expect(d).toHaveTextContent('En uso: Antigravity (agy)')
    const save = within(d).getByRole('button', { name: 'Guardar cambios' })
    expect(save).toBeDisabled()

    await userEvent.click(within(d).getByRole('button', { name: 'Subir prioridad de LM Studio' }))
    const lm = within(d).getByRole('listitem', { name: 'LM Studio' })
    await within(lm).findByRole('option', { name: /qwen\/qwen3\.8-27b · cargado/ })
    await userEvent.selectOptions(within(lm).getByRole('combobox', { name: 'Modelo' }), 'qwen/qwen3.8-27b')
    await userEvent.click(within(d).getByRole('switch', { name: 'Habilitar Anthropic' }))
    await userEvent.type(within(d).getByLabelText('Clave de API'), 'sk-ant-api03-0123456789abcdefghij')
    expect(save).toBeEnabled()

    fetch.mockImplementationOnce(async () => new Response(JSON.stringify({ ...BASE, source: 'ui', updated_by: 'ana', updated_at: new Date().toISOString(),
      settings: { ...BASE.settings, order: ['lmstudio', 'agy', 'anthropic'], lmstudio_model: 'qwen/qwen3.8-27b' }, anthropic_key: { set: true, source: 'ui' } }), { status: 200 }))
    await userEvent.click(save)
    await within(d).findByText(/Cambios guardados/)
    const put = calls(fetch).find(([, init]) => init?.method === 'PUT')!
    const body = JSON.parse(String(put[1]?.body))
    expect(body.settings.order).toEqual(['lmstudio', 'agy', 'anthropic'])
    expect(body.settings.lmstudio_model).toBe('qwen/qwen3.8-27b')
    expect(body.anthropic_key).toBe('sk-ant-api03-0123456789abcdefghij')
    // After saving, the key field is empty again: the key is never shown back.
    expect(within(d).getByLabelText('Clave de API')).toHaveValue('')
    expect(within(d).getByLabelText('Clave de API')).toHaveAttribute('placeholder', expect.stringMatching(/guardada/))
  })

  it('tests a provider with the values being edited, without saving', async () => {
    const fetch = mockFetch({ '/api/ai/settings': BASE, '/api/ai/models': MODELS, '/api/ai/test': { ok: true, provider: 'lmstudio', model: 'qwen/qwen3.8-27b', latency_ms: 900 } })
    ui()
    await userEvent.click(screen.getByRole('button', { name: 'abrir' }))
    const d = await screen.findByRole('dialog')
    const lm = within(d).getByRole('listitem', { name: 'LM Studio' })
    const url = within(lm).getByLabelText('Dirección del servidor')
    await userEvent.clear(url)
    await userEvent.type(url, 'http://10.0.0.5:1234')
    await userEvent.click(within(lm).getByRole('button', { name: 'Probar conexión' }))
    expect(await within(lm).findByText(/Respondió en 0,9 s/)).toBeInTheDocument()
    const call = calls(fetch).find(([u]) => String(u).startsWith('/api/ai/test'))!
    expect(JSON.parse(String(call[1]?.body))).toMatchObject({ provider: 'lmstudio', settings: { lmstudio_url: 'http://10.0.0.5:1234' } })
    expect(calls(fetch).some(([, init]) => init?.method === 'PUT')).toBe(false)
  })

  it('is read-only for non-admins', async () => {
    mockFetch({ '/api/ai/settings': { ...BASE, can_edit: false } })
    ui()
    await userEvent.click(screen.getByRole('button', { name: 'abrir' }))
    const d = await screen.findByRole('dialog')
    expect(d).toHaveTextContent('Solo un administrador puede cambiar')
    expect(within(d).queryByRole('button', { name: 'Guardar cambios' })).not.toBeInTheDocument()
    expect(within(d).queryByRole('button', { name: 'Probar conexión' })).not.toBeInTheDocument()
    for (const s of within(d).getAllByRole('switch')) expect(s).toBeDisabled()
    await waitFor(() => expect(within(d).getByLabelText('Dirección del servidor')).toBeDisabled())
  })
})

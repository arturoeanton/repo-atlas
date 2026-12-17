import { afterEach, describe, expect, it, vi } from 'vitest'
import { screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { AISettingsProvider, useOpenAISettings } from './AISettings'
import { mockFetch, renderAt } from '../../test/utils'
import type { AISettingsResponse } from '../../api/types'

const BASE: AISettingsResponse = {
  can_edit: true, source: 'env', agy_bridge: false,
  providers: ['openai', 'agy', 'lmstudio', 'ollama', 'codex', 'anthropic'], efforts: ['low', 'medium', 'high'],
  settings: { order: ['agy'], agy_model: '', agy_effort: 'low', agy_timeout_sec: 180, lmstudio_url: 'http://localhost:1234', lmstudio_model: '', anthropic_model: 'claude-sonnet-5-5', ollama_url: '', ollama_model: '', openai_url: '', openai_model: '', codex_model: '' },
  anthropic_key: { set: false }, ollama_key: { set: false }, openai_key: { set: false },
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
  const open = async () => {
    ui()
    await userEvent.click(screen.getByRole('button', { name: 'abrir' }))
    return screen.findByRole('dialog', { name: 'Inteligencia artificial' })
  }

  it('shows only the chosen provider: picking Ollama Cloud asks for its key and model, and saves them once', async () => {
    const fetch = mockFetch({ '/api/ai/settings': BASE, '/api/ai/models': { models: [{ id: 'gpt-oss:120b' }, { id: 'kimi-k3' }] } })
    const d = await open()
    expect(d).toHaveTextContent('En uso: Antigravity')
    expect(within(d).getByRole('radio', { name: /Antigravity/ })).toHaveAttribute('aria-checked', 'true')
    // Only agy's fields: no key, no server URL.
    expect(within(d).queryByLabelText('Clave de API')).not.toBeInTheDocument()
    expect(within(d).queryByLabelText('Dirección del servidor')).not.toBeInTheDocument()

    await userEvent.click(within(d).getByRole('radio', { name: /Ollama/ }))
    const panel = within(d).getByRole('region', { name: 'Configuración de Ollama' })
    // Without a key nor URL the server uses the local Ollama: the form says so.
    expect(within(panel).getByRole('radio', { name: 'Servidor propio' })).toHaveAttribute('aria-checked', 'true')
    await userEvent.click(within(panel).getByRole('radio', { name: 'Ollama Cloud' }))
    expect(within(panel).getByRole('radio', { name: 'Ollama Cloud' })).toHaveAttribute('aria-checked', 'true')
    expect(within(panel).getByRole('combobox', { name: 'Modelo' })).toBeDisabled()
    await userEvent.type(within(panel).getByLabelText('Clave de API'), '7c46-prueba-0123456789.abcdef')
    await within(panel).findByRole('option', { name: 'gpt-oss:120b' })
    await userEvent.selectOptions(within(panel).getByRole('combobox', { name: 'Modelo' }), 'gpt-oss:120b')

    fetch.mockImplementationOnce(async () => new Response(JSON.stringify({ ...BASE, source: 'ui', updated_by: 'ana', updated_at: new Date().toISOString(),
      settings: { ...BASE.settings, order: ['ollama'], ollama_model: 'gpt-oss:120b' }, ollama_key: { set: true, source: 'ui' } }), { status: 200 }))
    await userEvent.click(within(d).getByRole('button', { name: 'Guardar cambios' }))
    await within(d).findByText(/Cambios guardados/)
    const put = calls(fetch).find(([, init]) => init?.method === 'PUT')!
    const body = JSON.parse(String(put[1]?.body))
    expect(body.settings.order).toEqual(['ollama'])
    expect(body.settings.ollama_model).toBe('gpt-oss:120b')
    expect(body.settings.ollama_url).toBe('https://ollama.com')
    expect(body.ollama_key).toBe('7c46-prueba-0123456789.abcdef')
    expect(body.anthropic_key).toBeUndefined()
    // The key is never shown back.
    expect(within(d).getByLabelText('Clave de API')).toHaveValue('')
    expect(within(d).getByLabelText('Clave de API')).toHaveAttribute('placeholder', expect.stringMatching(/guardada/))
  })

  it('the organization\'s own provider asks for its address, key and model, and saves them', async () => {
    const fetch = mockFetch({ '/api/ai/settings': BASE, '/api/ai/models': { models: [{ id: 'corp-large' }, { id: 'corp-small' }] } })
    const d = await open()
    await userEvent.click(within(d).getByRole('radio', { name: /IA de tu organización/ }))
    const panel = within(d).getByRole('region', { name: 'Configuración de IA de tu organización' })
    // Nothing can be tested until there is an address.
    expect(within(panel).getByRole('button', { name: 'Probar conexión' })).toBeDisabled()
    await userEvent.type(within(panel).getByLabelText('Dirección base'), 'https://ia.acme.example/v1')
    await userEvent.type(within(panel).getByLabelText('Clave de API'), 'corp-token-0123456789-abcdef')
    // The model is typed: a gateway may not publish its list.
    await userEvent.type(within(panel).getByRole('combobox', { name: 'Modelo' }), 'corp-large')
    expect(within(panel).getByRole('button', { name: 'Probar conexión' })).toBeEnabled()

    fetch.mockImplementationOnce(async () => new Response(JSON.stringify({ ...BASE, source: 'ui',
      settings: { ...BASE.settings, order: ['openai'], openai_url: 'https://ia.acme.example/v1', openai_model: 'corp-large' }, openai_key: { set: true, source: 'ui' } }), { status: 200 }))
    await userEvent.click(within(d).getByRole('button', { name: 'Guardar cambios' }))
    await within(d).findByText(/Cambios guardados/)
    const put = calls(fetch).find(([, init]) => init?.method === 'PUT')!
    const body = JSON.parse(String(put[1]?.body))
    expect(body.settings.order).toEqual(['openai'])
    expect(body.settings.openai_url).toBe('https://ia.acme.example/v1')
    expect(body.settings.openai_model).toBe('corp-large')
    expect(body.openai_key).toBe('corp-token-0123456789-abcdef')
    // The key is never shown again.
    expect(within(panel).getByLabelText('Clave de API')).toHaveValue('')
  })

  it('ChatGPT explains the one-time sign in, needs no key and lists the plan models', async () => {
    mockFetch({ '/api/ai/settings': BASE, '/api/ai/models': { models: [{ id: 'gpt-6.3-astra', label: 'GPT-6.3-Astra' }, { id: 'gpt-6-luna', label: 'GPT-6-Luna' }] } })
    const d = await open()
    await userEvent.click(within(d).getByRole('radio', { name: /ChatGPT/ }))
    const panel = within(d).getByRole('region', { name: 'Configuración de ChatGPT' })
    expect(panel).toHaveTextContent('codex login')
    expect(panel).toHaveTextContent('Sign in with ChatGPT')
    expect(within(panel).queryByLabelText('Clave de API')).not.toBeInTheDocument()
    expect(await within(panel).findByRole('option', { name: 'GPT-6.3-Astra — gpt-6.3-astra' })).toBeInTheDocument()
  })

  it('fallback adds the other providers after the chosen one; «Sin IA» turns it off', async () => {
    const fetch = mockFetch({ '/api/ai/settings': BASE, '/api/ai/models': { models: [] } })
    const d = await open()
    await userEvent.click(within(d).getByRole('checkbox', { name: /usar otro proveedor/ }))
    await userEvent.click(within(d).getByRole('radio', { name: /Sin IA/ }))
    expect(within(d).queryByRole('region')).not.toBeInTheDocument()
    await userEvent.click(within(d).getByRole('radio', { name: /LM Studio/ }))
    await userEvent.click(within(d).getByRole('button', { name: 'Guardar cambios' }))
    const put = calls(fetch).find(([, init]) => init?.method === 'PUT')!
    expect(JSON.parse(String(put[1]?.body)).settings.order).toEqual(['lmstudio'])
  })

  it('tests the chosen provider with the values being edited, without saving', async () => {
    const fetch = mockFetch({ '/api/ai/settings': { ...BASE, settings: { ...BASE.settings, order: ['lmstudio'] } }, '/api/ai/models': MODELS, '/api/ai/test': { ok: true, provider: 'lmstudio', model: 'qwen/qwen3.8-27b', latency_ms: 900 } })
    const d = await open()
    const url = within(d).getByLabelText('Dirección del servidor')
    await userEvent.clear(url)
    await userEvent.type(url, 'http://10.0.0.5:1234')
    await userEvent.click(within(d).getByRole('button', { name: 'Probar conexión' }))
    expect(await within(d).findByText(/Respondió en 0,9 s/)).toBeInTheDocument()
    const call = calls(fetch).find(([u]) => String(u).startsWith('/api/ai/test'))!
    expect(JSON.parse(String(call[1]?.body))).toMatchObject({ provider: 'lmstudio', settings: { lmstudio_url: 'http://10.0.0.5:1234' } })
    expect(calls(fetch).some(([, init]) => init?.method === 'PUT')).toBe(false)
  })

  it('is read-only for non-admins', async () => {
    mockFetch({ '/api/ai/settings': { ...BASE, can_edit: false, settings: { ...BASE.settings, order: ['lmstudio'] } } })
    const d = await open()
    expect(d).toHaveTextContent('Solo un administrador puede cambiar')
    expect(within(d).queryByRole('button', { name: 'Guardar cambios' })).not.toBeInTheDocument()
    expect(within(d).queryByRole('button', { name: 'Probar conexión' })).not.toBeInTheDocument()
    for (const r of within(d).getAllByRole('radio')) expect(r).toBeDisabled()
    await waitFor(() => expect(within(d).getByLabelText('Dirección del servidor')).toBeDisabled())
  })
})

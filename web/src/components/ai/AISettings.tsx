import { createContext, useCallback, useContext, useEffect, useRef, useState, type ReactNode } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { errorMessage, listAIModels, resetAISettings, saveAISettings, testAIProvider, useAISettings } from '../../api/client'
import type { AIDraft, AIKeyInfo, AIModel, AIProviderName, AISettings, AISettingsResponse, AITestResult } from '../../api/types'
import { ago } from '../../lib'
import { Icon } from '../Icon'
import { useDialog } from '../useDialog'
import './ai-settings.css'

const Ctx = createContext<() => void>(() => undefined)

/** Mounts the AI settings dialog once; any component can open it. */
export function AISettingsProvider({ children }: { children: ReactNode }) {
  const [open, setOpen] = useState(false)
  const show = useCallback(() => setOpen(true), [])
  return (
    <Ctx.Provider value={show}>
      {children}
      {open && <AISettingsModal onClose={() => setOpen(false)} />}
    </Ctx.Provider>
  )
}

export const useOpenAISettings = () => useContext(Ctx)

/** Order of the picker: subscriptions, then local, then API keys, then the organization's own provider. */
const PICK: AIProviderName[] = ['codex', 'agy', 'ollama', 'lmstudio', 'anthropic', 'openai']
const META: Record<AIProviderName, { title: string; desc: string }> = {
  openai: { title: 'OpenAI Connector', desc: 'La IA de tu organización u otro servicio compatible con OpenAI' },
  codex: { title: 'ChatGPT', desc: 'Tu suscripción de ChatGPT, vía Codex CLI' },
  agy: { title: 'Antigravity', desc: 'Tu cuenta de Google (Gemini)' },
  ollama: { title: 'Ollama', desc: 'Ollama Cloud o un servidor propio' },
  lmstudio: { title: 'LM Studio', desc: 'Modelos locales, nada sale de tu red' },
  anthropic: { title: 'Anthropic', desc: 'Claude con una clave de API' },
}
const TIMEOUTS = [60, 120, 180, 300, 600, 900]
const EFFORT_LABEL: Record<string, string> = { low: 'Bajo', medium: 'Medio', high: 'Alto' }
const OLLAMA_LOCAL = 'http://localhost:11434'
const OLLAMA_CLOUD = 'https://ollama.com'
/** Same rule as the server: no URL means Ollama Cloud only when there is a key. */
const isCloud = (u: string, hasKey: boolean) => (u === '' ? hasKey : u.replace(/\/+$/, '') === OLLAMA_CLOUD)

const sameSettings = (a: AISettings, b: AISettings) => JSON.stringify(a) === JSON.stringify(b)

type KeyName = 'anthropic' | 'ollama' | 'openai'
interface KeyDraft { value: string; clear: boolean }
const NO_KEYS: Record<KeyName, KeyDraft> = { anthropic: { value: '', clear: false }, ollama: { value: '', clear: false }, openai: { value: '', clear: false } }

function AISettingsModal({ onClose }: { onClose: () => void }) {
  const q = useAISettings()
  const qc = useQueryClient()
  const dialog = useDialog<HTMLDivElement>(onClose)
  const [draft, setDraft] = useState<AISettings | null>(null)
  const [keys, setKeys] = useState(NO_KEYS)
  const [busy, setBusy] = useState<'' | 'save' | 'reset'>('')
  const [confirmReset, setConfirmReset] = useState(false)
  const [err, setErr] = useState('')
  const [notice, setNotice] = useState('')

  useEffect(() => { if (q.data && !draft) setDraft(q.data.settings) }, [q.data, draft])

  const data = q.data
  const apply = (r: AISettingsResponse, msg: string) => {
    qc.setQueryData(['ai-settings'], r)
    qc.setQueryData(['ai-status'], r.status)
    setDraft(r.settings); setKeys(NO_KEYS); setNotice(msg); setErr('')
  }
  const wire: AIDraft | null = draft && {
    settings: draft,
    anthropic_key: keys.anthropic.value.trim() || undefined, clear_anthropic_key: keys.anthropic.clear || undefined,
    ollama_key: keys.ollama.value.trim() || undefined, clear_ollama_key: keys.ollama.clear || undefined,
    openai_key: keys.openai.value.trim() || undefined, clear_openai_key: keys.openai.clear || undefined,
  }
  const keysDirty = Object.values(keys).some((k) => k.value.trim() !== '' || k.clear)
  const dirty = !!(data && draft) && (!sameSettings(draft, data.settings) || keysDirty)

  const save = async () => {
    if (!wire) return
    setBusy('save'); setErr(''); setNotice('')
    try { apply(await saveAISettings(wire), 'Cambios guardados: ya se aplican para todo el equipo.') } catch (e) { setErr(errorMessage(e)) } finally { setBusy('') }
  }
  const reset = async () => {
    setBusy('reset'); setErr(''); setNotice(''); setConfirmReset(false)
    try { apply(await resetAISettings(), 'Se volvió a la configuración del servidor (variables de entorno).') } catch (e) { setErr(errorMessage(e)) } finally { setBusy('') }
  }

  const set = (patch: Partial<AISettings>) => { setDraft((d) => (d ? { ...d, ...patch } : d)); setNotice('') }
  const setKey = (k: KeyName, v: Partial<KeyDraft>) => { setKeys((ks) => ({ ...ks, [k]: { ...ks[k], ...v } })); setNotice('') }

  const chosen = draft?.order[0] as AIProviderName | undefined
  const fallback = !!draft && draft.order.length > 1
  const pick = (p: AIProviderName | null) => {
    if (!draft || !data) return
    if (!p) return set({ order: [] })
    set({ order: fallback ? [p, ...data.providers.filter((x) => x !== p)] : [p] })
  }
  const setFallback = (on: boolean) => {
    if (!draft || !data || !chosen) return
    set({ order: on ? [chosen, ...data.providers.filter((x) => x !== chosen)] : [chosen] })
  }
  const st = data?.status
  const ro = !data?.can_edit

  return (
    <div className="modal-backdrop" onClick={onClose}>
      <div ref={dialog} tabIndex={-1} className="modal ais" role="dialog" aria-modal="true" aria-labelledby="ais-title" onClick={(e) => e.stopPropagation()}>
        <div className="modal-head">
          <div>
            <h2 id="ais-title" className="ais-title"><Icon name="sparkle" /> Inteligencia artificial</h2>
            <p className="muted ais-sub">Elige quién responde. Se aplica al instante para todo el equipo.</p>
          </div>
          <button type="button" className="icon-btn" aria-label="Cerrar" onClick={onClose}><Icon name="close" /></button>
        </div>

        <div className="ais-body">
          {q.isLoading && <p className="muted" role="status">Cargando configuración…</p>}
          {q.isError && <div className="error-box" role="alert">{errorMessage(q.error)}</div>}
          {data && draft && (
            <>
              <div className={`ais-now ${st?.enabled ? 'on' : 'off'}`} role="status">
                <span className="ais-dot" aria-hidden="true" />
                {st?.enabled
                  ? <span>En uso: <b>{META[st.provider as AIProviderName]?.title ?? st.provider}</b> · <span className="mono">{st.model}</span></span>
                  : <span>{st?.message ?? 'IA desactivada'}</span>}
              </div>
              {ro && (
                <p className="ais-readonly"><Icon name="lock" /> Solo un administrador puede cambiar esta configuración (variable <code>ADMIN_LOGINS</code> del servidor).</p>
              )}

              <div className="ais-pick" role="radiogroup" aria-label="Proveedor">
                {PICK.filter((p) => data.providers.includes(p)).map((p) => {
                  const c = data.status.checked.find((x) => x.name === p)
                  return (
                    <button key={p} type="button" role="radio" aria-checked={chosen === p} disabled={ro} className="ais-tile" onClick={() => pick(p)}>
                      <b>{META[p].title}</b>
                      <span>{META[p].desc}</span>
                      {c && <i className={c.ok ? 'ok' : 'no'} title={c.ok ? 'Disponible' : c.error} aria-label={c.ok ? 'Disponible' : 'No disponible'} />}
                    </button>
                  )
                })}
                {/* Turning the AI off is a choice of the same group, kept small below the providers. */}
                <button type="button" role="radio" aria-checked={!chosen} disabled={ro} className="ais-off" title="El análisis funciona igual sin IA" onClick={() => pick(null)}>
                  Sin IA
                </button>
              </div>

              {chosen && (
                <section className="ais-panel" aria-label={`Configuración de ${META[chosen].title}`}>
                  <ProviderFields name={chosen} draft={draft} data={data} wire={wire!} set={set} ro={ro} keys={keys} setKey={setKey} pristine={!dirty} />
                  {!ro && (
                    <label className="ais-check">
                      <input type="checkbox" checked={fallback} onChange={(e) => setFallback(e.target.checked)} />
                      Si no responde, usar otro proveedor disponible
                    </label>
                  )}
                </section>
              )}
            </>
          )}
        </div>

        <div className="ais-foot">
          <div className="ais-meta muted" aria-live="polite">
            {err ? <span className="ais-err" role="alert">{err}</span>
              : notice ? <span className="ais-ok"><Icon name="check" /> {notice}</span>
                : data?.source === 'ui' ? <>Modificada {data.updated_by ? <>por <b>{data.updated_by}</b> </> : null}{ago(data.updated_at)}</>
                  : data ? 'Usando la configuración del servidor (variables de entorno).' : null}
          </div>
          {data?.can_edit && data.source === 'ui' && (
            confirmReset
              ? <span className="ais-confirm">¿Volver a la del servidor? <button type="button" className="btn btn-sm" onClick={reset} disabled={!!busy}>Sí, restablecer</button> <button type="button" className="btn btn-sm" onClick={() => setConfirmReset(false)}>No</button></span>
              : <button type="button" className="btn btn-sm ais-link" onClick={() => setConfirmReset(true)} disabled={!!busy}>Restablecer</button>
          )}
          <button type="button" className="btn btn-sm" onClick={onClose}>{dirty ? 'Cancelar' : 'Cerrar'}</button>
          {data?.can_edit && (
            <button type="button" className="btn btn-sm btn-primary" onClick={save} disabled={!dirty || !!busy}>{busy === 'save' ? 'Guardando…' : 'Guardar cambios'}</button>
          )}
        </div>
      </div>
    </div>
  )
}

interface FieldsProps {
  name: AIProviderName; draft: AISettings; data: AISettingsResponse; wire: AIDraft
  set: (p: Partial<AISettings>) => void; ro: boolean
  keys: Record<KeyName, KeyDraft>; setKey: (k: KeyName, v: Partial<KeyDraft>) => void
  /** The server's last check describes the saved values only. */
  pristine: boolean
}

/** Only what the chosen provider needs. */
function ProviderFields({ name, draft, data, wire, set, ro, keys, setKey, pristine }: FieldsProps) {
  const checked = data.status.checked.find((c) => c.name === name)
  const keyReady = (k: KeyName, info: AIKeyInfo) => !keys[k].clear && (info.set || keys[k].value.trim().length >= 20)
  const cloud = isCloud(draft.ollama_url, (data.ollama_key.set && !keys.ollama.clear) || keys.ollama.value.trim() !== '')
  const ready = name === 'anthropic' ? keyReady('anthropic', data.anthropic_key)
    : name === 'ollama' && cloud ? keyReady('ollama', data.ollama_key)
    : name === 'openai' ? /^https?:\/\/\S+$/.test(draft.openai_url ?? '') : true

  return (
    <div className="ais-fields">
      {pristine && checked && !checked.ok && checked.error && <p className="ais-why">{checked.error}</p>}

      {name === 'codex' && (
        <>
          {checked?.ok
            ? <p className="ais-note muted">Usa tu plan de ChatGPT con la sesión de Codex del servidor. No necesita clave.</p>
            : (
              <div className="ais-note">
                Usa tu plan de ChatGPT (Plus, Pro, Business…) sin clave de API, a través de Codex CLI en el servidor. Una sola vez:
                <code className="ais-cmd">npm i -g @openai/codex && codex login</code>
                y elige <b>Sign in with ChatGPT</b>.
              </div>
            )}
          <ModelField provider="codex" value={draft.codex_model} onChange={(v) => set({ codex_model: v })} wire={wire} ro={ro} defaultLabel="El predeterminado de Codex" />
        </>
      )}

      {name === 'agy' && (
        <>
          {data.agy_bridge && <p className="ais-note muted">La API corre en un contenedor: agy se ejecuta en el host a través del puente.</p>}
          <ModelField provider="agy" value={draft.agy_model} onChange={(v) => set({ agy_model: v })} wire={wire} ro={ro} defaultLabel="Predeterminado de agy" />
          <details className="ais-more">
            <summary>Opciones avanzadas</summary>
            <div className="ais-fields">
              <div className="ais-field">
                <span className="ais-label" id="ais-effort">Razonamiento</span>
                <div className="ais-seg" role="radiogroup" aria-labelledby="ais-effort">
                  {data.efforts.map((e) => (
                    <button key={e} type="button" role="radio" aria-checked={(draft.agy_effort || 'low') === e} disabled={ro} onClick={() => set({ agy_effort: e })}>{EFFORT_LABEL[e] ?? e}</button>
                  ))}
                </div>
              </div>
              <label className="ais-field">
                <span className="ais-label">Tiempo máximo por respuesta</span>
                <select value={draft.agy_timeout_sec || 180} disabled={ro} onChange={(e) => set({ agy_timeout_sec: Number(e.target.value) })}>
                  {TIMEOUTS.map((t) => <option key={t} value={t}>{t < 120 ? `${t} s` : `${t / 60} min`}</option>)}
                </select>
              </label>
            </div>
          </details>
        </>
      )}

      {name === 'ollama' && (
        <>
          <div className="ais-field ais-wide">
            <span className="ais-label" id="ais-ollama-where">Dónde</span>
            <div className="ais-seg" role="radiogroup" aria-labelledby="ais-ollama-where">
              <button type="button" role="radio" aria-checked={cloud} disabled={ro} onClick={() => set({ ollama_url: OLLAMA_CLOUD })}>Ollama Cloud</button>
              <button type="button" role="radio" aria-checked={!cloud} disabled={ro} onClick={() => set({ ollama_url: OLLAMA_LOCAL })}>Servidor propio</button>
            </div>
          </div>
          {cloud
            ? <KeyField id="ais-ollama-key" info={data.ollama_key} draft={keys.ollama} ro={ro} placeholder="Clave de ollama.com/settings/keys" onChange={(v) => setKey('ollama', v)} />
            : (
              <label className="ais-field">
                <span className="ais-label">Dirección del servidor</span>
                <input type="url" value={draft.ollama_url} placeholder={OLLAMA_LOCAL} disabled={ro} spellCheck={false}
                  onChange={(e) => set({ ollama_url: e.target.value.trim() })} />
              </label>
            )}
          <ModelField key={cloud ? 'cloud' : 'local'} provider="ollama" value={draft.ollama_model} onChange={(v) => set({ ollama_model: v })} wire={wire}
            ro={ro || !ready} defaultLabel="Elige un modelo" disabledHint={!ready ? 'Agrega la clave para ver los modelos.' : undefined} />
        </>
      )}

      {name === 'openai' && (
        <>
          <p className="ais-note muted ais-wide">
            El servicio de IA que tu organización pone a disposición —su propia pasarela o cualquier servidor que hable la API de chat de OpenAI—.
            Las preguntas y los fragmentos citados van solo a esa dirección.
          </p>
          <div className="ais-field">
            <label className="ais-label" htmlFor="ais-openai-url">Dirección base</label>
            <input id="ais-openai-url" type="url" value={draft.openai_url ?? ''} placeholder="https://ia.tu-organizacion.com/v1" disabled={ro} spellCheck={false}
              aria-describedby="ais-openai-url-help" onChange={(e) => set({ openai_url: e.target.value.trim() })} />
            <span className="ais-help" id="ais-openai-url-help">La misma que usarías como <code>base_url</code> en un SDK de OpenAI (suele terminar en <code>/v1</code>).</span>
          </div>
          <KeyField id="ais-openai-key" info={data.openai_key} draft={keys.openai} ro={ro} placeholder="Clave o token del servicio (si lo pide)" onChange={(v) => setKey('openai', v)} />
          <TypedModelField provider="openai" value={draft.openai_model ?? ''} onChange={(v) => set({ openai_model: v })} wire={wire} ro={ro} ready={ready} />
        </>
      )}

      {name === 'lmstudio' && (
        <>
          <label className="ais-field">
            <span className="ais-label">Dirección del servidor</span>
            <input type="url" value={draft.lmstudio_url} placeholder="http://localhost:1234" disabled={ro} spellCheck={false}
              onChange={(e) => set({ lmstudio_url: e.target.value.trim() })} />
          </label>
          <ModelField provider="lmstudio" value={draft.lmstudio_model} onChange={(v) => set({ lmstudio_model: v })} wire={wire} ro={ro} defaultLabel="El primero cargado en LM Studio" />
        </>
      )}

      {name === 'anthropic' && (
        <>
          <KeyField id="ais-anthropic-key" info={data.anthropic_key} draft={keys.anthropic} ro={ro} placeholder="sk-ant-…" onChange={(v) => setKey('anthropic', v)} />
          <ModelField provider="anthropic" value={draft.anthropic_model} onChange={(v) => set({ anthropic_model: v })} wire={wire} ro={ro || !ready}
            defaultLabel="Predeterminado del servidor" disabledHint={!ready ? 'Agrega una clave para ver los modelos.' : undefined} />
        </>
      )}

      {!ro && <TestRow name={name} wire={wire} disabled={!ready} />}
    </div>
  )
}

function KeyField({ id, info, draft, ro, placeholder, onChange }: {
  id: string; info: AIKeyInfo; draft: KeyDraft; ro: boolean; placeholder: string; onChange: (v: Partial<KeyDraft>) => void
}) {
  return (
    <div className="ais-field">
      <label className="ais-label" htmlFor={id}>Clave de API</label>
      <input id={id} aria-describedby={`${id}-help`} type="password" autoComplete="off" spellCheck={false} disabled={ro} value={draft.value}
        placeholder={draft.clear ? 'Se quitará al guardar' : info.set ? (info.source === 'env' ? '•••••••• definida en el servidor' : '•••••••• guardada (cifrada)') : placeholder}
        onChange={(e) => onChange({ value: e.target.value, clear: false })} />
      <span className="ais-help" id={`${id}-help`}>
        Se guarda cifrada y nunca se vuelve a mostrar.
        {info.source === 'ui' && !ro && !draft.clear && <> <button type="button" className="ais-inline" onClick={() => onChange({ clear: true, value: '' })}>Quitar</button></>}
        {draft.clear && <> <button type="button" className="ais-inline" onClick={() => onChange({ clear: false })}>Deshacer</button></>}
      </span>
    </div>
  )
}

function TestRow({ name, wire, disabled }: { name: AIProviderName; wire: AIDraft; disabled: boolean }) {
  const [test, setTest] = useState<AITestResult | null>(null)
  const [testing, setTesting] = useState(false)
  useEffect(() => setTest(null), [name])
  const run = async () => {
    setTesting(true); setTest(null)
    try { setTest(await testAIProvider(name, wire)) } catch (e) { setTest({ ok: false, provider: name, error: errorMessage(e) }) } finally { setTesting(false) }
  }
  return (
    <div className="ais-test">
      <button type="button" className="btn btn-sm" onClick={run} disabled={testing || disabled}>{testing ? 'Probando…' : 'Probar conexión'}</button>
      <span aria-live="polite">
        {test && (test.ok
          ? <span className="ais-ok"><Icon name="check" /> Respondió en {((test.latency_ms ?? 0) / 1000).toFixed(1).replace('.', ',')} s con <span className="mono">{test.model}</span></span>
          : <span className="ais-err">{test.stage === 'ping' ? 'Disponible, pero no respondió: ' : ''}{test.error}</span>)}
        {!test && !testing && <span className="muted">Una consulta mínima real, sin guardar.</span>}
      </span>
    </div>
  )
}

/**
 * Model of a server that may not publish its list: the name is typed, with the
 * server's models as suggestions when it has them.
 */
function TypedModelField({ provider, value, onChange, wire, ro, ready }: {
  provider: AIProviderName; value: string; onChange: (v: string) => void; wire: AIDraft; ro: boolean; ready: boolean
}) {
  const [models, setModels] = useState<AIModel[]>([])
  const [note, setNote] = useState('')
  const wireRef = useRef(wire)
  wireRef.current = wire
  const load = useCallback(async () => {
    setNote('Buscando modelos…')
    try {
      const r = await listAIModels(provider, wireRef.current)
      setModels(r.models ?? [])
      setNote(r.error ? r.error : r.models?.length ? `${r.models.length} ${r.models.length === 1 ? 'modelo disponible' : 'modelos disponibles'}` : 'El servicio no publica su lista: escribe el nombre del modelo.')
    } catch (e) { setModels([]); setNote(errorMessage(e)) }
  }, [provider])
  // An address already there (saved, or from the server) lists its models on opening; while it is being typed, the button does.
  const opened = useRef(false)
  useEffect(() => {
    if (opened.current) return
    opened.current = true
    if (ready && !ro) void load()
  }, [ready, ro, load])
  const id = `ais-model-${provider}`
  return (
    <div className="ais-field">
      <label className="ais-label" htmlFor={id}>Modelo</label>
      <div className="ais-row">
        <input id={id} type="text" list={`${id}-list`} value={value} disabled={ro} spellCheck={false} autoComplete="off" placeholder="Nombre del modelo"
          aria-describedby={`${id}-help`} onChange={(e) => onChange(e.target.value.trim())} />
        <datalist id={`${id}-list`}>{models.map((m) => <option key={m.id} value={m.id} />)}</datalist>
        {!ro && <button type="button" className="icon-btn" aria-label="Buscar los modelos del servicio" title="Buscar los modelos del servicio" onClick={() => void load()} disabled={!ready}><Icon name="refresh" /></button>}
      </div>
      <span className="ais-help" id={`${id}-help`}>{note || 'Como lo nombra el servicio. El botón busca los que publica.'}</span>
    </div>
  )
}

function ModelField({ provider, value, onChange, wire, ro, defaultLabel, disabledHint }: {
  provider: AIProviderName; value: string; onChange: (v: string) => void; wire: AIDraft; ro: boolean; defaultLabel: string; disabledHint?: string
}) {
  const [models, setModels] = useState<AIModel[] | null>(null)
  const [loading, setLoading] = useState(false)
  const [err, setErr] = useState('')
  // The list uses the URL/key being edited at the moment it is requested.
  const wireRef = useRef(wire)
  wireRef.current = wire
  const load = useCallback(async () => {
    setLoading(true); setErr('')
    try {
      const r = await listAIModels(provider, wireRef.current)
      setModels(r.models); if (r.error) setErr(r.error)
    } catch (e) { setErr(errorMessage(e)) } finally { setLoading(false) }
  }, [provider])
  useEffect(() => { if (!ro && models === null) void load() }, [ro, models, load])
  const id = `ais-model-${provider}`
  const known = models?.some((m) => m.id === value)
  return (
    <div className="ais-field">
      <label className="ais-label" htmlFor={id}>Modelo</label>
      <div className="ais-row">
        <select id={id} value={value} disabled={ro} onChange={(e) => onChange(e.target.value)}>
          <option value="">{defaultLabel}</option>
          {value && !known && <option value={value}>{value}</option>}
          {models?.map((m) => <option key={m.id} value={m.id}>{m.label && m.label !== m.id ? `${m.label} — ${m.id}` : m.id}{m.loaded ? ' · cargado' : ''}</option>)}
        </select>
        {!ro && <button type="button" className="icon-btn" aria-label="Actualizar la lista de modelos" title="Actualizar la lista de modelos" onClick={() => void load()} disabled={loading}><Icon name="refresh" /></button>}
      </div>
      <span className="ais-help">
        {disabledHint ?? (loading ? 'Buscando modelos…' : err ? <span className="ais-err">{err}</span> : models ? `${models.length} ${models.length === 1 ? 'modelo disponible' : 'modelos disponibles'}` : '')}
      </span>
    </div>
  )
}

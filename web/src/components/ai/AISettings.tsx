import { createContext, useCallback, useContext, useEffect, useRef, useState, type ReactNode } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { errorMessage, listAIModels, resetAISettings, saveAISettings, testAIProvider, useAISettings } from '../../api/client'
import type { AIDraft, AIModel, AIProviderName, AISettings, AISettingsResponse, AITestResult } from '../../api/types'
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

const META: Record<AIProviderName, { title: string; desc: string }> = {
  agy: { title: 'Antigravity (agy)', desc: 'Gemini y otros modelos con la sesión de Google del servidor. No necesita clave.' },
  lmstudio: { title: 'LM Studio', desc: 'Modelos locales: el código no sale de tu red.' },
  anthropic: { title: 'Anthropic', desc: 'Claude por API, con una clave de tu organización.' },
}
const TIMEOUTS = [60, 120, 180, 300, 600, 900]
const EFFORT_LABEL: Record<string, string> = { low: 'Bajo', medium: 'Medio', high: 'Alto' }

const sameSettings = (a: AISettings, b: AISettings) => JSON.stringify(a) === JSON.stringify(b)

function AISettingsModal({ onClose }: { onClose: () => void }) {
  const q = useAISettings()
  const qc = useQueryClient()
  const dialog = useDialog<HTMLDivElement>(onClose)
  const [draft, setDraft] = useState<AISettings | null>(null)
  const [key, setKey] = useState('')
  const [clearKey, setClearKey] = useState(false)
  const [busy, setBusy] = useState<'' | 'save' | 'reset'>('')
  const [confirmReset, setConfirmReset] = useState(false)
  const [err, setErr] = useState('')
  const [notice, setNotice] = useState('')

  useEffect(() => { if (q.data && !draft) setDraft(q.data.settings) }, [q.data, draft])

  const data = q.data
  const apply = (r: AISettingsResponse, msg: string) => {
    qc.setQueryData(['ai-settings'], r)
    qc.setQueryData(['ai-status'], r.status)
    setDraft(r.settings); setKey(''); setClearKey(false); setNotice(msg); setErr('')
  }
  const wire: AIDraft | null = draft && { settings: draft, anthropic_key: key.trim() || undefined, clear_anthropic_key: clearKey || undefined }
  const dirty = !!(data && draft) && (!sameSettings(draft, data.settings) || key.trim() !== '' || clearKey)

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
  const toggle = (p: AIProviderName) => draft && set({ order: draft.order.includes(p) ? draft.order.filter((x) => x !== p) : [...draft.order, p] })
  const move = (p: AIProviderName, dir: -1 | 1) => {
    if (!draft) return
    const o = [...draft.order]
    const i = o.indexOf(p), j = i + dir
    if (i < 0 || j < 0 || j >= o.length) return
    ;[o[i], o[j]] = [o[j]!, o[i]!]
    set({ order: o })
  }

  const rows: AIProviderName[] = draft && data ? [...draft.order, ...data.providers.filter((p) => !draft.order.includes(p))] : []
  const st = data?.status

  return (
    <div className="modal-backdrop" onClick={onClose}>
      <div ref={dialog} tabIndex={-1} className="modal ais" role="dialog" aria-modal="true" aria-labelledby="ais-title" onClick={(e) => e.stopPropagation()}>
        <div className="modal-head">
          <div>
            <h2 id="ais-title" className="ais-title"><Icon name="sparkle" /> Inteligencia artificial</h2>
            <p className="muted ais-sub">Qué proveedor responde, en qué orden y con qué modelo. Se aplica al instante para todo el equipo.</p>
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
              {!data.can_edit && (
                <p className="ais-readonly"><Icon name="lock" /> Solo un administrador puede cambiar esta configuración (variable <code>ADMIN_LOGINS</code> del servidor).</p>
              )}

              <h3 className="ais-h">Proveedores por prioridad</h3>
              <p className="muted ais-hint">Responde el primero habilitado que esté disponible; si falla, se usa el siguiente.</p>
              <ol className="ais-list">
                {rows.map((p) => {
                  const rank = draft.order.indexOf(p)
                  return (
                    <ProviderCard key={p} name={p} rank={rank} count={draft.order.length} draft={draft} data={data} set={set}
                      onToggle={() => toggle(p)} onMove={(d) => move(p, d)} wire={wire!}
                      keyInput={key} setKeyInput={(v) => { setKey(v); setClearKey(false); setNotice('') }}
                      clearKey={clearKey} setClearKey={(v) => { setClearKey(v); if (v) setKey(''); setNotice('') }} />
                  )
                })}
              </ol>
              {draft.order.length === 0 && <p className="ais-warn" role="status"><Icon name="alert" /> Sin proveedores habilitados la IA queda desactivada: el análisis sigue funcionando, sin textos ni respuestas de IA.</p>}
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

interface CardProps {
  name: AIProviderName; rank: number; count: number
  draft: AISettings; data: AISettingsResponse; wire: AIDraft
  set: (p: Partial<AISettings>) => void
  onToggle: () => void; onMove: (d: -1 | 1) => void
  keyInput: string; setKeyInput: (v: string) => void
  clearKey: boolean; setClearKey: (v: boolean) => void
}

function ProviderCard({ name, rank, count, draft, data, wire, set, onToggle, onMove, keyInput, setKeyInput, clearKey, setClearKey }: CardProps) {
  const on = rank >= 0
  const ro = !data.can_edit
  const checked = data.status.checked.find((c) => c.name === name)
  const inUse = data.status.enabled && data.status.provider === name
  const [test, setTest] = useState<AITestResult | null>(null)
  const [testing, setTesting] = useState(false)
  const runTest = async () => {
    setTesting(true); setTest(null)
    try { setTest(await testAIProvider(name, wire)) } catch (e) { setTest({ ok: false, provider: name, error: errorMessage(e) }) } finally { setTesting(false) }
  }
  const status = inUse ? { cls: 'badge-ok', text: 'En uso' }
    : checked?.ok ? { cls: 'badge-info', text: 'Disponible' }
      : checked ? { cls: 'badge-medio', text: 'No disponible' }
        : { cls: '', text: 'Deshabilitado' }
  const keyReady = name !== 'anthropic' || (!clearKey && (data.anthropic_key.set || keyInput.trim().length >= 20))
  const titleId = `ais-${name}`

  return (
    <li className={`ais-card ${on ? '' : 'disabled'}`} aria-labelledby={titleId}>
      <div className="ais-card-head">
        <span className="ais-rank" aria-hidden="true">{on ? rank + 1 : '–'}</span>
        <div className="ais-card-title">
          <b id={titleId}>{META[name].title}</b>
          <span className="muted">{META[name].desc}</span>
        </div>
        <span className={`chip ${status.cls}`} title={checked?.error}>{status.text}</span>
        {!ro && on && (
          <span className="ais-move">
            <button type="button" className="icon-btn" aria-label={`Subir prioridad de ${META[name].title}`} disabled={rank === 0} onClick={() => onMove(-1)}><Icon name="up" /></button>
            <button type="button" className="icon-btn" aria-label={`Bajar prioridad de ${META[name].title}`} disabled={rank === count - 1} onClick={() => onMove(1)}><Icon name="down" /></button>
          </span>
        )}
        <button type="button" role="switch" aria-checked={on} aria-label={`Habilitar ${META[name].title}`} className="ais-switch" disabled={ro} onClick={onToggle}><span /></button>
      </div>
      {checked && !checked.ok && checked.error && on && <p className="ais-why">{checked.error}</p>}

      {on && (
        <div className="ais-fields">
          {name === 'agy' && (
            <>
              {data.agy_bridge && <p className="muted ais-note">La API corre en un contenedor: agy se ejecuta en el host a través del puente.</p>}
              <ModelField provider="agy" value={draft.agy_model} onChange={(v) => set({ agy_model: v })} wire={wire} ro={ro} defaultLabel="Predeterminado de agy" />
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
              <div className="ais-field">
                <label className="ais-label" htmlFor="ais-key">Clave de API</label>
                <input id="ais-key" aria-describedby="ais-key-help" type="password" autoComplete="off" spellCheck={false} disabled={ro} value={keyInput}
                  placeholder={clearKey ? 'Se quitará al guardar' : data.anthropic_key.set ? (data.anthropic_key.source === 'env' ? '•••••••• definida en el servidor' : '•••••••• guardada (cifrada)') : 'sk-ant-…'}
                  onChange={(e) => setKeyInput(e.target.value)} />
                <span className="ais-help" id="ais-key-help">Se guarda cifrada y nunca se vuelve a mostrar.{data.anthropic_key.source === 'ui' && !ro && !clearKey && <> <button type="button" className="ais-inline" onClick={() => setClearKey(true)}>Quitar la clave guardada</button></>}{clearKey && <> <button type="button" className="ais-inline" onClick={() => setClearKey(false)}>Deshacer</button></>}</span>
              </div>
              <ModelField provider="anthropic" value={draft.anthropic_model} onChange={(v) => set({ anthropic_model: v })} wire={wire} ro={ro || !keyReady} defaultLabel="Predeterminado del servidor" disabledHint={!keyReady ? 'Agrega una clave para ver los modelos.' : undefined} />
            </>
          )}
          {!ro && (
            <div className="ais-test">
              <button type="button" className="btn btn-sm" onClick={runTest} disabled={testing || !keyReady}>{testing ? 'Probando…' : 'Probar conexión'}</button>
              <span aria-live="polite">
                {test && (test.ok
                  ? <span className="ais-ok"><Icon name="check" /> Respondió en {((test.latency_ms ?? 0) / 1000).toFixed(1).replace('.', ',')} s con <span className="mono">{test.model}</span></span>
                  : <span className="ais-err">{test.stage === 'ping' ? 'Disponible, pero no respondió: ' : ''}{test.error}</span>)}
                {!test && !testing && <span className="muted">Hace una consulta mínima real con estos valores, sin guardarlos.</span>}
              </span>
            </div>
          )}
        </div>
      )}
    </li>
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

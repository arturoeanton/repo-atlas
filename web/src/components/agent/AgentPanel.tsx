import { useCallback, useEffect, useId, useRef, useState, type FormEvent } from 'react'
import { Link, useSearchParams } from 'react-router-dom'
import { streamAgent, useAIStatus } from '../../api/client'
import type { AgentEvent, Highlight, MentionRef } from '../../api/types'
import { useHighlights } from '../Highlight'
import { Icon } from '../Icon'
import { useOpenAISettings } from '../ai/AISettings'
import { AgentAnswer, nodeLabel } from './AgentAnswer'
import { liveMentions, MentionInput, withMentions } from './MentionInput'
import { suggestionsFor, VIEW_LABELS } from './suggestions'
import { controllers, nextTurnId, useAgentSession, type Turn } from './session'
import './agent.css'

// Contract used by the map views; keep the props stable.
export interface AgentPanelProps {
  workspace: string
  /** current view: topology | sequence | states | packages */
  view: string
  /** selected node / flow / machine id, sent as screen context */
  node?: string
  flow?: string
  machine?: string
  commit?: string
  onClose?: () => void
  /** optional: called when a [node:…] citation is clicked (besides highlighting it) */
  onSelectNode?: (id: string) => void
}

const providerLabel = (provider?: string, model?: string) => (provider ? (model ? `${provider} · ${model}` : provider) : '')

/** Architecture agent side panel (mock/Agent.dc.html): read-only Q&A over the analysis, with code citations. */
export function AgentPanel({ workspace, view, node, flow, machine, commit, onClose, onSelectNode }: AgentPanelProps) {
  const ai = useAIStatus()
  const openAI = useOpenAISettings()
  const { highlights, setHighlights } = useHighlights()
  // The conversation lives per workspace outside the view: switching tabs
  // keeps it, and an answer in progress keeps streaming.
  const [session, patch] = useAgentSession(workspace)
  const { turns, input, mentions, provider } = session
  const setInput = useCallback((v: string) => patch({ input: v }), [patch])
  const setMentions = useCallback((v: MentionRef[]) => patch({ mentions: v }), [patch])
  const setProvider = useCallback((v: string) => patch({ provider: v }), [patch])
  const setTurns = useCallback((f: (ts: Turn[]) => Turn[]) => patch((s) => ({ turns: f(s.turns) })), [patch])
  const [copied, setCopied] = useState(false)
  const hl = useRef<Highlight[]>([])
  const body = useRef<HTMLDivElement>(null)
  const inputId = useId()
  const hintId = useId()

  const busy = turns.some((t) => t.status === 'streaming')
  const enabled = ai.data?.enabled === true
  const disabled = ai.isError || (ai.data && !ai.data.enabled)
  const selected = node ? nodeLabel(node) : flow ?? machine?.split(":").pop()
  const shownProvider = provider || providerLabel(ai.data?.provider, ai.data?.model)

  useEffect(() => {
    const el = body.current
    if (el) el.scrollTop = el.scrollHeight
  }, [turns])

  const update = (id: number, f: (t: Turn) => Turn) => setTurns((ts) => ts.map((t) => (t.id === id ? f(t) : t)))

  const ask = useCallback(async (raw: string, picked: MentionRef[] = []) => {
    const message = raw.trim()
    if (!message || busy || !enabled) return
    const refs = liveMentions(message, picked)
    const id = nextTurnId()
    const history = turns
      .filter((t) => t.status === 'done' && t.text)
      .flatMap((t) => [{ role: 'user' as const, content: t.question }, { role: 'assistant' as const, content: t.text }])
    hl.current = []
    setHighlights([])
    setCopied(false)
    patch((s) => ({ input: '', mentions: [], turns: [...s.turns, { id, question: message, mentions: refs, steps: [], text: '', status: 'streaming', highlights: [] }] }))
    const ac = new AbortController()
    controllers.set(workspace, ac)
    let finished = false
    const onEvent = (e: AgentEvent) => {
      switch (e.type) {
        case 'status':
          setProvider(providerLabel(e.provider, e.model))
          break
        case 'step':
          if (e.step) { const s = e.step; update(id, (t) => ({ ...t, steps: [...t.steps, s] })) }
          break
        case 'highlight':
          if (e.highlight) {
            hl.current = [...hl.current, e.highlight]
            const h = hl.current
            setHighlights(h)
            update(id, (t) => ({ ...t, highlights: h }))
          }
          break
        case 'delta':
          if (e.text) { const s = e.text; update(id, (t) => ({ ...t, text: t.text + s })) }
          break
        case 'done': {
          finished = true
          const hs = e.highlights?.length ? e.highlights : hl.current
          if (e.highlights?.length) setHighlights(e.highlights)
          if (e.provider) setProvider(providerLabel(e.provider, e.model))
          update(id, (t) => ({
            ...t, status: 'done', text: e.answer ?? t.text, citations: e.citations ?? [], verified: e.verified === true,
            cached: e.cached, steps: e.steps?.length ? e.steps : t.steps, highlights: hs,
          }))
          break
        }
        case 'error':
          finished = true
          update(id, (t) => ({ ...t, status: 'error', error: e.message || 'El agente no pudo responder.' }))
          break
      }
    }
    try {
      const body = { message, context: { view, node, flow, machine, commit }, history, ...(refs.length ? { mentions: refs.map(({ kind, id }) => ({ kind, id })) } : {}) }
      await streamAgent(workspace, body, onEvent, ac.signal)
      if (!finished) update(id, (t) => ({ ...t, status: 'error', error: 'La respuesta se interrumpió antes de terminar.' }))
    } catch (err) {
      if (ac.signal.aborted) update(id, (t) => ({ ...t, status: 'cancelled' }))
      else update(id, (t) => ({ ...t, status: 'error', error: (err as Error).message || 'Error de red' }))
    } finally {
      if (controllers.get(workspace) === ac) controllers.delete(workspace)
    }
  }, [busy, enabled, turns, setHighlights, workspace, view, node, flow, machine, commit, patch, setProvider, setTurns])

  // ?ask=<question> (e.g. from «Pregúntale al código» in Teoría) is sent once AI is ready.
  const [params, setParams] = useSearchParams()
  const pendingAsk = params.get('ask')
  useEffect(() => {
    if (!pendingAsk || !enabled || busy) return
    const next = new URLSearchParams(params)
    next.delete('ask')
    setParams(next, { replace: true })
    void ask(pendingAsk)
  }, [pendingAsk, enabled, busy, ask, params, setParams])

  const stop = () => controllers.get(workspace)?.abort()
  const submit = (e: FormEvent) => { e.preventDefault(); void ask(input, mentions) }
  const onNode = (id: string) => { setHighlights([{ ids: [id], role: 'source' }]); onSelectNode?.(id) }
  const copy = async (text: string) => {
    try { await navigator.clipboard.writeText(text); setCopied(true) } catch { /* clipboard unavailable */ }
  }

  const last = turns[turns.length - 1]
  const suggestions = suggestionsFor(view, selected)
  const seqHref = flow ? `/w/${workspace}/sequence/${encodeURIComponent(flow)}` : `/w/${workspace}/sequence`
  const showSeqLink = view !== 'sequence' && !!last && last.status === 'done' && (!!flow || last.highlights.length > 0)

  return (
    <aside aria-label="Agente de arquitectura" className="agent-panel">
      <div className="agent-head">
        <svg aria-hidden="true" width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="var(--accent)" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round"><path d="M4 5h16v11H9l-5 4V5z" /><path d="M8 9.5h8M8 12.5h5" /></svg>
        <div className="agent-head-text">
          <b>Agente de arquitectura</b>
          <span>Solo lectura · responde con citas al código</span>
        </div>
        {onClose && (
          <button type="button" className="agent-close" aria-label="Ocultar el agente" title="Ocultar (⌘J)" onClick={onClose}><Icon name="hide-right" size={18} /></button>
        )}
      </div>

      <div className="agent-context">
        <span>Contexto:</span>
        <span className="agent-pill">{VIEW_LABELS[view] ?? view} · {workspace}</span>
        {selected && <span className="agent-pill agent-pill-sel">{selected}</span>}
        {commit && <span>· commit {commit.replace(/^content-/, "").slice(0, 7)}</span>}
      </div>

      <div className="agent-body" ref={body} aria-live="polite" aria-busy={busy}>
        {ai.isLoading && <p className="muted" style={{ margin: 0, fontSize: 13 }}>Comprobando el proveedor de IA…</p>}
        {disabled && (
          <div className="agent-disabled" role="status">
            <b><Icon name="lock" />El agente no está disponible</b>
            <span>{ai.data?.message || (ai.error as Error | null)?.message || 'No se pudo consultar el estado del proveedor de IA.'}</span>
            <span>El resto de RepoAtlas (mapas, métricas, teoría) sigue funcionando sin IA.</span>
          </div>
        )}
        {enabled && turns.length === 0 && (
          <p className="muted" style={{ margin: 0, fontSize: 13, lineHeight: '19px' }}>
            Pregunta sobre la arquitectura de <b>{workspace}</b>: el agente consulta el análisis, cita archivo y línea, y resalta en el mapa los nodos implicados.
          </p>
        )}

        {turns.map((t) => (
          <div key={t.id} className="agent-turn">
            <div className="agent-q">{withMentions(t.question, t.mentions, 'agent-q-mention')}</div>
            {(t.steps.length > 0 || t.status === 'streaming') && (
              <details className="agent-steps">
                <summary>{t.steps.length} {t.steps.length === 1 ? 'consulta' : 'consultas'} al análisis{t.status === 'streaming' && !t.text ? '…' : ''}</summary>
                {t.steps.length > 0 && (
                  <ul>
                    {t.steps.map((s, i) => (
                      <li key={i}><Icon name="check" size={14} /><span>{s.tool} · {s.summary}</span></li>
                    ))}
                  </ul>
                )}
              </details>
            )}
            {t.text && <AgentAnswer text={t.text} citations={t.status === 'streaming' ? undefined : t.citations ?? []} onNode={onNode} />}
            {t.status === 'streaming' && (
              <span className="agent-typing" aria-label="El agente está respondiendo"><i /><i /><i /></span>
            )}
            {t.status === 'error' && <div className="error-box" role="alert" style={{ fontSize: 13 }}>{t.error}</div>}
            {t.status === 'cancelled' && <span className="muted" style={{ fontSize: 12 }}>Respuesta cancelada.</span>}
            {t.status === 'done' && (
              <div className="agent-meta">
                {t.verified
                  ? <span className="agent-badge agent-badge-ok"><Icon name="check" size={12} />Verificado · {t.citations?.length ?? 0} {t.citations?.length === 1 ? 'cita' : 'citas'}</span>
                  : <span className="agent-badge agent-badge-warn" title="La respuesta no tiene citas validadas contra el análisis"><Icon name="alert" size={12} />no verificado</span>}
                {t.cached && <span>· desde caché</span>}
              </div>
            )}
            {t === last && t.status === 'done' && (
              <div className="agent-actions">
                {showSeqLink && <Link className="btn btn-sm" to={seqHref}>Ver impacto como secuencia</Link>}
                {highlights.length > 0 && <button type="button" className="btn btn-sm" onClick={() => setHighlights([])}>Limpiar resaltado</button>}
                <button type="button" className="btn btn-sm" onClick={() => void copy(t.text)}><Icon name="copy" size={14} />{copied ? 'Copiado' : 'Copiar respuesta'}</button>
              </div>
            )}
          </div>
        ))}

        {enabled && !busy && (
          <div className="agent-sugg">
            <span>{turns.length ? 'Seguir preguntando' : 'Puedes preguntar'}</span>
            <div>
              {suggestions.map((s) => <button key={s} type="button" className="agent-chip" onClick={() => void ask(s)}>{s}</button>)}
            </div>
          </div>
        )}
      </div>

      <form className="agent-form" onSubmit={submit}>
        <label htmlFor={inputId} className="sr-only">Pregunta al agente</label>
        <div className="agent-input">
          <MentionInput
            workspace={workspace} id={inputId} value={input} onChange={setInput} mentions={mentions} onMentionsChange={setMentions}
            onSubmit={() => void ask(input, mentions)} describedBy={hintId} disabled={!enabled}
            placeholder={enabled ? 'Pregunta sobre el código, un flujo o una falla… (@ para referenciar)' : 'Agente no disponible'}
          />
          {busy ? (
            <button type="button" className="agent-send stop" aria-label="Detener respuesta" onClick={stop}>
              <svg aria-hidden="true" width="14" height="14" viewBox="0 0 24 24" fill="currentColor"><rect x="5" y="5" width="14" height="14" rx="2" /></svg>
            </button>
          ) : (
            <button type="submit" className="agent-send" aria-label="Enviar" disabled={!enabled || !input.trim()}>
              <svg aria-hidden="true" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round"><path d="M4 12 20 4l-6 16-3-7-7-1z" /></svg>
            </button>
          )}
        </div>
        <div className="agent-hint" id={hintId}>
          <span>Usa <code>@</code> para referenciar un repo, archivo, endpoint, tabla o componente</span>
          {enabled && shownProvider && <button type="button" className="agent-provider" title="Proveedor de IA que responde: cambiar en Configuración de IA" onClick={openAI}>{shownProvider}</button>}
          {disabled && <button type="button" className="agent-provider" onClick={openAI}>Configurar IA</button>}
        </div>
      </form>
    </aside>
  )
}

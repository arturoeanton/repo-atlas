import { useEffect, useId, useLayoutEffect, useRef, useState, type KeyboardEvent, type ReactNode } from 'react'
import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { api } from '../../api/client'
import type { MentionItem, MentionKind, MentionRef } from '../../api/types'
import { Icon } from '../Icon'

export const KIND_LABEL: Record<MentionKind, string> = {
  repo: 'Repositorio', file: 'Archivo', endpoint: 'Endpoint', table: 'Tabla', component: 'Infraestructura', machine: 'Estados',
}
const KIND_ICON: Record<MentionKind, string> = { repo: 'logo', file: 'file', endpoint: 'send', table: 'table', component: 'globe', machine: 'refresh' }

/** The «@» being typed before the caret: where it starts and its text. */
export function mentionTrigger(text: string, caret: number): { start: number; query: string } | null {
  const before = text.slice(0, caret)
  const at = before.lastIndexOf('@')
  if (at < 0) return null
  if (at > 0 && !/[\s([{"'¿¡]/.test(before[at - 1]!)) return null // e-mails, "a@b"
  const query = before.slice(at + 1)
  if (query.length > 60 || /[\n\r]/.test(query) || /\s{2}/.test(query)) return null
  // A space ends the mention unless it continues a route ("POST /inv").
  if (/\s/.test(query) && !/^(GET|POST|PUT|PATCH|DELETE|HEAD|OPTIONS)\s\S*$/i.test(query)) return null
  return { start: at, query }
}

/** The picked mentions still present in the text. */
export const liveMentions = (text: string, ms: MentionRef[]) => ms.filter((m) => text.includes(`@${m.label}`))

/** Renders text with its «@mentions» as pills (input backdrop and sent bubbles). */
export function withMentions(text: string, ms: MentionRef[], cls: string): ReactNode[] {
  const labels = [...new Set(ms.map((m) => `@${m.label}`))].sort((a, b) => b.length - a.length)
  if (!labels.length) return [text]
  const esc = labels.map((l) => l.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'))
  return text.split(new RegExp(`(${esc.join('|')})`, 'g')).map((part, i) => (labels.includes(part) ? <span key={i} className={cls}>{part}</span> : part))
}

function Bold({ text, q }: { text: string; q: string }) {
  const i = q ? text.toLowerCase().indexOf(q.toLowerCase()) : -1
  if (i < 0) return <>{text}</>
  return <>{text.slice(0, i)}<mark>{text.slice(i, i + q.length)}</mark>{text.slice(i + q.length)}</>
}

function useDebounced<T>(v: T, ms: number) {
  const [d, setD] = useState(v)
  useEffect(() => { const t = setTimeout(() => setD(v), ms); return () => clearTimeout(t) }, [v, ms])
  return d
}

interface Props {
  workspace: string
  value: string
  onChange: (v: string) => void
  mentions: MentionRef[]
  onMentionsChange: (m: MentionRef[]) => void
  onSubmit: () => void
  id: string
  describedBy?: string
  placeholder: string
  disabled?: boolean
}

/** Chat input with «@» references: a suggestion list (keyboard and mouse) of real repos, files, endpoints, tables, infrastructure and state machines; picked ones show as pills in the text and travel with their exact id. */
export function MentionInput({ workspace, value, onChange, mentions, onMentionsChange, onSubmit, id, describedBy, placeholder, disabled }: Props) {
  const ta = useRef<HTMLTextAreaElement>(null)
  const back = useRef<HTMLDivElement>(null)
  const listId = useId()
  const [caret, setCaret] = useState(0)
  const [dismissed, setDismissed] = useState<number | null>(null)
  const [active, setActive] = useState(0)
  const trig = mentionTrigger(value, caret)
  const open = !!trig && dismissed !== trig.start && !disabled
  const q = useDebounced(trig?.query ?? '', 120)
  const res = useQuery({
    queryKey: ['mentions', workspace, q],
    queryFn: () => api<{ items: MentionItem[] }>(`/api/workspaces/${encodeURIComponent(workspace)}/mentions?q=${encodeURIComponent(q)}`),
    enabled: open, placeholderData: keepPreviousData, staleTime: 60_000,
  })
  const items = open ? res.data?.items ?? [] : []
  useEffect(() => setActive(0), [q])
  // Where the caret must go after an insertion: applied in the same commit
  // as the new value (a later frame would misplace fast typing).
  const pendingCaret = useRef<number | null>(null)
  useLayoutEffect(() => {
    const el = ta.current
    if (el && pendingCaret.current !== null) {
      const pos = pendingCaret.current
      pendingCaret.current = null
      el.focus()
      el.setSelectionRange(pos, pos)
      setCaret(pos)
    }
    if (back.current && el) back.current.scrollTop = el.scrollTop
  })

  const sync = () => setCaret(ta.current?.selectionStart ?? 0)
  const pick = (m: MentionItem) => {
    if (!trig) return
    const insert = `@${m.label} `
    const next = value.slice(0, trig.start) + insert + value.slice(caret)
    onChange(next)
    if (!mentions.some((x) => x.kind === m.kind && x.id === m.id)) onMentionsChange([...mentions, { kind: m.kind, id: m.id, label: m.label }])
    pendingCaret.current = trig.start + insert.length
  }
  const openPicker = () => {
    const el = ta.current
    if (!el) return
    const pos = el.selectionStart ?? value.length
    const pre = pos > 0 && !/\s/.test(value[pos - 1]!) ? ' @' : '@'
    const next = value.slice(0, pos) + pre + value.slice(pos)
    onChange(next)
    setDismissed(null)
    pendingCaret.current = pos + pre.length
  }
  const onKey = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    if (open && items.length) {
      if (e.key === 'ArrowDown') { e.preventDefault(); setActive((a) => (a + 1) % items.length); return }
      if (e.key === 'ArrowUp') { e.preventDefault(); setActive((a) => (a - 1 + items.length) % items.length); return }
      if ((e.key === 'Enter' || e.key === 'Tab') && !e.shiftKey && !e.nativeEvent.isComposing) { e.preventDefault(); pick(items[Math.min(active, items.length - 1)]!); return }
    }
    if (open && e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); setDismissed(trig!.start); return }
    if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) { e.preventDefault(); onSubmit() }
  }
  const optId = (i: number) => `${listId}-o${i}`
  const live = liveMentions(value, mentions)

  return (
    <div className="mention-wrap">
      {open && (
        <div className="mention-pop" role="presentation" onMouseDown={(e) => e.preventDefault()}>
          <div className="mention-pop-head">{trig!.query ? <>Referencias para <b>@{trig!.query}</b></> : 'Referenciar repos, archivos, endpoints, tablas…'}</div>
          <ul id={listId} role="listbox" aria-label="Referencias">
            {items.map((m, i) => (
              <li key={`${m.kind}:${m.id}`} id={optId(i)} role="option" aria-selected={i === active} className="mention-opt"
                onMouseEnter={() => setActive(i)} onClick={() => pick(m)}>
                <span className={`mention-ico k-${m.kind}`} aria-hidden="true"><Icon name={KIND_ICON[m.kind]} size={14} /></span>
                <span className="mention-main">
                  <span className="mention-label"><Bold text={m.label} q={trig!.query} /></span>
                  {(m.detail || m.repo) && <span className="mention-detail">{m.detail}{m.repo && m.kind !== 'repo' ? <> · {m.repo}</> : null}</span>}
                </span>
                <span className="mention-kind">{KIND_LABEL[m.kind]}</span>
              </li>
            ))}
            {!items.length && <li className="mention-empty" role="option" aria-selected={false} aria-disabled="true">{res.isFetching ? 'Buscando…' : res.isError ? 'No se pudieron cargar las referencias' : `Nada coincide con «${trig!.query}» en este workspace`}</li>}
          </ul>
          <div className="mention-pop-foot" aria-hidden="true"><kbd>↑</kbd><kbd>↓</kbd> elegir · <kbd>Enter</kbd> insertar · <kbd>Esc</kbd> cerrar</div>
        </div>
      )}
      <div className="mention-field">
        <div ref={back} className="mention-back" aria-hidden="true">{withMentions(value, live, 'mention-mark')}{'\n'}</div>
        <textarea
          ref={ta} id={id} rows={2} value={value} placeholder={placeholder} disabled={disabled}
          role="combobox" aria-autocomplete="list" aria-expanded={open} aria-controls={open ? listId : undefined}
          aria-activedescendant={open && items.length ? optId(Math.min(active, items.length - 1)) : undefined} aria-describedby={describedBy}
          onChange={(e) => { onChange(e.target.value); setCaret(e.target.selectionStart ?? 0) }}
          onSelect={sync} onClick={sync} onKeyUp={(e) => { if (!['ArrowUp', 'ArrowDown', 'Enter', 'Tab', 'Escape'].includes(e.key)) sync() }}
          onKeyDown={onKey} onBlur={() => setDismissed(trig?.start ?? null)} onFocus={() => setDismissed(null)}
          onScroll={() => { if (back.current && ta.current) back.current.scrollTop = ta.current.scrollTop }}
        />
      </div>
      <button type="button" className="mention-btn" aria-label="Agregar una referencia con @" title="Referenciar un repo, archivo, endpoint, tabla… (@)" disabled={disabled} onClick={openPicker}>@</button>
    </div>
  )
}

import { Fragment, type ReactNode } from 'react'
import type { Citation } from '../../api/types'
import { CodeRef } from '../FileViewer'

/** Inline tokens: `code`, **bold**, [node:kind:name], [repo/path:12] / [repo/path:10-20]. */
const INLINE_RE = /(`[^`\n]+`)|(\*\*[^*\n]+?\*\*)|\[node:([a-z]+:[A-Za-z0-9_.-]+)\]|\[([A-Za-z0-9_.-]+)\/([^\]\s:]+):(\d+)(?:-(\d+))?\]/g

export interface AnswerProps {
  text: string
  /** validated citations (done.citations); undefined while streaming */
  citations?: Citation[]
  onNode: (id: string) => void
}

/** Finds the validated citation matching a marker (the backend may expand shortened paths). */
export function findFileCitation(cites: Citation[] | undefined, repo: string, path: string, line: number): Citation | undefined {
  const p = path.replace(/^\.\//, '')
  return cites?.find((c) => c.repo === repo && !!c.path && (c.path === p || c.path.endsWith(`/${p}`) || c.path.endsWith(p)) && c.line_start === line)
}

export const nodeLabel = (id: string) => id.replace(/^[a-z]+:/, '')

function inline(text: string, props: AnswerProps, keyBase: string): ReactNode[] {
  const out: ReactNode[] = []
  let last = 0
  let k = 0
  for (const m of text.matchAll(INLINE_RE)) {
    const idx = m.index ?? 0
    if (idx > last) out.push(text.slice(last, idx))
    const key = `${keyBase}-${k++}`
    if (m[1]) out.push(<code key={key} className="agent-code">{m[1].slice(1, -1)}</code>)
    else if (m[2]) out.push(<b key={key}>{inline(m[2].slice(2, -2), props, key)}</b>)
    else if (m[3]) {
      const id = m[3]
      const ok = props.citations?.some((c) => c.node_id === id)
      out.push(ok || !props.citations
        ? <button key={key} type="button" className="agent-cite agent-cite-node" onClick={() => props.onNode(id)} title={`Resaltar ${id} en el mapa`}>{nodeLabel(id)}</button>
        : <span key={key} className="agent-cite agent-cite-bad" title="Cita no verificada en el análisis">{nodeLabel(id)}</span>)
    } else {
      const repo = m[4]
      const path = m[5]
      const line = Number(m[6])
      const end = m[7] ? Number(m[7]) : undefined
      const c = findFileCitation(props.citations, repo, path, line)
      const label = `${path.split('/').pop()}:${line}${end && end !== line ? `-${end}` : ''}`
      if (c) {
        out.push(<span key={key} className="agent-cite"><CodeRef repo={repo} path={c.path!} line={c.line_start} lineEnd={c.line_end ?? end} label={label} /></span>)
      } else if (!props.citations) {
        // still streaming: show it, validation comes with "done"
        out.push(<span key={key} className="agent-cite agent-cite-pending" title={`${repo}/${path}`}>{label}</span>)
      } else {
        out.push(<span key={key} className="agent-cite agent-cite-bad" title={`Cita no verificada: ${repo}/${path}:${line}`}>{label}</span>)
      }
    }
    last = idx + m[0].length
  }
  if (last < text.length) out.push(text.slice(last))
  return out
}

/** One line of cited text (inline code, bold and citations), no blocks. */
export function AnswerInline(props: AnswerProps) {
  return <>{inline(props.text, props, 'i')}</>
}

/** Light markdown: paragraphs, headings (as bold), bullet and numbered lists, inline code/bold/citations. */
export function AgentAnswer(props: AnswerProps) {
  const lines = props.text.replace(/\r/g, '').split('\n')
  const blocks: ReactNode[] = []
  let para: string[] = []
  let list: { ordered: boolean; items: string[] } | null = null
  const flushPara = () => {
    if (para.length) {
      const key = `p${blocks.length}`
      blocks.push(<p key={key}>{para.map((l, i) => <Fragment key={i}>{i > 0 && <br />}{inline(l, props, `${key}-${i}`)}</Fragment>)}</p>)
    }
    para = []
  }
  const flushList = () => {
    if (list) {
      const key = `l${blocks.length}`
      const items = list.items.map((it, i) => <li key={i}>{inline(it, props, `${key}-${i}`)}</li>)
      blocks.push(list.ordered ? <ol key={key}>{items}</ol> : <ul key={key}>{items}</ul>)
    }
    list = null
  }
  for (const raw of lines) {
    const line = raw.trimEnd()
    const bullet = /^\s*[-*•]\s+(.*)$/.exec(line)
    const num = /^\s*\d+[.)]\s+(.*)$/.exec(line)
    const head = /^#{1,6}\s+(.*)$/.exec(line)
    if (!line.trim()) { flushPara(); flushList(); continue }
    if (bullet || num) {
      flushPara()
      const ordered = !bullet
      if (list && list.ordered !== ordered) flushList()
      if (!list) list = { ordered, items: [] }
      list.items.push((bullet ?? num)![1])
      continue
    }
    if (head) {
      flushPara(); flushList()
      const key = `h${blocks.length}`
      blocks.push(<p key={key} className="agent-h"><b>{inline(head[1], props, key)}</b></p>)
      continue
    }
    if (list && /^\s{2,}\S/.test(raw)) { // continuation of a list item
      list.items[list.items.length - 1] += ` ${line.trim()}`
      continue
    }
    flushList()
    para.push(line)
  }
  flushPara(); flushList()
  return <div className="agent-answer">{blocks}</div>
}

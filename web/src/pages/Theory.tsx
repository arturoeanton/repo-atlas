import { useMemo, useState, type FormEvent } from 'react'
import { Link, useNavigate, useParams } from 'react-router-dom'
import { useQueryClient } from '@tanstack/react-query'
import { generateTheory, useAIStatus, useTheory, useWorkspace } from '../api/client'
import type { Decision, Evidence, Ref, TheoryAI, TheoryResponse, WorkspaceInfo } from '../api/types'
import { WorkspaceLayout } from '../components/WorkspaceLayout'
import { CodeRef } from '../components/FileViewer'
import { Icon } from '../components/Icon'
import { langColor, shortPath } from '../lib'
import { Chevron, Dot, Loading, Pill, RichText, Section, type PillTone } from './theory/ui'
import { QueryError } from '../components/Status'

const SEVERITY: Record<Decision['severity'], { label: string; tone: PillTone } | null> = {
  info: null,
  atencion: { label: 'Atención', tone: 'warn' },
  riesgo: { label: 'Riesgo', tone: 'danger' },
}

const KEY_FILES_SHOWN = 8

export default function TheoryPage() {
  const { workspace = 'acme' } = useParams()
  const ws = useWorkspace(workspace)
  const theory = useTheory(workspace, ws.data?.result_id)
  const name = ws.data?.name ?? workspace
  const repos = theory.data?.repos ?? ws.data?.repos?.length
  return (
    <WorkspaceLayout
      title="Teoría del sistema"
      subtitle={`Lo esencial para entender ${name} sin haber leído el código${repos !== undefined ? ` · ${repos} ${repos === 1 ? 'repositorio' : 'repositorios'}` : ''}`}
    >
      {(info) => <TheoryBody ws={info} />}
    </WorkspaceLayout>
  )
}

function TheoryBody({ ws }: { ws: WorkspaceInfo & { result_id: number } }) {
  const q = useTheory(ws.slug, ws.result_id)
  if (q.isPending) return <Loading label="Cargando la teoría del sistema…" />
  if (q.isError) return <QueryError error={q.error} onRetry={() => void q.refetch()} what="la teoría del sistema" />
  return <TheoryView ws={ws} data={q.data} />
}

const refKey = (repo: string, path: string) => `${repo}/${path}`

function TheoryView({ ws, data }: { ws: WorkspaceInfo & { result_id: number }; data: TheoryResponse }) {
  const { base, ai } = data
  const repoNames = useMemo(() => (ws.repos ?? []).map((r) => r.name), [ws.repos])
  const criticalName = (ai?.flow_names ?? []).find((f) => f.id === base.critical_flow_id)?.name || data.critical_flow_name
  return (
    <div className="ra-split">
      <div className="ra-main">
        <SentenceSection data={data} repoNames={repoNames} />
        <CriticalFlowSection ws={ws.slug} data={data} name={criticalName} />
        <ReadingPathSection data={data} />
        <KeyCodeSection data={data} />
        <DecisionsSection base={base.decisions} ai={ai} />
      </div>
      <TheoryAside ws={ws} data={data} />
    </div>
  )
}

function SentenceSection({ data, repoNames }: { data: TheoryResponse; repoNames: string[] }) {
  const { ai, base } = data
  const sentence = ai?.sentence || data.rule_sentence
  const label = ai?.sentence
    ? `generado del código y la documentación · ${ai.provider}`
    : 'generado por reglas a partir del código'
  const concepts = ai?.concepts.length
    ? ai.concepts.map((c) => ({ name: c.name, symbol: c.symbol, ref: c.ref as Ref | null, title: undefined as string | undefined }))
    : base.concepts.map((c) => ({ name: c.name, symbol: '', ref: { repo: c.evidence.repo, path: c.evidence.path, line: c.evidence.line } as Ref, title: c.kind }))
  return (
    <Section title="El sistema en una frase" aside={label}>
      {sentence
        ? (
          <p style={{ margin: 0, fontSize: 20, lineHeight: '30px', fontWeight: 500, letterSpacing: '-0.01em', maxWidth: 880 }}>
            <RichText text={sentence} terms={repoNames} codeStyle={{ fontSize: 18, whiteSpace: 'nowrap' }} />
          </p>
        )
        : <p className="muted" style={{ margin: 0 }}>Sin datos suficientes para resumir el sistema.</p>}
      <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
        <span className="ra-overline">Conceptos del dominio</span>
        {concepts.length === 0
          ? <span className="muted" style={{ fontSize: 13 }}>No se detectaron entidades ni servicios del dominio.</span>
          : (
            <ul style={{ listStyle: 'none', margin: 0, padding: 0, display: 'flex', flexWrap: 'wrap', gap: 8 }}>
              {concepts.map((c, i) => (
                <li key={`${c.name}-${i}`} title={c.title} style={{ display: 'inline-flex', alignItems: 'center', gap: 8, padding: '6px 10px', border: '1px solid var(--border)', borderRadius: 8, fontSize: 13 }}>
                  <b>{c.name}</b>
                  {c.ref
                    ? <span className="ra-path-muted"><CodeRef repo={c.ref.repo} path={c.ref.path} line={c.ref.line} label={c.symbol || c.ref.path.split('/').pop()} /></span>
                    : c.symbol && <code style={{ fontSize: 12, color: 'var(--text-2)', wordBreak: 'break-all' }}>{c.symbol}</code>}
                </li>
              ))}
            </ul>
          )}
      </div>
    </Section>
  )
}

function CriticalFlowSection({ ws, data, name }: { ws: string; data: TheoryResponse; name: string }) {
  const { base } = data
  const share = base.critical_share_pct
  const aside = name
    ? `${name}${share !== null && share !== undefined ? ` · ${share} % de los demás flujos pasan por aquí` : ''}`
    : undefined
  if (base.critical_chain.length === 0) {
    return (
      <Section title="Flujo más importante" aside={aside}>
        <p className="muted" style={{ margin: 0, fontSize: 14 }}>No se detectó ningún flujo de punta a punta en este análisis.</p>
      </Section>
    )
  }
  return (
    <Section title="Flujo más importante" aside={aside}>
      <ol aria-label="Participantes del flujo" style={{ listStyle: 'none', margin: 0, padding: 0, display: 'flex', flexWrap: 'wrap', alignItems: 'center', gap: 8 }}>
        {base.critical_chain.map((p, i) => {
          const infra = p.kind !== 'repo'
          return (
            <li key={p.id} style={{ display: 'inline-flex', alignItems: 'center', gap: 8 }}>
              {i > 0 && <Chevron />}
              <span
                title={p.subtitle}
                style={{
                  display: 'inline-flex', alignItems: 'center', gap: 8, height: 40, padding: '0 14px', borderRadius: 8, fontSize: 14, fontWeight: 600,
                  border: infra ? '1px dashed #B8C0CC' : '1px solid var(--border-strong)', background: infra ? '#F8F9FB' : 'var(--surface)',
                }}
              >
                <Dot color={infra ? '#98A2B3' : langColor(p.lang)} />{p.label}
              </span>
            </li>
          )
        })}
      </ol>
      <p style={{ margin: 0, fontSize: 14, lineHeight: '21px', color: 'var(--text-2)' }}>
        {share
          ? `Si entiendes este flujo entiendes buena parte del producto: el ${share} % de los demás flujos reutiliza alguna de sus piezas. `
          : 'Es el flujo que el análisis marcó como crítico por sus participantes y archivos clave. '}
        {base.critical_flow_id && <Link to={`/w/${ws}/sequence/${encodeURIComponent(base.critical_flow_id)}`}>Ver diagrama de secuencia</Link>}
      </p>
    </Section>
  )
}

function ReadingPathSection({ data }: { data: TheoryResponse }) {
  const { base, ai } = data
  const why = new Map((ai?.reading_path ?? []).map((r) => [refKey(r.repo, r.path), r.why]))
  const rows: { repo: string; path: string; text: string; minutes: number | null }[] = base.reading_path.map((r) => ({
    repo: r.repo, path: r.path, text: why.get(refKey(r.repo, r.path)) || r.role, minutes: r.minutes,
  }))
  const known = new Set(rows.map((r) => refKey(r.repo, r.path)))
  for (const r of ai?.reading_path ?? []) {
    if (!known.has(refKey(r.repo, r.path))) rows.push({ repo: r.repo, path: r.path, text: r.why, minutes: null })
  }
  const critical = new Set(base.key_files.filter((k) => k.in_critical).map((k) => refKey(k.repo, k.path)))
  const total = rows.reduce((s, r) => s + (r.minutes ?? 0), 0)
  const coversCritical = rows.length > 0 && rows.every((r) => critical.has(refKey(r.repo, r.path)))
  const aside = rows.length
    ? `${rows.length} ${rows.length === 1 ? 'archivo' : 'archivos'} · ${total} min${coversCritical ? ' · cubre el flujo principal' : ''}`
    : undefined
  return (
    <Section title="Ruta de lectura recomendada" aside={aside}>
      {rows.length === 0
        ? <p className="muted" style={{ margin: 0, fontSize: 14 }}>Sin datos suficientes para proponer una ruta de lectura.</p>
        : (
          <ol style={{ listStyle: 'none', margin: 0, padding: 0, display: 'flex', flexDirection: 'column' }}>
            {rows.map((r, i) => (
              <li key={refKey(r.repo, r.path)} style={{ display: 'flex', alignItems: 'flex-start', gap: 16, padding: '14px 0', borderTop: '1px solid var(--border)' }}>
                <span className="ra-num" aria-hidden="true" style={i < 3 ? { background: 'var(--accent-soft)', color: 'var(--accent)' } : { background: '#F1F3F6', color: 'var(--text-2)' }}>{i + 1}</span>
                <div style={{ flex: 1, minWidth: 0, display: 'flex', flexDirection: 'column', gap: 4 }}>
                  <span className="ra-path"><CodeRef repo={r.repo} path={r.path} label={shortPath(`${r.repo}/${r.path}`, 4)} /></span>
                  <span style={{ fontSize: 14, lineHeight: '20px', color: 'var(--text-2)' }}>{r.text}</span>
                </div>
                <span style={{ flex: 'none', fontSize: 13, color: 'var(--text-2)' }}>{r.minutes === null ? '—' : `${r.minutes} min`}</span>
              </li>
            ))}
          </ol>
        )}
    </Section>
  )
}

function KeyCodeSection({ data }: { data: TheoryResponse }) {
  const files = data.base.key_files
  const [all, setAll] = useState(false)
  const shown = all ? files : files.slice(0, KEY_FILES_SHOWN)
  // Highlight churn in the top quartile of the files that have git history.
  const churns = files.map((f) => f.churn_90d).filter((c): c is number => c !== null).sort((a, b) => a - b)
  const hot = churns.length >= 4 ? churns[Math.floor(churns.length * 0.75)]! : Infinity
  return (
    <Section title="Código clave" aside="ordenado por importancia: dependientes + cambios + flujo crítico">
      {files.length === 0
        ? <p className="muted" style={{ margin: 0, fontSize: 14 }}>Sin datos suficientes para ordenar archivos por importancia.</p>
        : (
          <>
            <div style={{ overflowX: 'auto', position: 'relative' }}>
              <table className="ra-t" style={{ minWidth: 900 }}>
                <thead>
                  <tr>
                    <th scope="col" style={{ width: '5%' }}>#</th>
                    <th scope="col" style={{ width: '38%' }}>Archivo</th>
                    <th scope="col" style={{ width: '27%' }}>Rol</th>
                    <th scope="col" className="r" style={{ width: '10%' }}>Dependientes</th>
                    <th scope="col" className="r" style={{ width: '10%' }}>Cambios 90 d</th>
                    <th scope="col" style={{ width: '10%' }}>Flujo crítico</th>
                  </tr>
                </thead>
                <tbody>
                  {shown.map((f, i) => (
                    <tr key={refKey(f.repo, f.path)}>
                      <td style={{ fontSize: 13, color: 'var(--text-2)' }}>{i + 1}</td>
                      <th scope="row" style={{ fontWeight: 400 }}>
                        <span className="ra-path-sm"><CodeRef repo={f.repo} path={f.path} label={shortPath(`${f.repo}/${f.path}`, 4)} /></span>
                      </th>
                      <td style={{ fontSize: 13 }}>{f.role || '—'}</td>
                      <td className="r" style={{ fontSize: 13 }}>{f.dependents}</td>
                      <td className={`r ${f.churn_90d === null ? 'na' : f.churn_90d >= hot ? 'bad' : ''}`} style={{ fontSize: 13 }} title={f.churn_90d === null ? 'Sin historial de git' : undefined}>
                        {f.churn_90d === null ? '—' : f.churn_90d}
                      </td>
                      <td>{f.in_critical ? <Pill tone="blue">Sí</Pill> : <span style={{ fontSize: 13, color: 'var(--text-2)' }}>No</span>}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
            {files.length > KEY_FILES_SHOWN && (
              <div>
                <button type="button" className="btn btn-sm" onClick={() => setAll(!all)} aria-expanded={all}>
                  {all ? 'Ver menos' : `Ver los ${files.length} archivos`}
                </button>
              </div>
            )}
            {churns.length === 0 && <p className="ra-note">Cambios 90 d: «—» porque el análisis no tuvo historial de git.</p>}
          </>
        )}
    </Section>
  )
}

function EvidenceList({ refs }: { refs: (Evidence | Ref)[] }) {
  if (refs.length === 0) return null
  return (
    <span style={{ fontSize: 12, color: 'var(--text-2)' }}>
      Evidencia:{' '}
      {refs.map((e, i) => (
        <span key={`${e.repo}/${e.path}:${e.line ?? ''}-${i}`} className="ra-path-muted">
          {i > 0 && ' · '}
          <CodeRef repo={e.repo} path={e.path} line={e.line} />
        </span>
      ))}
    </span>
  )
}

function DecisionsSection({ base, ai }: { base: Decision[]; ai: TheoryAI | null }) {
  const items: { title: string; detail: string; severity: Decision['severity']; evidence: (Evidence | Ref)[] }[] = ai?.decisions.length ? ai.decisions : base
  return (
    <Section title="Decisiones de diseño implícitas" aside="lo que el código asume y nadie escribió" style={{ paddingBottom: items.length ? 6 : undefined }}>
      {items.length === 0
        ? <p className="muted" style={{ margin: 0, fontSize: 14 }}>No se detectaron decisiones implícitas en el código analizado.</p>
        : (
          <div style={{ display: 'flex', flexDirection: 'column' }}>
            {items.map((d, i) => {
              const sev = SEVERITY[d.severity]
              return (
                <div key={`${d.title}-${i}`} style={{ display: 'flex', flexDirection: 'column', gap: 6, padding: '14px 0', borderTop: '1px solid var(--border)' }}>
                  <div style={{ display: 'flex', flexWrap: 'wrap', alignItems: 'center', gap: 8 }}>
                    <b style={{ fontSize: 15 }}>{d.title}</b>
                    {sev && <Pill tone={sev.tone}>{sev.label}</Pill>}
                  </div>
                  <span style={{ fontSize: 14, lineHeight: '21px', color: 'var(--text-2)' }}>{d.detail}</span>
                  <EvidenceList refs={d.evidence} />
                </div>
              )
            })}
          </div>
        )}
    </Section>
  )
}

function TheoryAside({ ws, data }: { ws: WorkspaceInfo & { result_id: number }; data: TheoryResponse }) {
  const nav = useNavigate()
  const [question, setQuestion] = useState('')
  const lastRepo = [...data.base.critical_chain].reverse().find((p) => p.kind === 'repo')?.label
  const ask = (e: FormEvent) => {
    e.preventDefault()
    const q = question.trim()
    if (q) nav(`/w/${ws.slug}/topology?ask=${encodeURIComponent(q)}`)
  }
  return (
    <aside className="ra-aside" aria-label="Ayuda para empezar">
      <div className="ra-overline" id="ask-title">Pregúntale al código</div>
      <form onSubmit={ask} style={{ display: 'flex', flexDirection: 'column', gap: 8 }} aria-labelledby="ask-title">
        <label htmlFor="ask" className="sr-only">Pregunta sobre el sistema</label>
        <textarea
          id="ask" className="ra-input" rows={3} value={question} onChange={(e) => setQuestion(e.target.value)}
          placeholder={lastRepo ? `Ej.: ¿qué pasa si ${lastRepo} está caído?` : 'Ej.: ¿por dónde entra una petición?'}
          onKeyDown={(e) => { if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) ask(e) }}
        />
        <button type="submit" className="btn btn-primary" disabled={!question.trim()}>Preguntar</button>
        <p className="ra-note">Abre el agente sobre el mapa de topología con tu pregunta.</p>
      </form>
      <div className="ra-divider" />
      <Onboarding ws={ws} data={data} />
      <div className="ra-divider" />
      <div className="ra-overline">A quién preguntar</div>
      {data.base.owners.length === 0
        ? <span className="muted" style={{ fontSize: 13 }}>No se encontraron CODEOWNERS en los repositorios.</span>
        : data.base.owners.map((o) => (
          <div key={o.team} style={{ display: 'flex', flexDirection: 'column', gap: 2 }}>
            <b style={{ fontSize: 14 }}>{o.team}</b>
            <span style={{ fontSize: 13, color: 'var(--text-2)' }}>{o.repos.join(', ')}</span>
          </div>
        ))}
    </aside>
  )
}

function Onboarding({ ws, data }: { ws: WorkspaceInfo & { result_id: number }; data: TheoryResponse }) {
  const status = useAIStatus()
  const qc = useQueryClient()
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState('')
  const enabled = !!status.data?.enabled
  const generate = async () => {
    setBusy(true)
    setErr('')
    try {
      const ai = await generateTheory(ws.slug)
      qc.setQueryData<TheoryResponse>(['ws', ws.slug, ws.result_id, 'theory'], (old) => (old ? { ...old, ai } : old))
      await qc.invalidateQueries({ queryKey: ['ws', ws.slug, ws.result_id, 'theory'] })
    } catch (e) {
      setErr((e as Error).message)
    } finally {
      setBusy(false)
    }
  }
  const faq = data.ai?.faq ?? []
  return (
    <>
      <div className="ra-overline">Preguntas de onboarding</div>
      {data.ai && faq.length > 0 && (
        <div style={{ display: 'flex', flexDirection: 'column', gap: 12 }}>
          {faq.map((f, i) => (
            <details key={`${f.question}-${i}`} open style={{ borderTop: '1px solid var(--border)', paddingTop: 12 }}>
              <summary style={{ fontSize: 14, fontWeight: 600, cursor: 'pointer', lineHeight: '20px' }}>{f.question}</summary>
              <p style={{ margin: '8px 0 0', fontSize: 13, lineHeight: '20px', color: 'var(--text-2)' }}><RichText text={f.answer} /></p>
              {(f.citations.length > 0 || !f.verified) && (
                <div style={{ display: 'flex', flexWrap: 'wrap', alignItems: 'center', gap: 8, marginTop: 6 }}>
                  {!f.verified && <Pill tone="warn" title="La IA no pudo comprobar las citas de esta respuesta">no verificado</Pill>}
                  {f.citations.map((c, j) => <CodeRef key={`${c.repo}/${c.path}:${c.line ?? ''}-${j}`} repo={c.repo} path={c.path} line={c.line} />)}
                </div>
              )}
            </details>
          ))}
        </div>
      )}
      {data.ai && faq.length === 0 && <span className="muted" style={{ fontSize: 13 }}>La IA no generó preguntas para este análisis.</span>}
      {data.ai && <p className="ra-note">Generado con {data.ai.provider}{data.ai.model ? ` · ${data.ai.model}` : ''}.</p>}
      {!data.ai && (
        <p style={{ margin: 0, fontSize: 13, lineHeight: '20px', color: 'var(--text-2)' }}>
          Las preguntas frecuentes se generan con IA a partir del código y la documentación, con citas al código.
        </p>
      )}
      {(!data.ai || enabled) && (
        <div style={{ display: 'flex', flexDirection: 'column', gap: 8 }}>
          <button type="button" className={data.ai ? 'btn btn-sm' : 'btn'} onClick={generate} disabled={!enabled || busy} aria-describedby="ai-gen-note">
            <Icon name="sparkle" />{busy ? 'Generando…' : data.ai ? 'Regenerar con IA' : 'Generar con IA'}
          </button>
          <p id="ai-gen-note" className="ra-note" role="status">
            {busy
              ? 'Leyendo el código y la documentación… puede tardar entre 1 y 3 minutos.'
              : !enabled && status.data ? status.data.message : ''}
          </p>
          {err && <div className="error-box" role="alert" style={{ fontSize: 13 }}>{err}</div>}
        </div>
      )}
    </>
  )
}

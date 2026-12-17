import { useState } from 'react'
import { setCoverage } from '../../api/client'
import type { DoraCard, MetricSource, MetricState, MetricsResponse, RepoHealth } from '../../api/types'
import { CodeRef } from '../../components/FileViewer'
import { dash, es1, kfmt } from '../../lib'
import { esNum, Pill, type PillTone, Section } from '../theory/ui'

type Delivery = MetricsResponse['delivery']
type Code = MetricsResponse['code']

const NO_DATA = 'sin datos suficientes'
const NO_LINK = 'sin conexión a GitHub'

const STATE: Record<MetricState, { label: string; tone: PillTone }> = {
  ok: { label: 'Disponible', tone: 'ok' },
  parcial: { label: 'Parcial', tone: 'warn' },
  sin_conexion: { label: 'Sin conexión', tone: 'neutral' },
  sin_datos: { label: 'Sin datos', tone: 'neutral' },
}

/** Where each group of metrics comes from, and whether this analysis had it. */
export function Sources({ sources }: { sources?: MetricSource[] }) {
  if (!sources?.length) return null
  return (
    <section aria-labelledby="src-title" style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
      <h2 id="src-title" className="ra-overline" style={{ margin: 0 }}>De dónde sale cada métrica</h2>
      <ul style={{ listStyle: 'none', margin: 0, padding: 0, display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(210px, 1fr))', gap: 12 }}>
        {sources.map((s) => (
          <li key={s.key} aria-label={s.label} style={{ flex: '1 1 240px', background: 'var(--surface)', border: '1px solid var(--border)', borderRadius: 'var(--radius-lg)', padding: '14px 16px', display: 'flex', flexDirection: 'column', gap: 6 }}>
            <div style={{ display: 'flex', justifyContent: 'space-between', gap: 8, alignItems: 'center' }}>
              <b style={{ fontSize: 14 }}>{s.label}</b>
              <Pill tone={STATE[s.state]?.tone ?? 'neutral'}>{STATE[s.state]?.label ?? s.state}</Pill>
            </div>
            <span style={{ fontSize: 12, lineHeight: '18px', color: 'var(--text)' }}>Alimenta: {s.feeds}.</span>
            <span style={{ fontSize: 12, lineHeight: '18px', color: 'var(--text-2)' }}>{s.detail}</span>
          </li>
        ))}
      </ul>
    </section>
  )
}

export function DoraCards({ delivery, errors }: { delivery: Delivery; errors?: Record<string, string> | null }) {
  const errs = Object.entries(errors ?? {})
  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
      <h2 className="ra-overline" style={{ margin: 0 }}>Entrega (DORA) · requiere la API de GitHub</h2>
      <ul style={{ listStyle: 'none', margin: 0, padding: 0, display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(210px, 1fr))', gap: 16 }}>
        {delivery.dora.map((c) => <Card key={c.key} card={c} reason={delivery.available ? undefined : delivery.reason} />)}
      </ul>
      {errs.length > 0 && (
        <p className="ra-note" role="note">
          No se pudieron leer datos de entrega de: {errs.map(([repo, e]) => `${repo} (${e})`).join(' · ')}
        </p>
      )}
    </div>
  )
}

function Card({ card, reason }: { card: DoraCard; reason?: string }) {
  const has = card.value !== null && card.value !== undefined
  const why = card.why ?? reason
  return (
    <li aria-label={card.label} style={{ flex: '1 1 240px', background: 'var(--surface)', border: '1px solid var(--border)', borderRadius: 'var(--radius-lg)', padding: '18px 20px', display: 'flex', flexDirection: 'column', gap: 6 }}>
      <div style={{ display: 'flex', justifyContent: 'space-between', gap: 8, alignItems: 'center' }}>
        <span style={{ fontSize: 13, color: 'var(--text-2)' }}>{card.label}</span>
        {has && card.level && <Pill tone="blue">{card.level}</Pill>}
      </div>
      {has
        ? <span style={{ fontSize: 30, lineHeight: '36px', fontWeight: 700, letterSpacing: '-0.02em' }}>{card.display}</span>
        : <span style={{ fontSize: 20, lineHeight: '36px', fontWeight: 600, color: 'var(--text-2)' }}>{card.state === 'sin_conexion' ? NO_LINK : NO_DATA}</span>}
      {has && card.delta && (
        <span style={{ fontSize: 13, fontWeight: 600, color: card.better === undefined ? 'var(--text-2)' : card.better ? '#067647' : '#B42318' }}>
          {card.delta} vs. periodo anterior
        </span>
      )}
      {has && !card.delta && <span style={{ fontSize: 13, color: 'var(--text-2)' }}>sin periodo anterior para comparar</span>}
      {has && card.note && <span style={{ fontSize: 12, color: 'var(--text-2)' }}>{card.note}</span>}
      {!has && why && <span style={{ fontSize: 13, lineHeight: '19px', color: 'var(--text-2)' }}>{why}</span>}
      {!has && <span style={{ fontSize: 12, lineHeight: '18px', color: 'var(--text-2)' }}>{card.needs ? `Se alimenta de: ${card.needs}` : `Requiere ${card.source}.`}</span>}
      {has && <span style={{ fontSize: 12, color: 'var(--text-2)' }}>Fuente: {card.source}</span>}
    </li>
  )
}

function barColor(rel: number) {
  if (rel >= 0.75) return 'var(--danger)'
  if (rel >= 0.3) return '#D97706'
  return 'var(--accent)'
}

export function Hotspots({ code, periodDays }: { code: Code; periodDays?: number }) {
  const days = code.hotspot_days ?? 90
  return (
    <section className="ra-section" style={{ flex: '999 1 560px', gap: 4 }} aria-labelledby="hs-title">
      <div className="ra-section-head" style={{ marginBottom: 8 }}>
        <h2 id="hs-title">Hotspots: cambios × complejidad</h2>
        <span>historial de git · últimos {days} días</span>
      </div>
      {code.git_available && periodDays !== undefined && periodDays !== days && (
        <p className="ra-note" role="note" style={{ paddingBottom: 8 }}>
          Este análisis guarda los cambios de los últimos {days} días; vuelve a analizar para contarlos sobre {periodDays} días.
        </p>
      )}
      {code.hotspots.length === 0
        ? (
          <div style={{ padding: '16px 0', borderTop: '1px solid var(--border)', display: 'flex', flexDirection: 'column', gap: 4 }}>
            <b style={{ fontSize: 14 }}>{NO_DATA}</b>
            <span style={{ fontSize: 13, lineHeight: '19px', color: 'var(--text-2)' }}>
              {code.git_available
                ? 'Ningún archivo con funciones cambió en este periodo en los repos elegidos.'
                : 'Los hotspots cruzan los cambios de cada archivo con su complejidad y necesitan el historial de git, que los repos elegidos no tienen (repos de demostración o carpetas sin git). No hace falta ninguna conexión externa: basta analizar un clon.'}
            </span>
          </div>
        )
        : (
          <ul style={{ listStyle: 'none', margin: 0, padding: 0 }}>
            {code.hotspots.map((h) => (
              <li key={`${h.repo}/${h.path}`} style={{ display: 'flex', flexDirection: 'column', gap: 6, padding: '10px 0', borderTop: '1px solid var(--border)' }}>
                <div style={{ display: 'flex', justifyContent: 'space-between', gap: 12, alignItems: 'baseline' }}>
                  <span>
                    <span className="ra-path"><CodeRef repo={h.repo} path={h.path} label={h.file || h.path.split('/').pop()} /></span>{' '}
                    <span style={{ fontSize: 12, color: 'var(--text-2)' }}>{h.repo}</span>
                  </span>
                  <span style={{ fontSize: 12, color: 'var(--text-2)', whiteSpace: 'nowrap' }}>{h.changes} {h.changes === 1 ? 'cambio' : 'cambios'} · complejidad {esNum(h.complexity)}</span>
                </div>
                <div aria-hidden="true" style={{ height: 8, borderRadius: 4, background: 'var(--surface-2)' }}>
                  <div style={{ width: `${Math.round(Math.max(0, Math.min(1, h.relative)) * 100)}%`, height: 8, borderRadius: 4, background: barColor(h.relative) }} />
                </div>
              </li>
            ))}
          </ul>
        )}
    </section>
  )
}

function PRRow({ label, sub, value, bad }: { label: string; sub?: string; value: string; bad?: boolean }) {
  return (
    <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'baseline', gap: 12, padding: '12px 0', borderTop: '1px solid var(--border)' }}>
      <div style={{ display: 'flex', flexDirection: 'column', gap: 2 }}>
        <span style={{ fontSize: 14 }}>{label}</span>
        {sub && <span style={{ fontSize: 12, color: 'var(--text-2)' }}>{sub}</span>}
      </div>
      <span style={{ fontSize: 20, fontWeight: 700, color: value === '—' ? 'var(--text-2)' : bad ? 'var(--danger)' : 'var(--text)', whiteSpace: 'nowrap' }}>{value}</span>
    </div>
  )
}

export function PRFlow({ delivery }: { delivery: Delivery }) {
  const p = delivery.prs
  const noPRs = p.state ? p.state === 'sin_conexion' : !delivery.available && p.samples === 0
  const why = p.state && p.state !== 'ok' ? p.why : noPRs ? delivery.reason ?? 'Sin pull requests en el periodo.' : undefined
  const staleSub = p.stale_top_repo && p.stale_top_count ? `${p.stale_top_count} en ${p.stale_top_repo}` : undefined
  return (
    <section className="ra-section" style={{ flex: '1 1 360px', gap: 4 }} aria-labelledby="pr-title">
      <div className="ra-section-head" style={{ marginBottom: 8 }}>
        <h2 id="pr-title">Flujo de pull requests</h2>
        <span>{p.samples > 0 ? `${p.samples} PRs · API de GitHub` : 'requiere la API de GitHub'}</span>
      </div>
      <PRRow label="Tiempo a primera revisión" sub="mediana" value={dash(p.first_review_hours, (v) => `${es1(v)} h`)} />
      <PRRow label="Tiempo de ciclo" sub="de primer commit a merge" value={dash(p.cycle_days, (v) => `${es1(v)} días`)} />
      <PRRow label="Tamaño medio de PR" sub="objetivo < 400" value={dash(p.avg_size, (v) => `${Math.round(v)} líneas`)} bad={(p.avg_size ?? 0) > 400} />
      <PRRow label="PRs abiertos hace más de 7 días" sub={staleSub} value={noPRs ? '—' : String(p.stale_open)} bad={p.stale_open > 0} />
      {why && <p className="ra-note" role="note" style={{ paddingTop: 8 }}>{why}</p>}
    </section>
  )
}

type Col = { key: keyof RepoHealth; label: string; width: string; fmt: (r: RepoHealth) => string | null; title?: string }

const pct = (v: number) => `${esNum(Math.round(v * 10) / 10)} %`

const COLS: Col[] = [
  { key: 'loc', label: 'LOC', width: '8%', fmt: (r) => kfmt(r.loc), title: 'Líneas no vacías de código propio, tests incluidos (sin vendor, minificados ni generado)' },
  { key: 'avg_complexity', label: 'Complejidad media', width: '11%', fmt: (r) => (r.avg_complexity === null ? null : es1(r.avg_complexity)) },
  { key: 'duplication_pct', label: 'Duplicación', width: '10%', fmt: (r) => (r.duplication_pct === null ? null : pct(r.duplication_pct)) },
  { key: 'coverage', label: 'Cobertura', width: '9%', fmt: (r) => (r.coverage === null ? null : pct(r.coverage)) },
  { key: 'outdated_deps', label: 'Deps. desactualizadas', width: '12%', fmt: (r) => (r.outdated_deps === null ? null : String(r.outdated_deps)) },
  { key: 'bus_factor', label: 'Bus factor', width: '9%', fmt: (r) => (r.bus_factor === null ? null : String(r.bus_factor)) },
]

export function RepoHealthTable({ code, workspace, canUpload, onChange }: { code: Code; workspace?: string; canUpload?: boolean; onChange?: () => void }) {
  const t = code.thresholds
  // A column no repo has a figure for (outdated dependencies are not looked up yet) is noise, not data.
  const cols = COLS.filter((c) => c.key !== 'outdated_deps' || code.repos.some((r) => r.outdated_deps !== null))
  return (
    <Section title="Salud del código por repositorio" aside="código y git · en rojo: fuera del umbral del equipo">
      {code.repos.length === 0
        ? <p className="muted" style={{ margin: 0, fontSize: 14 }}>Ningún repositorio coincide con el filtro.</p>
        : (
          // Focusable: keyboard users can scroll it when it overflows (narrow screens, agent open).
          <div style={{ overflowX: 'auto', position: 'relative' }} tabIndex={0} role="region" aria-label="Tabla de salud del código por repositorio">
            <table className="ra-t">
              <thead>
                <tr>
                  <th scope="col" style={{ width: '17%' }}>Repositorio</th>
                  <th scope="col" style={{ width: '11%' }}>Lenguaje</th>
                  {cols.map((c) => <th key={c.key} scope="col" className="r" style={{ width: c.width }} title={c.title}>{c.label}</th>)}
                  <th scope="col" className="r" style={{ width: '13%' }}>Acoplamiento (entra / sale)</th>
                </tr>
              </thead>
              <tbody>
                {code.repos.map((r) => (
                  <tr key={r.repo}>
                    <th scope="row" style={{ fontWeight: 600 }}>{r.repo}</th>
                    <td style={{ color: 'var(--text-2)' }}>{r.lang || '—'}</td>
                    {cols.map((c) => {
                      const v = c.fmt(r)
                      const flagged = r.flags.includes(c.key)
                      return (
                        <td key={c.key} className={`r ${v === null ? 'na' : flagged ? 'bad' : ''}`} title={cellTitle(c.key, r, flagged, v === null)}>
                          {v ?? '—'}{flagged && <span className="sr-only"> (fuera del umbral)</span>}
                        </td>
                      )
                    })}
                    <td className="r">{r.fan_in} / {r.fan_out}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      <p className="ra-note">
        LOC, complejidad, duplicación y acoplamiento se calculan del código. Bus factor = personas que concentran el 50 % de los commits de los últimos 90 días del historial de git
        {' '}(de todo el historial si no hubo commits en ese tiempo). Cobertura: informe cargado aquí, artefacto de GitHub Actions o informe dentro del repo; pasa el cursor por la cifra para ver de dónde sale.
        {' '}Umbrales: complejidad media &gt; {esNum(t.avg_complexity)}, duplicación &gt; {esNum(t.duplication_pct)} %, cobertura &lt; {esNum(t.coverage)} %, bus factor ≤ {esNum(t.bus_factor)}{t.bus_factor_min_commits ? ` (solo en repos con ${esNum(t.bus_factor_min_commits)} commits o más: con menos historial no dice nada)` : ''}.
      </p>
      {canUpload && workspace && code.repos.length > 0 && <CoverageUpload workspace={workspace} repos={code.repos} onChange={onChange} />}
    </Section>
  )
}

const NO_CELL: Partial<Record<keyof RepoHealth, string>> = {
  coverage: 'Sin informe de cobertura: ni cargado, ni como artefacto de GitHub Actions, ni dentro del repo',
  bus_factor: 'Sin historial de git en este repo',
  outdated_deps: 'Sin dato: el análisis no consultó versiones publicadas de las dependencias',
  avg_complexity: 'Sin funciones analizables',
  duplication_pct: 'Sin código analizable',
}

function cellTitle(key: keyof RepoHealth, r: RepoHealth, flagged: boolean, empty: boolean) {
  if (empty) return NO_CELL[key] ?? 'Sin datos'
  const src = key === 'coverage' && r.coverage_source ? `Fuente: ${r.coverage_source}` : ''
  return [flagged ? 'Fuera del umbral del equipo' : '', src].filter(Boolean).join(' · ') || undefined
}

const MAX_REPORT = 900 * 1024

/** The owner hands a coverage report (or the figure) for a repo; only the percentage is kept. */
function CoverageUpload({ workspace, repos, onChange }: { workspace: string; repos: RepoHealth[]; onChange?: () => void }) {
  const [repo, setRepo] = useState(repos[0].repo)
  const [pct, setPct] = useState('')
  const [busy, setBusy] = useState(false)
  const [msg, setMsg] = useState<{ ok: boolean; text: string } | null>(null)
  const current = repos.find((r) => r.repo === repo) ?? repos[0]
  const send = async (body: { name?: string; report?: string; pct?: number }, done: (v: number | null) => string) => {
    setBusy(true)
    setMsg(null)
    try {
      const out = await setCoverage(workspace, { repo: current.repo, ...body })
      setMsg({ ok: true, text: done(out.coverage) })
      setPct('')
      onChange?.()
    } catch (e) {
      setMsg({ ok: false, text: e instanceof Error ? e.message : 'No se pudo guardar.' })
    } finally {
      setBusy(false)
    }
  }
  const onFile = async (f?: File) => {
    if (!f) return
    if (f.size > MAX_REPORT) {
      setMsg({ ok: false, text: 'El informe pesa más de 900 KB. Carga el resumen (coverage-summary.json) o escribe el porcentaje.' })
      return
    }
    await send({ name: f.name, report: await f.text() }, (v) => `Cobertura de ${current.repo}: ${esNum(v ?? 0)} % (${f.name}).`)
  }
  const n = Number(pct.replace(',', '.'))
  const validPct = pct.trim() !== '' && Number.isFinite(n) && n >= 0 && n <= 100
  const uploaded = current.coverage_source?.startsWith('informe cargado')
  return (
    <form aria-label="Cargar cobertura" onSubmit={(e) => { e.preventDefault(); if (validPct) void send({ pct: n }, (v) => `Cobertura de ${current.repo}: ${esNum(v ?? 0)} %.`) }}
      style={{ display: 'flex', flexDirection: 'column', gap: 8, paddingTop: 12, borderTop: '1px solid var(--border)' }}>
      <b style={{ fontSize: 13 }}>Cargar cobertura de un repo</b>
      <span className="ra-note">
        Para repos cuyo informe no está en el repo ni en GitHub Actions. Formatos: lcov, Cobertura, JaCoCo, perfil de Go, resumen de Istanbul o JSON con «line_rate». Del informe solo se guarda el porcentaje.
      </span>
      <div style={{ display: 'flex', flexWrap: 'wrap', gap: 10, alignItems: 'center' }}>
        <label className="ra-select">Repo
          <select value={current.repo} onChange={(e) => { setRepo(e.target.value); setMsg(null) }}>
            {repos.map((r) => <option key={r.repo} value={r.repo}>{r.repo}</option>)}
          </select>
        </label>
        <label className="btn btn-sm" style={{ opacity: busy ? 0.55 : 1 }}>
          Elegir informe…
          <input type="file" className="sr-only" disabled={busy} aria-label="Informe de cobertura" onChange={(e) => { const f = e.target.files?.[0]; e.target.value = ''; void onFile(f) }} />
        </label>
        <label className="ra-select">o porcentaje
          <input value={pct} onChange={(e) => setPct(e.target.value)} inputMode="decimal" placeholder="83,5" aria-label="Porcentaje de cobertura"
            style={{ width: 64, border: 0, background: 'transparent', font: 'inherit', fontWeight: 600, color: 'var(--text)' }} />
        </label>
        <button type="submit" className="btn btn-sm" disabled={busy || !validPct}>Guardar</button>
        {uploaded && <button type="button" className="btn btn-sm" disabled={busy} onClick={() => void send({}, () => `Se quitó la cobertura cargada de ${current.repo}.`)}>Quitar la cargada</button>}
      </div>
      {msg && <span role={msg.ok ? 'status' : 'alert'} style={{ fontSize: 13, color: msg.ok ? '#067647' : '#B42318' }}>{msg.text}</span>}
    </form>
  )
}

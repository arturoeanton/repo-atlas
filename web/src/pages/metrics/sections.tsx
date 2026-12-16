import type { DoraCard, MetricsResponse, RepoHealth } from '../../api/types'
import { CodeRef } from '../../components/FileViewer'
import { dash, es1, kfmt } from '../../lib'
import { esNum, Pill, Section } from '../theory/ui'

type Delivery = MetricsResponse['delivery']
type Code = MetricsResponse['code']

const NO_DATA = 'sin datos suficientes'

export function DoraCards({ delivery, errors }: { delivery: Delivery; errors?: Record<string, string> | null }) {
  const errs = Object.entries(errors ?? {})
  return (
    <div style={{ display: 'flex', flexDirection: 'column', gap: 10 }}>
      <h2 className="ra-overline" style={{ margin: 0 }}>Entrega (DORA)</h2>
      <ul style={{ listStyle: 'none', margin: 0, padding: 0, display: 'flex', flexWrap: 'wrap', gap: 16 }}>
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
  return (
    <li aria-label={card.label} style={{ flex: '1 1 240px', background: 'var(--surface)', border: '1px solid var(--border)', borderRadius: 'var(--radius-lg)', padding: '18px 20px', display: 'flex', flexDirection: 'column', gap: 6 }}>
      <div style={{ display: 'flex', justifyContent: 'space-between', gap: 8, alignItems: 'center' }}>
        <span style={{ fontSize: 13, color: 'var(--text-2)' }}>{card.label}</span>
        {has && card.level && <Pill tone="blue">{card.level}</Pill>}
      </div>
      {has
        ? <span style={{ fontSize: 30, lineHeight: '36px', fontWeight: 700, letterSpacing: '-0.02em' }}>{card.display}</span>
        : <span style={{ fontSize: 20, lineHeight: '36px', fontWeight: 600, color: 'var(--text-2)' }}>{NO_DATA}</span>}
      {has && card.delta && (
        <span style={{ fontSize: 13, fontWeight: 600, color: card.better === undefined ? 'var(--text-2)' : card.better ? '#067647' : '#B42318' }}>
          {card.delta} vs. periodo anterior
        </span>
      )}
      {has && !card.delta && <span style={{ fontSize: 13, color: 'var(--text-2)' }}>sin periodo anterior para comparar</span>}
      {has && card.note && <span style={{ fontSize: 12, color: 'var(--text-2)' }}>{card.note}</span>}
      {!has && <span style={{ fontSize: 13, lineHeight: '19px', color: 'var(--text-2)' }}>{reason ? `${reason} Requiere ${card.source}.` : `Requiere ${card.source}.`}</span>}
      {has && <span style={{ fontSize: 12, color: 'var(--text-2)' }}>Fuente: {card.source}</span>}
    </li>
  )
}

function barColor(rel: number) {
  if (rel >= 0.75) return 'var(--danger)'
  if (rel >= 0.3) return '#D97706'
  return 'var(--accent)'
}

export function Hotspots({ code }: { code: Code }) {
  return (
    <section className="ra-section" style={{ flex: '999 1 560px', gap: 4 }} aria-labelledby="hs-title">
      <div className="ra-section-head" style={{ marginBottom: 8 }}>
        <h2 id="hs-title">Hotspots: cambios × complejidad</h2>
        <span>dónde el riesgo de bug es mayor</span>
      </div>
      {code.hotspots.length === 0
        ? (
          <div style={{ padding: '16px 0', borderTop: '1px solid var(--border)', display: 'flex', flexDirection: 'column', gap: 4 }}>
            <b style={{ fontSize: 14 }}>{NO_DATA}</b>
            <span style={{ fontSize: 13, lineHeight: '19px', color: 'var(--text-2)' }}>
              {code.git_available
                ? 'Ningún archivo combina cambios frecuentes y complejidad alta en este periodo.'
                : 'Los hotspots cruzan los cambios de cada archivo con su complejidad y necesitan el historial de git, que este análisis no tuvo.'}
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
  const noPRs = !delivery.available && p.samples === 0
  const staleSub = p.stale_top_repo && p.stale_top_count ? `${p.stale_top_count} en ${p.stale_top_repo}` : undefined
  return (
    <section className="ra-section" style={{ flex: '1 1 360px', gap: 4 }} aria-labelledby="pr-title">
      <div className="ra-section-head" style={{ marginBottom: 8 }}>
        <h2 id="pr-title">Flujo de pull requests</h2>
        {p.samples > 0 && <span>{p.samples} PRs</span>}
      </div>
      <PRRow label="Tiempo a primera revisión" sub="mediana" value={dash(p.first_review_hours, (v) => `${es1(v)} h`)} />
      <PRRow label="Tiempo de ciclo" sub="de primer commit a merge" value={dash(p.cycle_days, (v) => `${es1(v)} días`)} />
      <PRRow label="Tamaño medio de PR" sub="objetivo < 400" value={dash(p.avg_size, (v) => `${Math.round(v)} líneas`)} bad={(p.avg_size ?? 0) > 400} />
      <PRRow label="PRs abiertos hace más de 7 días" sub={staleSub} value={noPRs ? '—' : String(p.stale_open)} bad={p.stale_open > 0} />
      {noPRs && <p className="ra-note" style={{ paddingTop: 8 }}>{delivery.reason ?? 'Sin pull requests en el periodo.'}</p>}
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

export function RepoHealthTable({ code }: { code: Code }) {
  const t = code.thresholds
  return (
    <Section title="Salud del código por repositorio" aside="en rojo: fuera del umbral del equipo">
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
                  {COLS.map((c) => <th key={c.key} scope="col" className="r" style={{ width: c.width }} title={c.title}>{c.label}</th>)}
                  <th scope="col" className="r" style={{ width: '13%' }}>Acoplamiento (entra / sale)</th>
                </tr>
              </thead>
              <tbody>
                {code.repos.map((r) => (
                  <tr key={r.repo}>
                    <th scope="row" style={{ fontWeight: 600 }}>{r.repo}</th>
                    <td style={{ color: 'var(--text-2)' }}>{r.lang || '—'}</td>
                    {COLS.map((c) => {
                      const v = c.fmt(r)
                      const flagged = r.flags.includes(c.key)
                      return (
                        <td key={c.key} className={`r ${v === null ? 'na' : flagged ? 'bad' : ''}`} title={flagged ? 'Fuera del umbral del equipo' : v === null ? 'Sin datos' : undefined}>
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
        Fuentes: historial de git, GitHub Actions y Releases, pull requests y reportes de cobertura publicados por CI. Bus factor = personas que concentran el 50 % de los cambios.
        {' '}Umbrales: complejidad media &gt; {esNum(t.avg_complexity)}, duplicación &gt; {esNum(t.duplication_pct)} %, cobertura &lt; {esNum(t.coverage)} %, bus factor ≤ {esNum(t.bus_factor)}.
      </p>
    </Section>
  )
}

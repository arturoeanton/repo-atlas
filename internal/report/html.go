package report

import (
	"fmt"
	"strings"
)

// HTMLCSP forbids every external request: the report is self-contained
// (inline CSS and SVG only). The API also sends it as a header.
const HTMLCSP = "default-src 'none'; style-src 'unsafe-inline'; img-src data:; font-src data:"

// cssString quotes a value for a CSS string (margin-box content).
func cssString(s string) string {
	s = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", " ", "<", "", ">", "").Replace(s)
	return `"` + s + `"`
}

const logoSVG = `<svg width="22" height="22" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" aria-hidden="true"><circle cx="5" cy="6" r="2.5"/><circle cx="19" cy="6" r="2.5"/><circle cx="12" cy="18" r="2.5"/><path d="M7.5 6h9M6.3 8.2l4.4 7.6M17.7 8.2l-4.4 7.6"/></svg>`

// HTML renders the report as a self-contained, print-quality page (A4).
// The same page is printed to PDF by headless Chrome.
func HTML(r Report) string {
	var b strings.Builder
	m := r.Meta
	b.WriteString("<!DOCTYPE html>\n<html lang=\"es\"><head><meta charset=\"utf-8\">")
	fmt.Fprintf(&b, `<meta http-equiv="Content-Security-Policy" content="%s">`, HTMLCSP)
	b.WriteString(`<meta name="viewport" content="width=device-width, initial-scale=1">`)
	b.WriteString(`<meta name="generator" content="RepoAtlas">`)
	fmt.Fprintf(&b, "<title>Informe de análisis · %s · RepoAtlas</title>", esc(m.Name))
	b.WriteString("<style>")
	b.WriteString(reportCSS)
	// Running header and page numbers for «Imprimir → Guardar como PDF».
	fmt.Fprintf(&b, `@page{@top-left{content:%s}@top-right{content:%s}@bottom-left{content:"Análisis estático · sin ejecutar código"}@bottom-right{content:"Página " counter(page) " de " counter(pages)}}`, cssString("RepoAtlas · Informe de análisis · "+m.Name), cssString(FormatDate(m.GeneratedAt)))
	b.WriteString("</style></head><body><main class=\"doc\">")
	coverHTML(&b, r)
	tocHTML(&b, r)
	for i, s := range r.Sections {
		sectionHTML(&b, i, s)
	}
	b.WriteString(`<footer class="doc-end">Informe generado por RepoAtlas ` + esc(orDash(m.Version)) + ` · ` + esc(FormatDate(m.GeneratedAt)) + `. Análisis estático: no se ejecutó código de los repositorios.</footer>`)
	b.WriteString("</main></body></html>\n")
	return b.String()
}

func coverHTML(b *strings.Builder, r Report) {
	m := r.Meta
	b.WriteString(`<section class="cover">`)
	b.WriteString(`<div class="brand">` + logoSVG + `<span>RepoAtlas</span></div>`)
	b.WriteString(`<div class="cover-main"><p class="eyebrow">Informe de análisis</p>`)
	fmt.Fprintf(b, `<h1>%s</h1>`, esc(m.Name))
	repos := fmt.Sprintf("%d repositorios", len(m.Repos))
	if len(m.Repos) == 1 {
		repos = "1 repositorio"
	}
	fmt.Fprintf(b, `<p class="cover-sub">Arquitectura, flujos, datos, seguridad, calidad y métricas de %s, con evidencia <span class="mono">repo/ruta:línea</span> para cada dato.</p>`, repos)
	b.WriteString(`<dl class="cover-meta">`)
	for _, kv := range [][2]string{{"Workspace", m.Workspace}, {"Generado", FormatDate(m.GeneratedAt)}, {"Analizado", FormatDate(m.AnalyzedAt)}, {"Versión del analizador", orDash(m.Version)}} {
		fmt.Fprintf(b, `<div><dt>%s</dt><dd>%s</dd></div>`, kv[0], esc(kv[1]))
	}
	b.WriteString(`</dl></div>`)
	if len(m.Repos) > 0 {
		b.WriteString(`<table class="tbl cover-repos"><thead><tr><th>Repositorio</th><th>Tipo</th><th>Lenguajes</th><th>Commit</th></tr></thead><tbody>`)
		for _, x := range m.Repos {
			commit := `<span class="mono">` + esc(orDash(x.Commit)) + `</span>`
			if !x.Git {
				commit += ` <span class="badge b-muted">sin git</span>`
			}
			fmt.Fprintf(b, `<tr><td><strong>%s</strong>%s</td><td>%s</td><td>%s</td><td>%s</td></tr>`, esc(x.Name), fullName(x), esc(orDash(x.Kind)), esc(orDash(x.Languages)), commit)
		}
		b.WriteString(`</tbody></table>`)
	}
	b.WriteString(`<p class="cover-foot">Análisis estático, sin ejecutar código. Lo que no se pudo medir figura como «—» o «sin datos suficientes»; nada se estima ni se inventa.</p>`)
	b.WriteString(`</section>`)
}

func fullName(x RepoMeta) string {
	if x.FullName == "" || x.FullName == x.Name {
		return ""
	}
	return `<br><span class="muted small">` + esc(x.FullName) + `</span>`
}

func tocHTML(b *strings.Builder, r Report) {
	b.WriteString(`<nav class="toc"><h2>Contenido</h2><ol>`)
	for i, s := range r.Sections {
		state := ""
		if s.Empty != "" {
			state = ` <span class="badge b-muted">sin datos</span>`
		}
		fmt.Fprintf(b, `<li><a href="#%s"><span class="toc-num">%02d</span><span class="toc-text"><strong>%s</strong>%s<span class="toc-lead">%s</span></span></a></li>`, s.ID, i+1, esc(s.Title), state, esc(s.Lead))
	}
	b.WriteString(`</ol></nav>`)
}

func sectionHTML(b *strings.Builder, i int, s Section) {
	cls := "chapter"
	if s.Empty != "" {
		cls += " chapter-empty" // no page of its own: one line does not need it
	}
	fmt.Fprintf(b, `<section class="%s" id="%s"><header class="chapter-head"><span class="chapter-num">%02d</span><div><h2>%s</h2>`, cls, s.ID, i+1, esc(s.Title))
	if s.Lead != "" {
		fmt.Fprintf(b, `<p class="lead">%s</p>`, esc(s.Lead))
	}
	b.WriteString(`</div></header>`)
	if s.Empty != "" {
		fmt.Fprintf(b, `<p class="empty">%s</p></section>`, esc(s.Empty))
		return
	}
	for _, bl := range s.Blocks {
		blockHTML(b, bl)
	}
	b.WriteString(`</section>`)
}

func badge(kind, text string) string {
	cls := "b-muted"
	switch kind {
	case CellSev:
		switch text {
		case "alto", "riesgo", "secret", "credential", "financial":
			cls = "b-danger"
		case "medio", "atencion", "pii":
			cls = "b-warn"
		}
	case CellConf:
		switch text {
		case "alta":
			cls = "b-ok"
		case "media":
			cls = "b-warn"
		}
	case "tag":
		cls = "b-accent"
	}
	if text == Dash {
		return `<span class="muted">—</span>`
	}
	return `<span class="badge ` + cls + `">` + esc(text) + `</span>`
}

func cellHTML(c Cell) (string, string) {
	var s, cls string
	switch c.Kind {
	case CellCode:
		s = `<code>` + esc(c.Text) + `</code>`
	case CellCite:
		s = `<span class="cite">` + esc(c.Text) + `</span>`
	case CellSev, CellConf:
		s = badge(c.Kind, c.Text)
	case CellNum:
		s, cls = esc(c.Text), "num"
	case CellMuted:
		s = `<span class="muted">` + esc(c.Text) + `</span>`
	default:
		s = esc(c.Text)
	}
	if c.Tag != "" {
		s += " " + badge("tag", c.Tag)
	}
	return s, cls
}

func tableHTML(b *strings.Builder, t *Table) {
	cls := "tbl"
	if t.Compact {
		cls += " compact"
	}
	fmt.Fprintf(b, `<table class="%s"><thead><tr>`, cls)
	for _, h := range t.Head {
		fmt.Fprintf(b, `<th>%s</th>`, esc(h))
	}
	b.WriteString(`</tr></thead><tbody>`)
	for _, row := range t.Rows {
		b.WriteString(`<tr>`)
		for i := range t.Head {
			if i >= len(row) {
				b.WriteString(`<td></td>`)
				continue
			}
			s, c := cellHTML(row[i])
			if c != "" {
				fmt.Fprintf(b, `<td class="%s">%s</td>`, c, s)
			} else {
				fmt.Fprintf(b, `<td>%s</td>`, s)
			}
		}
		b.WriteString(`</tr>`)
	}
	b.WriteString(`</tbody></table>`)
	if t.Note != "" {
		fmt.Fprintf(b, `<p class="tbl-note">%s</p>`, esc(t.Note))
	}
}

func blockHTML(b *strings.Builder, bl Block) {
	switch bl.Kind {
	case KindHeading:
		lvl := max(3, min(bl.Level, 4))
		tag := ""
		if bl.Tag != "" {
			for _, t := range strings.Fields(bl.Tag) {
				if t == "crítico" {
					tag += ` <span class="badge b-danger">crítico</span>`
					continue
				}
				tag += " " + badge("tag", t)
			}
		}
		fmt.Fprintf(b, `<h%d>%s%s</h%d>`, lvl, esc(bl.Text), tag, lvl)
	case KindPara:
		cls := ""
		if bl.Tone == "muted" {
			cls = ` class="note"`
		}
		tag := ""
		if bl.Tag != "" {
			tag = badge("tag", bl.Tag) + " "
		}
		fmt.Fprintf(b, `<p%s>%s%s</p>`, cls, tag, esc(bl.Text))
	case KindCallout:
		tone := bl.Tone
		if tone == "" {
			tone = "info"
		}
		tag := ""
		if bl.Tag != "" {
			tag = `<span class="callout-tag">` + esc(bl.Tag) + `</span>`
		}
		fmt.Fprintf(b, `<div class="callout c-%s">%s<p>%s</p></div>`, tone, tag, esc(bl.Text))
	case KindStats:
		b.WriteString(`<div class="stats">`)
		for _, s := range bl.Stats {
			tone := ""
			if s.Tone != "" {
				tone = " t-" + s.Tone
			}
			fmt.Fprintf(b, `<div class="stat%s"><div class="stat-label">%s</div><div class="stat-value">%s</div>`, tone, esc(s.Label), esc(s.Value))
			if s.Hint != "" {
				fmt.Fprintf(b, `<div class="stat-hint">%s</div>`, esc(s.Hint))
			}
			b.WriteString(`</div>`)
		}
		b.WriteString(`</div>`)
	case KindTable:
		tableHTML(b, bl.Table)
	case KindDiagram:
		d := bl.Diagram
		if strings.TrimSpace(d.SVG) == "" {
			return
		}
		b.WriteString(`<figure class="figure diagram">`)
		b.WriteString(sanitizeSVG(d.SVG))
		if d.Title != "" || d.Note != "" {
			fmt.Fprintf(b, `<figcaption>%s`, esc(d.Title))
			if d.Note != "" {
				fmt.Fprintf(b, ` · <span class="muted">%s</span>`, esc(d.Note))
			}
			b.WriteString(`</figcaption>`)
		}
		b.WriteString(`</figure>`)
	case KindChart:
		c := bl.Chart
		fmt.Fprintf(b, `<figure class="figure chart"><figcaption class="chart-title">%s</figcaption>%s</figure>`, esc(c.Title), sanitizeSVG(c.SVG))
	case KindList:
		b.WriteString(`<ul class="items">`)
		for _, it := range bl.Items {
			b.WriteString(`<li>`)
			if it.Sev != "" {
				b.WriteString(badge(CellSev, it.Sev) + " ")
			}
			b.WriteString(esc(it.Text))
			if it.Tag != "" {
				b.WriteString(" " + badge(CellSev, it.Tag))
			}
			if it.Cite != "" && it.Cite != Dash {
				fmt.Fprintf(b, ` <span class="cite">%s</span>`, esc(it.Cite))
			}
			b.WriteString(`</li>`)
		}
		b.WriteString(`</ul>`)
	case KindFinding:
		f := bl.Finding
		fmt.Fprintf(b, `<article class="finding f-%s"><div class="finding-head">%s<h4>%s</h4></div>`, esc(f.Severity), badge(CellSev, f.Severity), esc(f.Title))
		b.WriteString(`<div class="finding-meta">`)
		for _, x := range f.Meta {
			fmt.Fprintf(b, `<span>%s</span>`, esc(x))
		}
		b.WriteString(`</div>`)
		fmt.Fprintf(b, `<p class="where"><span class="k">Dónde</span><span class="cite">%s</span>`, esc(f.Where))
		if f.Function != "" {
			fmt.Fprintf(b, ` <span class="muted">· %s</span>`, esc(f.Function))
		}
		if f.Entry != "" {
			fmt.Fprintf(b, ` <span class="muted">· entrada</span> <code>%s</code>`, esc(f.Entry))
		}
		b.WriteString(`</p>`)
		if f.Snippet != "" {
			fmt.Fprintf(b, `<pre>%s</pre>`, esc(f.Snippet))
		}
		if f.Description != "" {
			fmt.Fprintf(b, `<p>%s</p>`, esc(f.Description))
		}
		if f.Attack != "" {
			fmt.Fprintf(b, `<p><span class="k">Escenario de ataque</span>%s</p>`, esc(f.Attack))
		}
		if f.Fix != "" {
			fmt.Fprintf(b, `<p class="fix"><span class="k">Arreglo sugerido</span>%s</p>`, esc(f.Fix))
		}
		b.WriteString(`</article>`)
	}
}

// sanitizeSVG keeps only an inline <svg> (the renderers escape every text);
// anything that is not an SVG element is dropped, and script/foreignObject or
// external references are refused.
func sanitizeSVG(s string) string {
	t := strings.TrimSpace(s)
	low := strings.ToLower(t)
	if !strings.HasPrefix(low, "<svg") || strings.Contains(low, "<script") || strings.Contains(low, "<foreignobject") || strings.Contains(low, "href=\"http") || strings.Contains(low, "url(http") {
		return ""
	}
	return t
}

const reportCSS = `
:root{--bg:#F6F7F9;--surface:#FFFFFF;--surface-2:#EEF1F5;--border:#E3E6EB;--border-strong:#D5DAE1;--text:#0E1116;--text-2:#5B6472;--text-3:#8A93A2;--accent:#2F5BEA;--accent-soft:#EEF2FE;--ok:#1A7F4B;--ok-soft:#E7F5EE;--warn:#9A5B00;--warn-soft:#FFF4E0;--danger:#B42318;--danger-soft:#FDECEA;
--font:Inter,-apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,"Helvetica Neue",Arial,sans-serif;--mono:"JetBrains Mono",ui-monospace,SFMono-Regular,Menlo,Consolas,monospace}
*{box-sizing:border-box}
html{-webkit-print-color-adjust:exact;print-color-adjust:exact}
body{margin:0;background:var(--bg);color:var(--text);font-family:var(--font);font-size:9.5pt;line-height:1.5;font-feature-settings:"cv11","ss01","tnum"}
.doc{max-width:210mm;margin:24px auto;background:var(--surface);padding:18mm 16mm;border:1px solid var(--border);border-radius:12px;box-shadow:0 1px 2px rgba(14,17,22,.04),0 8px 32px rgba(14,17,22,.06)}
@page{size:A4;margin:18mm 15mm 18mm 15mm}
@page{@top-left{font-family:Inter,-apple-system,"Segoe UI",sans-serif;font-size:7pt;color:#8A93A2;vertical-align:bottom;padding-bottom:4mm}@top-right{font-family:Inter,-apple-system,"Segoe UI",sans-serif;font-size:7pt;color:#8A93A2;vertical-align:bottom;padding-bottom:4mm}@bottom-left{font-family:Inter,-apple-system,"Segoe UI",sans-serif;font-size:7pt;color:#8A93A2;vertical-align:top;padding-top:4mm}@bottom-right{font-family:Inter,-apple-system,"Segoe UI",sans-serif;font-size:7pt;color:#8A93A2;vertical-align:top;padding-top:4mm}}
@page :first{@top-left{content:none}@top-right{content:none}@bottom-left{content:none}@bottom-right{content:none}}
@media print{body{background:#fff}.doc{max-width:none;margin:0;padding:0;border:0;border-radius:0;box-shadow:none}}
h1,h2,h3,h4{color:var(--text);letter-spacing:-.01em;margin:0}
h3{font-size:11.5pt;font-weight:650;margin:20px 0 8px;break-after:avoid}
h4{font-size:10pt;font-weight:600;margin:16px 0 6px;break-after:avoid}
p{margin:6px 0 10px}
a{color:var(--accent);text-decoration:none}
code,.mono{font-family:var(--mono);font-size:.86em}
code{background:var(--surface-2);border-radius:4px;padding:1px 5px;color:#1F2937;word-break:break-word}
.cite{font-family:var(--mono);font-size:.84em;color:var(--text-2);word-break:break-all}
.muted{color:var(--text-3)}.small{font-size:.85em}
.note{color:var(--text-2);font-size:9pt;break-after:avoid}
.empty{margin:14px 0;padding:14px 16px;border:1px dashed var(--border-strong);border-radius:8px;color:var(--text-2);background:var(--bg)}
.cover{min-height:252mm;display:flex;flex-direction:column;gap:22px;break-after:page;position:relative}
.cover::before{content:"";position:absolute;left:0;right:0;top:0;height:5px;border-radius:3px;background:linear-gradient(90deg,var(--accent),#6E4BD8 55%,#00A3CC)}
.brand{display:flex;align-items:center;gap:10px;font-weight:700;font-size:13pt;margin-top:22px;color:var(--text)}
.brand svg{color:var(--accent)}
.cover-main{margin-top:44mm}
.eyebrow{text-transform:uppercase;letter-spacing:.14em;font-size:9pt;font-weight:600;color:var(--accent);margin:0 0 10px}
.cover h1{font-size:34pt;line-height:1.08;font-weight:700;letter-spacing:-.025em}
.cover-sub{font-size:12pt;color:var(--text-2);max-width:150mm;margin:14px 0 26px}
.cover-meta{display:grid;grid-template-columns:.8fr 1.3fr 1.3fr 1fr;gap:0;margin:0;border-top:1px solid var(--border);border-bottom:1px solid var(--border)}
.cover-meta div{padding:12px 14px 12px 0}
.cover-meta dt{font-size:8pt;text-transform:uppercase;letter-spacing:.08em;color:var(--text-3);font-weight:600}
.cover-meta dd{margin:4px 0 0;font-weight:600;font-size:9.5pt}
.cover-repos{margin-top:8px}
.cover-foot{margin-top:auto;font-size:9pt;color:var(--text-3);border-top:1px solid var(--border);padding-top:10px}
.toc{break-after:page}
.toc h2{font-size:20pt;margin:0 0 16px}
.toc ol{list-style:none;padding:0;margin:0}
.toc li{border-bottom:1px solid var(--border)}
.toc a{display:flex;gap:14px;padding:10px 2px;color:var(--text)}
.toc-num{font-family:var(--mono);color:var(--accent);font-weight:600;min-width:22px;padding-top:1px}
.toc-text{display:flex;flex-direction:column;gap:2px}
.toc-text strong{font-weight:600}
.toc-lead{font-size:9pt;color:var(--text-2)}
.chapter{break-before:page}
.chapter-empty{break-before:auto;margin-top:34px;break-inside:avoid}
.chapter-empty + .chapter-empty{margin-top:28px}
.chapter-head{display:flex;gap:14px;align-items:flex-start;padding-bottom:12px;margin-bottom:14px;border-bottom:2px solid var(--text)}
.chapter-num{font-family:var(--mono);font-size:11pt;font-weight:600;color:#fff;background:var(--text);border-radius:6px;padding:3px 8px;margin-top:4px}
.chapter-head h2{font-size:18pt;font-weight:700;letter-spacing:-.02em}
.lead{color:var(--text-2);margin:4px 0 0;font-size:10pt}
.stats{display:grid;grid-template-columns:repeat(auto-fit,minmax(36mm,1fr));gap:8px;margin:12px 0;break-inside:avoid}
.stat{border:1px solid var(--border);border-radius:10px;padding:10px 12px;background:var(--surface)}
.stat-label{font-size:8pt;text-transform:uppercase;letter-spacing:.06em;color:var(--text-3);font-weight:600}
.stat-value{font-size:15pt;font-weight:700;letter-spacing:-.02em;margin-top:2px}
.stat-hint{font-size:8.5pt;color:var(--text-2)}
.stat.t-ok .stat-value{color:var(--ok)}.stat.t-warn .stat-value{color:var(--warn)}.stat.t-danger .stat-value{color:var(--danger)}
.tbl{width:100%;border-collapse:collapse;margin:8px 0 4px;font-size:9pt}
.tbl.compact{font-size:8.3pt}
.tbl thead{display:table-header-group}
.tbl th{text-align:left;font-weight:600;font-size:7.6pt;text-transform:uppercase;letter-spacing:.06em;color:var(--text-2);background:var(--bg);border-bottom:1px solid var(--border-strong);padding:6px 8px}
.tbl td{padding:5px 8px;border-bottom:1px solid var(--border);vertical-align:top;overflow-wrap:break-word;hyphens:manual}
.tbl tr{break-inside:avoid}
.tbl td.num{text-align:right;font-variant-numeric:tabular-nums;white-space:nowrap}
.tbl-note{font-size:8.5pt;color:var(--text-3);margin:4px 0 12px}
.badge{display:inline-block;font-size:7.6pt;font-weight:600;line-height:1.5;padding:0 6px;border-radius:999px;white-space:nowrap;vertical-align:1px}
.b-danger{background:var(--danger-soft);color:var(--danger)}.b-warn{background:var(--warn-soft);color:var(--warn)}.b-ok{background:var(--ok-soft);color:var(--ok)}.b-muted{background:var(--surface-2);color:var(--text-2)}.b-accent{background:var(--accent-soft);color:var(--accent)}
.callout{border-radius:10px;padding:12px 14px;margin:12px 0;border:1px solid var(--border);break-inside:avoid}
.callout p{margin:0;font-size:10pt}
.c-info{background:var(--accent-soft);border-color:#D6E0FD}.c-ok{background:var(--ok-soft);border-color:#CDEBDB}.c-warn{background:var(--warn-soft);border-color:#F5DFB5}.c-danger{background:var(--danger-soft);border-color:#F6CFCB}
.callout-tag{display:inline-block;font-size:7.6pt;font-weight:700;text-transform:uppercase;letter-spacing:.08em;color:var(--accent);margin-bottom:4px}
.figure{margin:12px 0;border:1px solid var(--border);border-radius:10px;padding:8px;background:var(--bg);break-inside:avoid}
.figure svg{display:block;width:100%;height:auto;max-height:225mm}
.figure figcaption{font-size:8.5pt;color:var(--text-2);margin-top:6px}
.chart{background:var(--surface)}
.chart .chart-title{font-size:9pt;font-weight:600;color:var(--text);margin:2px 4px 6px}
.chart svg{max-height:120mm}
.items{margin:6px 0 12px;padding-left:18px}
.items li{margin:3px 0}
.items .cite{margin-left:4px}
.finding{border:1px solid var(--border);border-left:3px solid var(--text-3);border-radius:8px;padding:10px 12px;margin:10px 0;break-inside:avoid}
.finding.f-alto{border-left-color:var(--danger)}.finding.f-medio{border-left-color:#D9822B}
.finding-head{display:flex;gap:8px;align-items:baseline}
.finding h4{margin:0;font-size:10.5pt}
.finding-meta{display:flex;flex-wrap:wrap;gap:4px 10px;font-size:8.3pt;color:var(--text-2);margin:4px 0}
.finding-meta span:not(:last-child)::after{content:"·";margin-left:10px;color:var(--text-3)}
.finding p{margin:5px 0;font-size:9.5pt}
.finding .k{display:inline-block;font-size:7.6pt;text-transform:uppercase;letter-spacing:.06em;color:var(--text-3);font-weight:600;margin-right:8px}
.finding pre{font-family:var(--mono);font-size:8pt;background:#0E1116;color:#E6EDF3;border-radius:6px;padding:8px 10px;margin:6px 0;white-space:pre-wrap;word-break:break-all}
.fix{color:var(--text)}
.doc-end{margin-top:28px;padding-top:10px;border-top:1px solid var(--border);font-size:8.5pt;color:var(--text-3)}
`

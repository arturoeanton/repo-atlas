package report

import (
	"fmt"
	"html"
	"sort"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/inspect"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/metrics"
)

// Charts are plain, deterministic SVG (no JS) with the app's tokens
// (web/src/styles/tokens.css): text #0E1116, secondary #5B6472, grid #E3E6EB.
const (
	chartW    = 680
	labelW    = 190
	rowH      = 26
	barH      = 14
	chartFont = `Inter, -apple-system, "Segoe UI", system-ui, sans-serif`
	colText   = "#0E1116"
	colText2  = "#5B6472"
	colGrid   = "#E3E6EB"
	colAccent = "#2F5BEA"
)

var sevColor = map[string]string{model.SevHigh: "#B42318", model.SevMedium: "#D9822B", model.SevLow: "#8A93A2"}

var langColors = map[string]string{
	"Go": "#00A3CC", "TypeScript": "#C9930A", "JavaScript": "#E3B341", "C#": "#6E4BD8", "Java": "#D9822B",
	"Python": "#3572A5", "Protobuf": "#64748B", "SQL": "#1A7F4B", "Shell": "#5B6472", "Kotlin": "#A97BFF",
}

var fallbackColors = []string{"#2F5BEA", "#1A7F4B", "#B42318", "#9A5B00", "#0E7490", "#7C3AED", "#BE185D", "#4D7C0F"}

func langColor(name string, i int) string {
	if c, ok := langColors[name]; ok {
		return c
	}
	return fallbackColors[i%len(fallbackColors)]
}

func esc(s string) string { return html.EscapeString(s) }

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

func svgOpen(b *strings.Builder, w, h int, title string) {
	fmt.Fprintf(b, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d" font-family='%s' role="img" aria-label="%s">`, w, h, w, h, chartFont, esc(title))
}

// bar is one row of a horizontal bar chart.
type bar struct {
	Label string
	Value float64
	Text  string // value label; default: the integer value
	Color string
}

// hBars draws a horizontal bar chart scaled to the largest value.
func hBars(title string, bars []bar) string {
	H := 12 + len(bars)*rowH + 8
	maxV := 0.0
	for _, x := range bars {
		maxV = max(maxV, x.Value)
	}
	if maxV == 0 {
		maxV = 1
	}
	area := float64(chartW - labelW - 70)
	var b strings.Builder
	svgOpen(&b, chartW, H, title)
	for i, x := range bars {
		y := 12 + i*rowH
		w := int(area * x.Value / maxV)
		if x.Value > 0 && w < 2 {
			w = 2
		}
		col := x.Color
		if col == "" {
			col = colAccent
		}
		fmt.Fprintf(&b, `<text x="%d" y="%d" font-size="12" fill="%s" text-anchor="end">%s</text>`, labelW-10, y+barH-2, colText2, esc(clip(x.Label, 30)))
		fmt.Fprintf(&b, `<rect x="%d" y="%d" width="%d" height="%d" rx="3" fill="%s"/>`, labelW, y, w, barH, col)
		t := x.Text
		if t == "" {
			t = fmt.Sprintf("%.0f", x.Value)
		}
		fmt.Fprintf(&b, `<text x="%d" y="%d" font-size="12" font-weight="600" fill="%s">%s</text>`, labelW+w+8, y+barH-2, colText, esc(t))
	}
	b.WriteString(`</svg>`)
	return b.String()
}

// seg is one part of a stacked bar.
type seg struct {
	Label string
	Value float64
	Color string
}

type stackRow struct {
	Label string
	Segs  []seg
	Total string // text at the end of the bar
}

// stacked draws 100 %-width stacked bars (each row scaled to the largest
// row total) with a legend on top.
func stacked(title string, rows []stackRow, legend []seg, normalize bool) string {
	legendH := 28
	H := legendH + 8 + len(rows)*rowH + 8
	area := float64(chartW - labelW - 70)
	maxT := 0.0
	for _, r := range rows {
		t := 0.0
		for _, s := range r.Segs {
			t += s.Value
		}
		maxT = max(maxT, t)
	}
	if maxT == 0 {
		maxT = 1
	}
	var b strings.Builder
	svgOpen(&b, chartW, H, title)
	x := labelW
	for _, l := range legend {
		fmt.Fprintf(&b, `<rect x="%d" y="8" width="10" height="10" rx="2" fill="%s"/><text x="%d" y="17" font-size="11" fill="%s">%s</text>`, x, l.Color, x+14, colText2, esc(l.Label))
		x += 14 + 7*len([]rune(l.Label)) + 18
	}
	for i, r := range rows {
		y := legendH + 8 + i*rowH
		fmt.Fprintf(&b, `<text x="%d" y="%d" font-size="12" fill="%s" text-anchor="end">%s</text>`, labelW-10, y+barH-2, colText2, esc(clip(r.Label, 30)))
		total := 0.0
		for _, s := range r.Segs {
			total += s.Value
		}
		scale := area / maxT
		if normalize && total > 0 {
			scale = area / total
		}
		fmt.Fprintf(&b, `<rect x="%d" y="%d" width="%d" height="%d" rx="3" fill="%s"/>`, labelW, y, int(area), barH, "#EEF1F5")
		cx := float64(labelW)
		for _, s := range r.Segs {
			w := s.Value * scale
			if w <= 0 {
				continue
			}
			fmt.Fprintf(&b, `<rect x="%.1f" y="%d" width="%.1f" height="%d" fill="%s"><title>%s</title></rect>`, cx, y, w, barH, s.Color, esc(fmt.Sprintf("%s: %.0f", s.Label, s.Value)))
			cx += w
		}
		end := float64(labelW) + area
		if !normalize {
			end = cx
		}
		if r.Total != "" {
			fmt.Fprintf(&b, `<text x="%.0f" y="%d" font-size="12" font-weight="600" fill="%s">%s</text>`, end+8, y+barH-2, colText, esc(r.Total))
		}
	}
	b.WriteString(`</svg>`)
	return b.String()
}

// severityChart: security and quality findings by severity.
func severityChart(sec, qual inspect.Summary) *Chart {
	if sec.Total+qual.Total == 0 {
		return nil
	}
	legend := []seg{{"Alto", 0, sevColor[model.SevHigh]}, {"Medio", 0, sevColor[model.SevMedium]}, {"Bajo", 0, sevColor[model.SevLow]}}
	row := func(label string, s inspect.Summary) stackRow {
		return stackRow{Label: label, Total: fmt.Sprint(s.Total), Segs: []seg{
			{"Alto", float64(s.Alto), sevColor[model.SevHigh]}, {"Medio", float64(s.Medio), sevColor[model.SevMedium]}, {"Bajo", float64(s.Bajo), sevColor[model.SevLow]},
		}}
	}
	rows := []stackRow{row("Seguridad", sec), row("Calidad", qual)}
	t := &Table{Head: []string{"Vista", "Alto", "Medio", "Bajo", "Total"}, Rows: [][]Cell{
		{txt("Seguridad"), num(sec.Alto), num(sec.Medio), num(sec.Bajo), num(sec.Total)},
		{txt("Calidad"), num(qual.Alto), num(qual.Medio), num(qual.Bajo), num(qual.Total)},
	}}
	return &Chart{Title: "Hallazgos por severidad", SVG: stacked("Hallazgos por severidad", rows, legend, false), Data: t}
}

// endpointsChart: entries per repo, stacked by kind.
func endpointsChart(repos []model.RepoResult) *Chart {
	kinds := []struct{ id, label, color string }{
		{model.EntryHTTP, "HTTP", colAccent}, {model.EntryGRPC, "gRPC", "#6E4BD8"}, {model.EntryConsumer, "Consumidor", "#D9822B"}, {model.EntryCron, "Cron", "#1A7F4B"},
	}
	var rows []stackRow
	t := &Table{Head: []string{"Repo", "HTTP", "gRPC", "Consumidor", "Cron", "Total"}}
	for _, r := range repos {
		if len(r.Entries) == 0 {
			continue
		}
		c := map[string]int{}
		for _, e := range r.Entries {
			c[e.Kind]++
		}
		row := stackRow{Label: r.Repo.Name, Total: fmt.Sprint(len(r.Entries))}
		cells := []Cell{txt(r.Repo.Name)}
		for _, k := range kinds {
			row.Segs = append(row.Segs, seg{k.label, float64(c[k.id]), k.color})
			cells = append(cells, num(c[k.id]))
		}
		rows = append(rows, row)
		t.Rows = append(t.Rows, append(cells, num(len(r.Entries))))
	}
	if len(rows) == 0 {
		return nil
	}
	sum := func(r stackRow) (t float64) {
		for _, s := range r.Segs {
			t += s.Value
		}
		return t
	}
	sort.SliceStable(rows, func(i, j int) bool { return sum(rows[i]) > sum(rows[j]) })
	var legend []seg
	for _, k := range kinds {
		legend = append(legend, seg{k.label, 0, k.color})
	}
	return &Chart{Title: "Entradas por repositorio", SVG: stacked("Entradas por repositorio", rows, legend, false), Data: t}
}

// languagesChart: share of lines per language in each repo (100 % bars).
func languagesChart(repos []model.RepoResult) *Chart {
	var rows []stackRow
	colors := map[string]string{}
	var order []string
	t := &Table{Head: []string{"Repo", "Lenguajes (% de líneas)"}}
	for _, r := range repos {
		if len(r.Inventory.Languages) == 0 {
			continue
		}
		row := stackRow{Label: r.Repo.Name, Total: fmt.Sprintf("%d líneas", r.Inventory.TotalLines)}
		var parts []string
		for _, l := range r.Inventory.Languages {
			if _, ok := colors[l.Name]; !ok {
				colors[l.Name] = langColor(l.Name, len(order))
				order = append(order, l.Name)
			}
			row.Segs = append(row.Segs, seg{l.Name, l.Pct, colors[l.Name]})
			parts = append(parts, fmt.Sprintf("%s %.0f %%", l.Name, l.Pct))
		}
		rows = append(rows, row)
		t.Rows = append(t.Rows, []Cell{txt(r.Repo.Name), txt(strings.Join(parts, " · "))})
	}
	if len(rows) == 0 {
		return nil
	}
	var legend []seg
	for i, n := range order {
		if i == 8 {
			break
		}
		legend = append(legend, seg{n, 0, colors[n]})
	}
	return &Chart{Title: "Lenguajes por repositorio", SVG: stacked("Lenguajes por repositorio", rows, legend, true), Data: t}
}

// hotspotsChart: top files by churn × complexity.
func hotspotsChart(hs []metrics.Hotspot) *Chart {
	if len(hs) == 0 {
		return nil
	}
	var bars []bar
	t := &Table{Head: []string{"Archivo", "Cambios", "Complejidad", "Puntaje"}}
	for _, h := range hs {
		file := h.File
		if file == "" {
			file = h.Path
		}
		bars = append(bars, bar{Label: h.Repo + "/" + file, Value: h.Score, Text: fmt.Sprintf("%.1f · %d cambios · cc %d", h.Score, h.Changes, h.Complexity), Color: "#D9822B"})
		t.Rows = append(t.Rows, []Cell{{Text: h.Repo + "/" + h.Path, Kind: CellCite}, num(h.Changes), num(h.Complexity), {Text: fmt.Sprintf("%.1f", h.Score), Kind: CellNum}})
	}
	return &Chart{Title: "Hotspots: cambios × complejidad (top 10)", SVG: hBars("Hotspots", bars), Data: t}
}

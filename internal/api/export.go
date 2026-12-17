package api

import (
	"fmt"
	"github.com/arturoeanton/repo-atlas/internal/c4"
	"html"
	"sort"
	"strings"

	"github.com/gofiber/fiber/v3"

	"github.com/arturoeanton/repo-atlas/internal/ai"
	"github.com/arturoeanton/repo-atlas/internal/analysis/datamodel"
	"github.com/arturoeanton/repo-atlas/internal/analysis/flows"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/graph"
)

// Diagram is a neutral box-and-arrow description rendered as Mermaid or SVG.
type Diagram struct {
	Title string
	Nodes []DNode
	Edges []DEdge
	Seq   *flows.Flow // sequence diagrams
	ER    *datamodel.DataModel
}

// DNode is a box.
type DNode struct{ ID, Label, Sub, Color string }

// DEdge is an arrow.
type DEdge struct {
	From, To, Label string
	Dashed          bool
}

var langColor = map[string]string{"Go": "#00A3CC", "TypeScript": "#C9930A", "JavaScript": "#C9930A", "C#": "#6E4BD8", "Java": "#D9822B", "Python": "#3572A5", "Protobuf": "#64748B"}

// export renders a view: /api/export/:view?workspace=&id=&format=svg|mermaid.
// PNG is produced by the browser from this SVG (see docs/DECISIONS.md).
func (s *Server) export(c fiber.Ctx) error {
	u := user(c)
	view, format := c.Params("view"), c.Query("format", "svg")
	var d Diagram
	if view == "packages" {
		id := c.Query("id")
		var r model.RepoResult
		rid, err := s.visibleRepo(c.Context(), u, id)
		if err != nil {
			return err
		}
		rr, err := s.Store.LatestRepoResult(c.Context(), rid)
		if err != nil {
			return fail(fiber.StatusNotFound, "sin análisis")
		}
		if err := jsonUnmarshal(rr.Data, &r); err != nil {
			return err
		}
		if r.Monorepo == nil {
			return fail(fiber.StatusNotFound, "el repositorio no es un monorepo")
		}
		d = packagesDiagram(r)
	} else {
		ws, err := s.visibleWorkspace(c.Context(), u, c.Query("workspace"))
		if err != nil {
			return err
		}
		l, allowed, err := s.visibleResult(c.Context(), u, ws)
		if err != nil || l == nil {
			return fail(fiber.StatusConflict, "el workspace no tiene análisis")
		}
		if view == "security" || view == "quality" {
			if format != "md" && format != "markdown" {
				return fail(fiber.StatusBadRequest, "formato no soportado: usa format=md")
			}
			in := l.Result.Security
			if view == "quality" {
				in = l.Result.Quality
			}
			in = in.Filter(func(r string) bool { return allowed[r] })
			c.Set("Content-Type", "text/markdown; charset=utf-8")
			c.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-%s.md"`, view, slugify(ws.Slug)))
			return c.SendString(inspectionMarkdown(ws.Slug, in))
		}
		if view == "c4" {
			return c4Export(c, c4.Build(ws.Name, l.Result.Repos, l.Result.Topology, l.Result.Flows), ws.Slug, format)
		}
		switch view {
		case "topology":
			d = topologyDiagram(l.Result.Topology)
		case "sequence":
			f := findFlow(l.Result.Flows, c.Query("id"))
			if f == nil {
				return fail(fiber.StatusNotFound, "el flujo no existe")
			}
			d = Diagram{Title: f.Name, Seq: f}
		case "states":
			sm := findMachine(l.Result.Repos, c.Query("id"))
			if sm == nil {
				return fail(fiber.StatusNotFound, "la máquina no existe")
			}
			d = statesDiagram(*sm)
		case "data":
			dm := ai.MergedDataModel(c.Context(), s.Agent.Cache, &ai.Workspace{Result: l.Result}).Filter(func(r string) bool { return allowed[r] })
			d = Diagram{Title: "Modelo de datos", ER: &dm}
		default:
			return fail(fiber.StatusBadRequest, "vista no exportable: "+view)
		}
	}
	name := view
	if id := c.Query("id"); id != "" {
		name += "-" + slugify(id)
	}
	switch format {
	case "mermaid":
		c.Set("Content-Type", "text/plain; charset=utf-8")
		c.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.mmd"`, name))
		return c.SendString(Mermaid(d))
	case "svg":
		c.Set("Content-Type", "image/svg+xml")
		c.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.svg"`, name))
		return c.SendString(SVG(d))
	case "png":
		return fail(fiber.StatusBadRequest, "el PNG se genera en el navegador a partir del SVG: usa format=svg")
	}
	return fail(fiber.StatusBadRequest, "formato no soportado")
}

func findFlow(fl []flows.Flow, id string) *flows.Flow {
	for i := range fl {
		if fl[i].ID == id {
			return &fl[i]
		}
	}
	return nil
}

func findMachine(repos []model.RepoResult, id string) *model.StateMachine {
	for _, r := range repos {
		for i := range r.StateMachines {
			if r.StateMachines[i].ID == id {
				return &r.StateMachines[i]
			}
		}
	}
	return nil
}

func topologyDiagram(t graph.Topology) Diagram {
	d := Diagram{Title: "Topología"}
	for _, n := range t.Nodes {
		col := langColor[n.Lang]
		if n.Kind == "infra" {
			col = "#5B6472"
		}
		d.Nodes = append(d.Nodes, DNode{ID: n.ID, Label: n.Label, Sub: n.Subtitle, Color: col})
	}
	for _, e := range t.Edges {
		from, to := e.From, e.To
		if e.Kind == graph.EdgeDep {
			from, to = to, from // dependency arrows point from the library to its users
		}
		d.Edges = append(d.Edges, DEdge{From: from, To: to, Label: e.Label, Dashed: e.Kind != graph.EdgeSync})
	}
	return d
}

func statesDiagram(sm model.StateMachine) Diagram {
	d := Diagram{Title: sm.Name}
	for _, s := range sm.States {
		sub := ""
		if s.Initial {
			sub = "inicial"
		} else if s.Final {
			sub = "final"
		}
		d.Nodes = append(d.Nodes, DNode{ID: s.Name, Label: s.Name, Sub: sub, Color: "#2F5BEA"})
	}
	for _, t := range sm.Transitions {
		d.Edges = append(d.Edges, DEdge{From: t.From, To: t.To, Label: t.Trigger + "()", Dashed: !t.Dominant})
	}
	return d
}

func packagesDiagram(r model.RepoResult) Diagram {
	d := Diagram{Title: r.Repo.Name}
	for _, p := range r.Monorepo.Packages {
		d.Nodes = append(d.Nodes, DNode{ID: p.ID, Label: p.Name, Sub: p.Layer, Color: langColor[p.Lang]})
	}
	for _, e := range r.Monorepo.Edges {
		lbl := ""
		if e.Violation {
			lbl = "viola límite"
		}
		d.Edges = append(d.Edges, DEdge{From: e.From, To: e.To, Label: lbl, Dashed: e.Violation})
	}
	return d
}

func mid(id string) string {
	return "n_" + strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return '_'
	}, id)
}

func mq(s string) string { return strings.ReplaceAll(s, `"`, "'") }

// Mermaid renders a diagram as Mermaid source.
func Mermaid(d Diagram) string {
	var b strings.Builder
	if d.ER != nil {
		return erMermaid(*d.ER)
	}
	if d.Seq != nil {
		b.WriteString("sequenceDiagram\n")
		for _, p := range d.Seq.Participants {
			kw, label := "participant", mq(p.Label)
			if p.Kind == "actor" {
				kw = "actor"
			}
			if p.Kind == "component" && p.Layer != "" {
				label += " (" + mq(p.Layer) + ")"
			}
			fmt.Fprintf(&b, "    %s %s as %s\n", kw, mid(p.ID), label)
		}
		for _, s := range d.Seq.Steps {
			arrow := "->>"
			switch s.Kind {
			case flows.StepReturn:
				arrow = "-->>"
			case flows.StepError:
				arrow = "--x"
			case flows.StepEvent:
				arrow = "-)"
			}
			fmt.Fprintf(&b, "    %s%s%s: %d. %s\n", mid(s.From), arrow, mid(s.To), s.N, mq(s.Label))
		}
		return b.String()
	}
	if isStates(d) {
		b.WriteString("stateDiagram-v2\n")
		for _, n := range d.Nodes {
			if n.Sub == "inicial" {
				fmt.Fprintf(&b, "    [*] --> %s\n", n.ID)
			}
		}
		for _, e := range d.Edges {
			fmt.Fprintf(&b, "    %s --> %s: %s\n", e.From, e.To, mq(e.Label))
		}
		for _, n := range d.Nodes {
			if n.Sub == "final" {
				fmt.Fprintf(&b, "    %s --> [*]\n", n.ID)
			}
		}
		return b.String()
	}
	b.WriteString("flowchart LR\n")
	for _, n := range d.Nodes {
		label := mq(n.Label)
		if n.Sub != "" {
			label += "<br/><small>" + mq(n.Sub) + "</small>"
		}
		fmt.Fprintf(&b, "    %s[\"%s\"]\n", mid(n.ID), label)
	}
	for _, e := range d.Edges {
		arrow := "-->"
		if e.Dashed {
			arrow = "-.->"
		}
		if e.Label != "" {
			fmt.Fprintf(&b, "    %s %s|%s| %s\n", mid(e.From), arrow, mq(e.Label), mid(e.To))
		} else {
			fmt.Fprintf(&b, "    %s %s %s\n", mid(e.From), arrow, mid(e.To))
		}
	}
	return b.String()
}

func isStates(d Diagram) bool {
	for _, n := range d.Nodes {
		if n.Sub == "inicial" {
			return true
		}
	}
	return false
}

// SVG renders a diagram with a simple layered layout (longest path).
func SVG(d Diagram) string {
	if d.Seq != nil {
		return seqSVG(*d.Seq)
	}
	if d.ER != nil {
		return erSVG(d.Title, *d.ER)
	}
	layer := map[string]int{}
	for _, n := range d.Nodes {
		layer[n.ID] = 0
	}
	for i := 0; i < len(d.Nodes); i++ {
		changed := false
		for _, e := range d.Edges {
			if _, ok := layer[e.From]; !ok {
				continue
			}
			if layer[e.To] < layer[e.From]+1 && layer[e.From]+1 < len(d.Nodes) {
				layer[e.To] = layer[e.From] + 1
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	cols := map[int][]DNode{}
	maxL := 0
	for _, n := range d.Nodes {
		cols[layer[n.ID]] = append(cols[layer[n.ID]], n)
		maxL = max(maxL, layer[n.ID])
	}
	const w, h, gx, gy, pad = 180, 56, 130, 36, 32
	pos := map[string][2]int{}
	maxRows := 0
	for l := 0; l <= maxL; l++ {
		sort.SliceStable(cols[l], func(i, j int) bool { return cols[l][i].Label < cols[l][j].Label })
		for i, n := range cols[l] {
			pos[n.ID] = [2]int{pad + l*(w+gx), pad + 24 + i*(h+gy)}
		}
		maxRows = max(maxRows, len(cols[l]))
	}
	W := pad*2 + (maxL+1)*w + maxL*gx
	H := pad*2 + 24 + maxRows*(h+gy)
	var b strings.Builder
	header(&b, W, H, d.Title)
	// Edge labels avoid nodes and each other: try a few vertical offsets and
	// drop the label (the table next to the diagram still lists it) rather
	// than print it on top of something.
	var taken []box
	for _, p := range pos {
		taken = append(taken, box{p[0] - 2, p[1] - 2, p[0] + w + 2, p[1] + h + 2})
	}
	place := func(cx, cy int, text string) (int, bool) {
		hw := labelWidth(text)/2 + 4
		for _, dy := range []int{0, -14, 14, -28, 28, -42, 42} {
			bx := box{cx - hw, cy + dy - 11, cx + hw, cy + dy + 4}
			if !bx.overlapsAny(taken) {
				taken = append(taken, bx)
				return cy + dy, true
			}
		}
		return 0, false
	}
	for _, e := range d.Edges {
		p, q := pos[e.From], pos[e.To]
		x1, y1, x2, y2 := p[0]+w, p[1]+h/2, q[0], q[1]+h/2
		if q[0] <= p[0] { // back edge
			x1, x2 = p[0]+w/2, q[0]+w/2
			y1, y2 = p[1]+h, q[1]+h
		}
		dash := ""
		if e.Dashed {
			dash = ` stroke-dasharray="5 4"`
		}
		cx := (x1 + x2) / 2
		fmt.Fprintf(&b, `<path d="M%d %d C%d %d %d %d %d %d" fill="none" stroke="#8A93A2" stroke-width="1.4"%s marker-end="url(#a)"/>`, x1, y1, cx, y1, cx, y2, x2, y2, dash)
		if e.Label != "" {
			label := clip(e.Label, 30)
			if y, ok := place(cx, (y1+y2)/2-4, label); ok {
				fmt.Fprintf(&b, `<text x="%d" y="%d" font-size="11" fill="#5B6472" text-anchor="middle" stroke="#F6F7F9" stroke-width="4" paint-order="stroke">%s</text>`, cx, y, html.EscapeString(label))
			}
		}
	}
	for _, n := range d.Nodes {
		p := pos[n.ID]
		fmt.Fprintf(&b, `<rect x="%d" y="%d" width="%d" height="%d" rx="8" fill="#FFFFFF" stroke="#E3E6EB"/>`, p[0], p[1], w, h)
		if n.Color != "" {
			fmt.Fprintf(&b, `<rect x="%d" y="%d" width="4" height="%d" rx="2" fill="%s"/>`, p[0], p[1]+8, h-16, n.Color)
		}
		fmt.Fprintf(&b, `<text x="%d" y="%d" font-size="13" font-weight="600" fill="#0E1116">%s</text>`, p[0]+14, p[1]+23, html.EscapeString(n.Label))
		if n.Sub != "" {
			fmt.Fprintf(&b, `<text x="%d" y="%d" font-size="11" fill="#5B6472">%s</text>`, p[0]+14, p[1]+41, html.EscapeString(n.Sub))
		}
	}
	b.WriteString("</svg>")
	return b.String()
}

func header(b *strings.Builder, w, h int, title string) {
	fmt.Fprintf(b, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d" font-family="Inter, system-ui, sans-serif">`, w, h, w, h)
	b.WriteString(`<defs><marker id="a" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse"><path d="M0 0L10 5L0 10z" fill="#8A93A2"/></marker></defs>`)
	fmt.Fprintf(b, `<rect width="100%%" height="100%%" fill="#F6F7F9"/><text x="32" y="30" font-size="14" font-weight="600" fill="#0E1116">%s</text>`, html.EscapeString(title))
}

func seqSVG(f flows.Flow) string {
	const colW, top, rowH, pad = 170, 100, 44, 32
	W := pad*2 + len(f.Participants)*colW
	H := top + len(f.Steps)*rowH + 60
	x := map[string]int{}
	var b strings.Builder
	header(&b, W, H, f.Name+" · "+f.Trigger)
	for i, p := range f.Participants {
		cx := pad + i*colW + colW/2
		x[p.ID] = cx
		sub := p.Subtitle
		if sub == "" {
			sub = p.Lang
		}
		fmt.Fprintf(&b, `<rect x="%d" y="46" width="%d" height="40" rx="6" fill="#FFFFFF" stroke="#E3E6EB"/><text x="%d" y="63" font-size="12" font-weight="600" text-anchor="middle" fill="#0E1116">%s</text>`, cx-colW/2+10, colW-20, cx, html.EscapeString(clip(p.Label, 24)))
		if sub != "" {
			fmt.Fprintf(&b, `<text x="%d" y="78" font-size="10" text-anchor="middle" fill="#5B6472">%s</text>`, cx, html.EscapeString(clip(sub, 28)))
		}
		fmt.Fprintf(&b, `<line x1="%d" y1="86" x2="%d" y2="%d" stroke="#E3E6EB" stroke-dasharray="4 4"/>`, cx, cx, H-20)
	}
	for i, s := range f.Steps {
		y := top + i*rowH + 20
		x1, x2 := x[s.From], x[s.To]
		dash := ""
		if s.Kind != flows.StepCall {
			dash = ` stroke-dasharray="5 4"`
		}
		color := "#2F5BEA"
		switch s.Kind {
		case flows.StepEvent:
			color = "#D9822B"
		case flows.StepReturn:
			color = "#8A93A2"
		case flows.StepError:
			color = "#B42318"
		}
		if x1 == x2 { // call inside the same lifeline
			fmt.Fprintf(&b, `<path d="M%d %d h30 v12 h-28" fill="none" stroke="%s" stroke-width="1.5"%s marker-end="url(#a)"/>`, x1, y-6, color, dash)
			fmt.Fprintf(&b, `<text x="%d" y="%d" font-size="11" fill="#0E1116">%d. %s</text>`, x1+36, y+2, s.N, html.EscapeString(s.Label))
			continue
		}
		fmt.Fprintf(&b, `<line x1="%d" y1="%d" x2="%d" y2="%d" stroke="%s" stroke-width="1.5"%s marker-end="url(#a)"/>`, x1, y, x2, y, color, dash)
		fmt.Fprintf(&b, `<text x="%d" y="%d" font-size="11" text-anchor="middle" fill="#0E1116">%d. %s</text>`, (x1+x2)/2, y-6, s.N, html.EscapeString(s.Label))
	}
	b.WriteString("</svg>")
	return b.String()
}

// clip shortens a label for the fixed-width SVG boxes.
func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// box is an axis-aligned rectangle (x1,y1)-(x2,y2) used to keep SVG labels apart.
type box struct{ x1, y1, x2, y2 int }

func (a box) overlapsAny(bs []box) bool {
	for _, b := range bs {
		if a.x1 < b.x2 && b.x1 < a.x2 && a.y1 < b.y2 && b.y1 < a.y2 {
			return true
		}
	}
	return false
}

// labelWidth estimates the width of an 11px label (average glyph ≈ 6.2px).
func labelWidth(s string) int { return len([]rune(s)) * 62 / 10 }

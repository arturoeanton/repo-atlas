package api

import (
	"fmt"
	"html"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/datamodel"
)

// erWord keeps letters, digits, '_' and '-' (Mermaid entity and type names).
func erWord(s, fallback string) string {
	w := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' {
			return r
		}
		return '_'
	}, s)
	w = strings.Trim(w, "_")
	if w == "" {
		return fallback
	}
	if w[0] >= '0' && w[0] <= '9' {
		w = "t_" + w
	}
	return w
}

// erNames gives every table a unique Mermaid entity name (the table name,
// or name_kind when two databases share it).
func erNames(dm datamodel.DataModel) map[string]string {
	count := map[string]int{}
	for _, t := range dm.Tables {
		count[strings.ToLower(t.Name)]++
	}
	out := map[string]string{}
	for _, t := range dm.Tables {
		n := erWord(t.Name, "tabla")
		if count[strings.ToLower(t.Name)] > 1 {
			n += "_" + erWord(strings.SplitN(t.ID, ":", 2)[0], "db")
		}
		out[t.ID] = n
	}
	return out
}

// erArrow returns the crow's-foot notation from the "to" side to the
// "from" side of a relation (Mermaid writes LEFT ||--o{ RIGHT).
func erArrow(r datamodel.Relation) (left, right, arrow string) {
	line := "--"
	if r.Kind == datamodel.RelInferred {
		line = ".."
	}
	switch r.Cardinality {
	case "1:1":
		return r.To, r.From, "||" + line + "o|"
	case "1:N":
		return r.From, r.To, "||" + line + "o{"
	case "N:M":
		return r.From, r.To, "}o" + line + "o{"
	}
	return r.To, r.From, "||" + line + "o{" // N:1: one target, many rows here
}

func erMermaid(dm datamodel.DataModel) string {
	names := erNames(dm)
	var b strings.Builder
	b.WriteString("erDiagram\n")
	for _, t := range dm.Tables {
		if len(t.Columns) == 0 {
			fmt.Fprintf(&b, "    %s\n", names[t.ID])
			continue
		}
		fmt.Fprintf(&b, "    %s {\n", names[t.ID])
		for _, c := range t.Columns {
			var keys []string
			if c.PK {
				keys = append(keys, "PK")
			}
			if c.FK != nil {
				keys = append(keys, "FK")
			}
			if c.Unique && !c.PK {
				keys = append(keys, "UK")
			}
			line := fmt.Sprintf("        %s %s", erWord(c.Type, "sin_tipo"), erWord(c.Name, "columna"))
			if len(keys) > 0 {
				line += " " + strings.Join(keys, ", ")
			}
			if c.Sensitive != "" {
				line += fmt.Sprintf(` "%s"`, c.Sensitive)
			}
			b.WriteString(line + "\n")
		}
		b.WriteString("    }\n")
	}
	for _, r := range dm.Relations {
		l, rt, arrow := erArrow(r)
		if names[l] == "" || names[rt] == "" {
			continue
		}
		fmt.Fprintf(&b, "    %s %s %s : \"%s\"\n", names[l], arrow, names[rt], mq(r.FromColumn+" ("+r.Kind+")"))
	}
	return b.String()
}

var sensColor = map[string]string{"pii": "#D9822B", "financial": "#C2410C", "secret": "#C0392B", "credential": "#C0392B"}

// erSVG draws the tables as a grid of boxes with their columns and the
// relations as lines between boxes (dashed when inferred).
func erSVG(title string, dm datamodel.DataModel) string {
	const w, rowH, headH, gx, gy, pad, perRow = 260, 18, 40, 70, 50, 32, 4
	type box struct{ x, y, h int }
	boxes := map[string]box{}
	rowTop := pad + 24
	W, H := pad*2+w, rowTop+pad
	for i := 0; i < len(dm.Tables); i += perRow {
		maxH := 0
		for j := i; j < min(i+perRow, len(dm.Tables)); j++ {
			t := dm.Tables[j]
			h := headH + max(1, len(t.Columns))*rowH + 10
			boxes[t.ID] = box{x: pad + (j-i)*(w+gx), y: rowTop, h: h}
			maxH = max(maxH, h)
			W = max(W, pad*2+(j-i+1)*w+(j-i)*gx)
		}
		rowTop += maxH + gy
		H = rowTop + pad
	}
	var b strings.Builder
	header(&b, W, H, title)
	for _, r := range dm.Relations {
		p, ok1 := boxes[r.From]
		q, ok2 := boxes[r.To]
		if !ok1 || !ok2 {
			continue
		}
		x1, y1, x2, y2 := p.x+w/2, p.y+p.h/2, q.x+w/2, q.y+q.h/2
		switch {
		case q.x > p.x:
			x1, x2 = p.x+w, q.x
		case q.x < p.x:
			x1, x2 = p.x, q.x+w
		case q.y > p.y:
			y1, y2 = p.y+p.h, q.y
		default:
			y1, y2 = p.y, q.y+q.h
		}
		dash := ""
		if r.Kind == datamodel.RelInferred {
			dash = ` stroke-dasharray="5 4"`
		}
		fmt.Fprintf(&b, `<path d="M%d %d L%d %d" fill="none" stroke="#8A93A2" stroke-width="1.4"%s marker-end="url(#a)"/>`, x1, y1, x2, y2, dash)
		fmt.Fprintf(&b, `<text x="%d" y="%d" font-size="10" fill="#5B6472" text-anchor="middle">%s %s</text>`, (x1+x2)/2, (y1+y2)/2-4, html.EscapeString(r.FromColumn), r.Cardinality)
	}
	for _, t := range dm.Tables {
		p := boxes[t.ID]
		fmt.Fprintf(&b, `<rect x="%d" y="%d" width="%d" height="%d" rx="8" fill="#FFFFFF" stroke="#E3E6EB"/>`, p.x, p.y, w, p.h)
		fmt.Fprintf(&b, `<rect x="%d" y="%d" width="4" height="%d" rx="2" fill="#2F5BEA"/>`, p.x, p.y+8, headH-16)
		fmt.Fprintf(&b, `<text x="%d" y="%d" font-size="13" font-weight="600" fill="#0E1116">%s</text>`, p.x+14, p.y+18, html.EscapeString(t.Name))
		sub := strings.SplitN(t.ID, ":", 2)[0] + " · " + strings.Join(t.Sources, ", ")
		fmt.Fprintf(&b, `<text x="%d" y="%d" font-size="10" fill="#5B6472">%s</text>`, p.x+14, p.y+32, html.EscapeString(sub))
		fmt.Fprintf(&b, `<line x1="%d" y1="%d" x2="%d" y2="%d" stroke="#E3E6EB"/>`, p.x, p.y+headH, p.x+w, p.y+headH)
		for i, c := range t.Columns {
			y := p.y + headH + 14 + i*rowH
			var keys []string
			if c.PK {
				keys = append(keys, "PK")
			}
			if c.FK != nil {
				keys = append(keys, "FK")
			}
			if col := sensColor[c.Sensitive]; col != "" {
				fmt.Fprintf(&b, `<circle cx="%d" cy="%d" r="3.5" fill="%s"/>`, p.x+w-12, y-4, col)
			}
			weight := ""
			if c.PK {
				weight = ` font-weight="600"`
			}
			fmt.Fprintf(&b, `<text x="%d" y="%d" font-size="11" fill="#0E1116"%s>%s</text>`, p.x+14, y, weight, html.EscapeString(c.Name))
			fmt.Fprintf(&b, `<text x="%d" y="%d" font-size="10" fill="#5B6472" text-anchor="end">%s</text>`, p.x+w-22, y, html.EscapeString(strings.TrimSpace(clipStr(c.Type, 18)+" "+strings.Join(keys, " "))))
		}
	}
	b.WriteString("</svg>")
	return b.String()
}

func clipStr(s string, n int) string {
	if len([]rune(s)) > n {
		return string([]rune(s)[:n]) + "…"
	}
	return s
}

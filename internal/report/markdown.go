package report

import (
	"fmt"
	"strings"
	"time"
	"unicode"
)

var monthsES = []string{"enero", "febrero", "marzo", "abril", "mayo", "junio", "julio", "agosto", "septiembre", "octubre", "noviembre", "diciembre"}

// FormatDate writes a date in Spanish ("16 de diciembre de 2026, 14:05").
func FormatDate(t time.Time) string {
	if t.IsZero() {
		return Dash
	}
	return fmt.Sprintf("%d de %s de %d, %02d:%02d", t.Day(), monthsES[t.Month()-1], t.Year(), t.Hour(), t.Minute())
}

// sectionTitle is "N. Title" (the cover is not numbered).
func sectionTitle(i int, s Section) string { return fmt.Sprintf("%d. %s", i+1, s.Title) }

// ghAnchor reproduces GitHub's heading anchors: lowercase, letters, digits,
// spaces→'-', '-' and '_' kept, the rest dropped.
func ghAnchor(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '-' || r == '_':
			b.WriteRune(r)
		case r == ' ':
			b.WriteByte('-')
		}
	}
	return b.String()
}

// mdCell escapes a table cell (pipes and newlines break GFM tables).
func mdCell(s string) string {
	s = strings.ReplaceAll(s, "|", `\|`)
	s = strings.ReplaceAll(s, "\r", "")
	return strings.ReplaceAll(s, "\n", " ")
}

// mdText escapes inline HTML so code text cannot inject markup.
func mdText(s string) string {
	return strings.NewReplacer("<", "&lt;", ">", "&gt;").Replace(s)
}

func mdCode(s string) string {
	s = strings.ReplaceAll(s, "`", "'")
	return "`" + s + "`"
}

func mdFormat(c Cell) string {
	var s string
	switch c.Kind {
	case CellCode, CellCite:
		s = mdCode(c.Text)
	case CellSev:
		s = "**" + strings.ToUpper(c.Text) + "**"
		if c.Text == Dash {
			s = Dash
		}
	default:
		s = mdText(c.Text)
	}
	if c.Tag != "" {
		s += " · _" + c.Tag + "_"
	}
	return mdCell(s)
}

func mdTable(b *strings.Builder, t *Table) {
	if len(t.Head) == 0 {
		return
	}
	b.WriteString("| " + strings.Join(t.Head, " | ") + " |\n|")
	for range t.Head {
		b.WriteString("---|")
	}
	b.WriteString("\n")
	for _, row := range t.Rows {
		cells := make([]string, len(t.Head))
		for i := range t.Head {
			if i < len(row) {
				cells[i] = mdFormat(row[i])
			}
		}
		b.WriteString("| " + strings.Join(cells, " | ") + " |\n")
	}
	if t.Note != "" {
		fmt.Fprintf(b, "\n_%s_\n", t.Note)
	}
	b.WriteString("\n")
}

// Markdown renders the report as GitHub-flavored Markdown with Mermaid
// diagrams and citations as `repo/path:line`.
func Markdown(r Report) string {
	var b strings.Builder
	m := r.Meta
	fmt.Fprintf(&b, "# Informe de análisis · %s\n\n", mdText(m.Name))
	fmt.Fprintf(&b, "**Workspace:** `%s` · **Generado:** %s · **Analizado:** %s · **RepoAtlas** %s\n\n", m.Workspace, FormatDate(m.GeneratedAt), FormatDate(m.AnalyzedAt), orDash(m.Version))
	b.WriteString("> Análisis estático, sin ejecutar código. Cada dato cita su evidencia como `repo/ruta:línea`; lo que no se pudo medir figura como «—».\n\n")
	if len(m.Repos) > 0 {
		t := &Table{Head: []string{"Repositorio", "Tipo", "Lenguajes", "Commit"}}
		for _, x := range m.Repos {
			commit := code(x.Commit)
			if !x.Git {
				commit.Tag = "sin git"
			}
			t.Rows = append(t.Rows, []Cell{txt(orStr(x.FullName, x.Name)), txt(x.Kind), txt(x.Languages), commit})
		}
		mdTable(&b, t)
	}
	b.WriteString("## Índice\n\n")
	for i, s := range r.Sections {
		t := sectionTitle(i, s)
		fmt.Fprintf(&b, "%d. [%s](#%s)\n", i+1, s.Title, ghAnchor(t))
	}
	b.WriteString("\n")
	for i, s := range r.Sections {
		fmt.Fprintf(&b, "## %s\n\n", sectionTitle(i, s))
		if s.Lead != "" {
			fmt.Fprintf(&b, "_%s_\n\n", s.Lead)
		}
		if s.Empty != "" {
			fmt.Fprintf(&b, "%s\n\n", s.Empty)
			continue
		}
		for _, bl := range s.Blocks {
			mdBlock(&b, bl)
		}
	}
	b.WriteString("---\n\n_Informe generado por RepoAtlas. Análisis estático: no se ejecutó código de los repositorios._\n")
	return b.String()
}

func mdBlock(b *strings.Builder, bl Block) {
	switch bl.Kind {
	case KindHeading:
		level := max(3, min(bl.Level, 4))
		t := mdText(bl.Text)
		if bl.Tag != "" {
			t += " · _" + bl.Tag + "_"
		}
		fmt.Fprintf(b, "%s %s\n\n", strings.Repeat("#", level), t)
	case KindPara:
		t := mdText(bl.Text)
		if bl.Tone == "muted" {
			t = "_" + strings.TrimSpace(t) + "_"
		}
		if bl.Tag != "" {
			t = "**" + bl.Tag + ":** " + t
		}
		fmt.Fprintf(b, "%s\n\n", t)
	case KindCallout:
		prefix := ""
		if bl.Tag != "" {
			prefix = "**" + bl.Tag + ":** "
		}
		fmt.Fprintf(b, "> %s%s\n\n", prefix, mdText(bl.Text))
	case KindStats:
		t := &Table{Head: []string{"Indicador", "Valor", "Detalle"}}
		for _, s := range bl.Stats {
			t.Rows = append(t.Rows, []Cell{txt(s.Label), {Text: s.Value}, {Text: s.Hint}})
		}
		mdTable(b, t)
	case KindTable:
		mdTable(b, bl.Table)
	case KindDiagram:
		d := bl.Diagram
		if d.Title != "" {
			fmt.Fprintf(b, "**%s**\n\n", d.Title)
		}
		if strings.TrimSpace(d.Mermaid) != "" {
			fmt.Fprintf(b, "```mermaid\n%s\n```\n\n", strings.TrimRight(d.Mermaid, "\n"))
		}
		if d.Note != "" {
			fmt.Fprintf(b, "_%s_\n\n", d.Note)
		}
	case KindChart:
		if bl.Chart.Data != nil {
			fmt.Fprintf(b, "**%s**\n\n", bl.Chart.Title)
			mdTable(b, bl.Chart.Data)
		}
	case KindList:
		for _, it := range bl.Items {
			line := mdText(it.Text)
			if it.Sev != "" {
				line = "**" + strings.ToUpper(it.Sev) + "** · " + line
			}
			if it.Tag != "" {
				line += " · _" + it.Tag + "_"
			}
			if it.Cite != "" && it.Cite != Dash {
				line += " — " + mdCode(it.Cite)
			}
			fmt.Fprintf(b, "- %s\n", line)
		}
		b.WriteString("\n")
	case KindFinding:
		f := bl.Finding
		fmt.Fprintf(b, "#### [%s] %s\n\n", strings.ToUpper(f.Severity), mdText(f.Title))
		fmt.Fprintf(b, "- **Regla:** %s\n", mdText(strings.Join(f.Meta, " · ")))
		where := "- **Dónde:** " + mdCode(f.Where)
		if f.Function != "" {
			where += " (" + mdText(f.Function) + ")"
		}
		if f.Entry != "" {
			where += " · entrada " + mdCode(f.Entry)
		}
		b.WriteString(where + "\n")
		if f.Snippet != "" {
			fmt.Fprintf(b, "\n```\n%s\n```\n", strings.ReplaceAll(f.Snippet, "```", "'''"))
		}
		if f.Description != "" {
			fmt.Fprintf(b, "\n%s\n", mdText(f.Description))
		}
		if f.Attack != "" {
			fmt.Fprintf(b, "\n**Escenario de ataque:** %s\n", mdText(f.Attack))
		}
		if f.Fix != "" {
			fmt.Fprintf(b, "\n**Arreglo sugerido:** %s\n", mdText(f.Fix))
		}
		b.WriteString("\n")
	}
}

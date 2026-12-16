package report

import (
	"fmt"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/people"
)

const maxPeopleAreas = 12

// ---------- Personas y contexto ----------

// peopleSection: who to ask about each area, from the git history. Framed
// as context, never as blame; names and logins only (no emails).
func peopleSection(in Input) Section {
	const id, title, lead = "personas", "Personas y contexto", "A quién preguntar por cada área del código, según quién escribió las líneas actuales y quién las cambió hace poco. Es una guía para pedir contexto, no una auditoría."
	var repos []people.Repo
	for _, r := range in.People.Repos {
		if r.Available {
			repos = append(repos, r)
		}
	}
	if len(repos) == 0 {
		why := "Sin datos suficientes: no hay historial git disponible en este análisis."
		if len(in.People.Repos) == 0 {
			why = "Sin datos suficientes: este análisis es anterior a la vista Personas (reanaliza el workspace para incluirla)."
		}
		return empty(id, title, lead, why)
	}
	s := Section{ID: id, Title: title, Lead: lead}
	for _, r := range repos {
		s.Blocks = append(s.Blocks, heading(3, r.Repo, ""))
		w := r.Window
		basis := fmt.Sprintf("Basado en los últimos %d commits desde %s", w.Commits, w.Since)
		if !w.Shallow && w.Commits < w.Limit {
			basis = fmt.Sprintf("Basado en todo el historial (%d commits, desde %s)", w.Commits, w.Since)
		}
		s.Blocks = append(s.Blocks, note(basis+"."))
		name := func(id string) string {
			p := r.Person(id)
			if p == nil {
				return "—"
			}
			if p.Login != "" {
				return p.Name + " (@" + p.Login + ")"
			}
			return p.Name
		}
		tb := &Table{Head: []string{"Área", "Conoce bien", "Dueños declarados", "Último contexto"}, Compact: true}
		n := 0
		for _, a := range r.Areas {
			if strings.Count(a.Path, "/") > 1 || len(a.Experts) == 0 {
				continue
			}
			if n++; n > maxPeopleAreas {
				break
			}
			var who []string
			for _, e := range a.Experts {
				who = append(who, fmt.Sprintf("%s %d %%", name(e.ID), int(e.Share*100+0.5)))
			}
			last := Dash
			if len(a.Recent) > 0 {
				last = fmt.Sprintf("%s · %s", a.Recent[0].Date, a.Recent[0].Subject)
			}
			owners := strings.Join(a.DeclaredOwners, ", ")
			tb.Rows = append(tb.Rows, []Cell{code(a.Path + "/"), txt(strings.Join(who, "; ")), txt(orDash(owners)), txt(last)})
		}
		if len(tb.Rows) > 0 {
			s.Blocks = append(s.Blocks, table(tb))
		}
		if len(r.Notes) > 0 {
			nt := &Table{Head: []string{"Nota", "Dónde", "Para conversar con"}, Compact: true}
			for i, x := range r.Notes {
				if i >= 15 {
					break
				}
				with := "anterior al historial analizado"
				if x.Author != "" {
					with = name(x.Author)
				}
				nt.Rows = append(nt.Rows, []Cell{txt(strings.ToUpper(x.Kind) + ": " + x.Text), citeCell(model.Evidence{Repo: x.Repo, Path: x.Path, Line: x.Line}), txt(with)})
			}
			s.Blocks = append(s.Blocks, heading(4, "Notas en el código", ""), table(nt))
			if len(r.Notes) > 15 {
				s.Blocks = append(s.Blocks, note(capNote(15, len(r.Notes), "notas")))
			}
		}
	}
	return s
}

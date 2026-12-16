package ai

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/people"
)

// whoKnowsTool is the read-only «Personas» tool: who knows a file, area or
// entity (endpoint, function, table), with evidence. Framed as "whom to
// ask", never as blame.
var whoKnowsTool = ToolDef{Name: "who_knows", Description: "¿A quién le pregunto? Personas que conocen un archivo, un área (directorio) o una entidad (endpoint como «POST /invoices», función o tabla): % de conocimiento (líneas actuales y cambios recientes), última vez que lo tocaron, dueños declarados (CODEOWNERS) y quién trajo la línea que lo declara, con el asunto del commit. Para preguntar y dar contexto, no para auditar",
	Parameters: obj(map[string]any{"target": str("ruta (repo/ruta, ruta o ruta:línea), directorio o nombre de endpoint/función/tabla"), "repo": str("nombre del repo (opcional)")}, "target")}

func init() { ToolDefs = append(ToolDefs, whoKnowsTool) }

func (t *Tools) peopleRepos() []*people.Repo {
	var out []*people.Repo
	for i := range t.W.Result.People.Repos {
		r := &t.W.Result.People.Repos[i]
		if t.W.Allowed == nil || t.W.Allowed[r.Repo] {
			out = append(out, r)
		}
	}
	return out
}

func personName(r *people.Repo, id string) string {
	p := r.Person(id)
	if p == nil {
		return "alguien"
	}
	if p.Login != "" {
		return fmt.Sprintf("%s (@%s)", p.Name, p.Login)
	}
	return p.Name
}

func expertLines(r *people.Repo, xs []people.Expert) string {
	if len(xs) == 0 {
		return "sin personas con actividad en el historial analizado"
	}
	var parts []string
	for _, e := range xs {
		s := fmt.Sprintf("%s %d %%", personName(r, e.ID), int(e.Share*100+0.5))
		if e.LastTouch != "" {
			s += " (último cambio " + e.LastTouch + ")"
		}
		parts = append(parts, s)
	}
	return strings.Join(parts, "; ")
}

type peopleTarget struct {
	repo, path string
	line       int
	what       string
}

// resolveTarget turns a path, area or entity name into file locations.
func (t *Tools) resolveTarget(target, repo string) []peopleTarget {
	target = strings.TrimSpace(strings.Trim(target, "[]`"))
	var out []peopleTarget
	for _, r := range t.peopleRepos() {
		if repo != "" && r.Repo != repo {
			continue
		}
		p := strings.TrimPrefix(target, r.Repo+"/")
		line := 0
		if i := strings.LastIndex(p, ":"); i > 0 {
			if n, err := strconv.Atoi(p[i+1:]); err == nil {
				p, line = p[:i], n
			}
		}
		p = strings.Trim(p, "/")
		if _, ok := t.W.Result.Sources[r.Repo][p]; ok || r.File(p) != nil {
			out = append(out, peopleTarget{r.Repo, p, line, "archivo"})
		} else if r.Area(p) != nil {
			out = append(out, peopleTarget{r.Repo, p, 0, "área"})
		}
	}
	if len(out) > 0 {
		return out
	}
	low := strings.ToLower(target)
	add := func(e model.Evidence, what string) {
		if (repo == "" || e.Repo == repo) && (t.W.Allowed == nil || t.W.Allowed[e.Repo]) && len(out) < 4 {
			out = append(out, peopleTarget{e.Repo, e.Path, e.Line, what})
		}
	}
	for _, r := range t.W.repos() {
		for _, e := range r.Entries {
			label := strings.ToLower(strings.TrimSpace(e.Method + " " + e.Route))
			if e.Route != "" && (low == label || low == strings.ToLower(e.Route)) || (e.RPC != "" && strings.EqualFold(e.RPC, target)) || (e.Topic != "" && strings.EqualFold(e.Topic, target)) {
				ev := e.Evidence
				ev.Repo = r.Repo.Name
				add(ev, "entrada "+strings.TrimSpace(e.Method+" "+e.Route+e.RPC+e.Topic))
			}
		}
	}
	for _, tb := range t.W.Result.DataModel.Tables {
		if strings.EqualFold(tb.Name, target) || strings.EqualFold(tb.ID, target) {
			for _, ev := range tb.Evidence {
				add(ev, "tabla "+tb.Name)
			}
		}
	}
	if len(out) == 0 {
		for _, r := range t.W.repos() {
			for _, f := range r.Facts.Functions {
				if !f.Test && (strings.EqualFold(f.Name, target) || strings.EqualFold(f.Class+"."+f.Name, target)) {
					add(model.Evidence{Repo: r.Repo.Name, Path: f.Path, Line: f.Start}, "función "+f.Name)
				}
			}
		}
	}
	return out
}

func (t *Tools) whoKnows(target, repo string) (string, string) {
	if target == "" {
		return "falta target (ruta, área o entidad)", "who_knows · sin target"
	}
	if len(t.W.Result.People.Repos) == 0 {
		return "este análisis no tiene datos de personas (es anterior a la vista Personas o no hubo historial git)", "who_knows · sin datos"
	}
	targets := t.resolveTarget(target, repo)
	if len(targets) == 0 {
		return "no encontré ese archivo, área o entidad en el análisis", "who_knows · sin coincidencias"
	}
	var b strings.Builder
	for _, tg := range targets {
		var r *people.Repo
		for _, x := range t.peopleRepos() {
			if x.Repo == tg.repo {
				r = x
			}
		}
		if r == nil {
			continue
		}
		cite := fmt.Sprintf("[%s/%s", tg.repo, tg.path)
		if tg.line > 0 {
			cite += fmt.Sprintf(":%d", tg.line)
		}
		cite += "]"
		fmt.Fprintf(&b, "%s %s\n", tg.what, cite)
		if !r.Available {
			fmt.Fprintf(&b, "- %s\n", r.Reason)
			continue
		}
		if f := r.File(tg.path); f != nil {
			fmt.Fprintf(&b, "- Conocen bien el archivo: %s\n", expertLines(r, f.Experts))
			if len(f.DeclaredOwners) > 0 {
				fmt.Fprintf(&b, "- Dueños declarados (CODEOWNERS): %s\n", strings.Join(f.DeclaredOwners, ", "))
			}
			if f.Last != nil {
				fmt.Fprintf(&b, "- Último cambio: %s %s por %s: %s\n", shortSHA(f.Last.SHA), f.Last.Date, personName(r, f.Last.Author), f.Last.Subject)
			}
		} else if a := r.AreaFor(tg.path); a != nil {
			label := "el área " + a.Path
			if tg.what == "área" && a.Path != tg.path {
				label = "el área más cercana " + a.Path
			}
			fmt.Fprintf(&b, "- Conocen bien %s: %s\n", label, expertLines(r, a.Experts))
			if len(a.DeclaredOwners) > 0 {
				fmt.Fprintf(&b, "- Dueños declarados (CODEOWNERS): %s\n", strings.Join(a.DeclaredOwners, ", "))
			}
			for _, c := range a.Recent {
				fmt.Fprintf(&b, "- Contexto: %s %s %s: %s\n", shortSHA(c.SHA), c.Date, personName(r, c.Author), c.Subject)
			}
		} else {
			b.WriteString("- Sin actividad en el historial analizado.\n")
		}
		if tg.line > 0 {
			lo := r.Line(tg.path, tg.line)
			switch {
			case lo.Commit != nil:
				fmt.Fprintf(&b, "- Quién lo trajo (línea %d): %s el %s · %s %s\n", tg.line, personName(r, lo.Commit.Author), lo.Commit.Date, shortSHA(lo.Commit.SHA), lo.Commit.Subject)
			case lo.PreWindow:
				fmt.Fprintf(&b, "- La línea %d es anterior al historial analizado (últimos %d commits).\n", tg.line, r.Window.Limit)
			}
		}
	}
	b.WriteString("(Basado en el historial analizado: es para saber a quién preguntar, no una auditoría.)\n")
	return b.String(), fmt.Sprintf("who_knows · %d resultados", len(targets))
}

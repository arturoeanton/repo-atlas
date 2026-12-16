package summary

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// CiteRe matches [repo/path:line] and [repo/path:start-end] markers.
var CiteRe = regexp.MustCompile(`\[([A-Za-z0-9_.\-]+)/([^\]\s:]+):(\d+)(?:-(\d+))?\]`)

// Ref renders evidence as a citation marker.
func Ref(e model.Evidence) string {
	if e.Path == "" {
		return ""
	}
	return fmt.Sprintf("[%s/%s:%d]", e.Repo, e.Path, max(e.Line, 1))
}

// NewSentence builds a sentence whose markers all come from evidence (so
// they are verified by construction).
func NewSentence(text string) Sentence {
	s := Sentence{Text: strings.TrimSpace(text), Citations: []Cite{}}
	for _, m := range CiteRe.FindAllStringSubmatch(s.Text, -1) {
		a, _ := strconv.Atoi(m[3])
		e, _ := strconv.Atoi(m[4])
		s.Citations = append(s.Citations, Cite{Repo: m[1], Path: m[2], LineStart: a, LineEnd: e})
	}
	s.Verified = len(s.Citations) > 0
	return s
}

// esList joins with commas and "y".
func esList(xs []string) string {
	switch len(xs) {
	case 0:
		return ""
	case 1:
		return xs[0]
	}
	return strings.Join(xs[:len(xs)-1], ", ") + " y " + xs[len(xs)-1]
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

var article = map[string]string{
	KindBackend: "un servicio backend", KindFrontend: "un frontend", KindLibrary: "una librería", KindCLI: "una herramienta de línea de comandos",
	KindWorker: "un worker", KindMonorepo: "un monorepo", KindInfra: "un repositorio de infraestructura", KindApplication: "una aplicación",
}

// stack is "Go (gin)" / "Python (Flask)".
func stack(c Card) string {
	lang := mainLang(c.Languages)
	var fw []string
	for _, f := range c.Frameworks {
		if (f.Category == "web" || f.Category == "ui" || f.Category == "cli") && len(fw) < 2 {
			fw = append(fw, f.Label)
		}
	}
	switch {
	case lang == "" && len(fw) == 0:
		return ""
	case lang == "":
		return strings.Join(fw, " y ")
	case len(fw) == 0:
		return lang
	}
	return lang + " (" + strings.Join(fw, ", ") + ")"
}

// mainResources are the representative (non-ops) route groups.
func mainResources(c Card, n int) []Resource {
	var out []Resource
	for _, r := range c.Exposes.Resources {
		if !r.Ops && r.Name != "/" && len(out) < n {
			out = append(out, r)
		}
	}
	return out
}

func depNames(c Card, kinds ...string) ([]string, model.Evidence) {
	var names []string
	var ev model.Evidence
	for _, d := range c.DependsOn {
		for _, k := range kinds {
			if d.Kind == k {
				names = append(names, d.Name)
				if ev.Path == "" {
					ev = d.Evidence
				}
			}
		}
	}
	return names, ev
}

func code(s string) string { return "`" + s + "`" }

// Render writes the deterministic summary from the card (templates, no AI).
func Render(c Card) Text {
	t := Text{Tech: Tech(c), StartReading: c.StartReading, WhatItDoes: []Sentence{}, HowItWorks: []Sentence{}, Capabilities: []Sentence{}, Glossary: []GlossaryItem{}}
	if t.StartReading == nil {
		t.StartReading = []Reading{}
	}
	kindEv := model.Evidence{}
	if c.KindEvidence != nil {
		kindEv = *c.KindEvidence
	}
	// Headline: "<repo> es un servicio backend en Go (gin) que expone 35 rutas HTTP."
	var what string
	res := mainResources(c, 3)
	var resNames []string
	for _, r := range res {
		resNames = append(resNames, code(r.Name))
	}
	switch c.Kind {
	case KindBackend:
		var parts []string
		if c.Exposes.HTTP > 0 {
			parts = append(parts, plural(c.Exposes.HTTP, "ruta HTTP", "rutas HTTP"))
		}
		if c.Exposes.GRPC > 0 {
			parts = append(parts, plural(c.Exposes.GRPC, "RPC gRPC", "RPC gRPC"))
		}
		what = "expone " + esList(parts)
	case KindWorker:
		var parts []string
		if c.Exposes.Consumers > 0 {
			parts = append(parts, "consume "+plural(c.Exposes.Consumers, "tópico", "tópicos"))
		}
		if c.Exposes.Crons > 0 {
			parts = append(parts, "ejecuta "+plural(c.Exposes.Crons, "tarea programada", "tareas programadas"))
		}
		what = esList(parts)
	case KindCLI:
		if len(c.Exposes.Commands) > 0 {
			var cs []string
			for _, x := range firstFacts(c.Exposes.Commands, 3) {
				cs = append(cs, code(x.Label))
			}
			what = "ofrece los comandos " + esList(cs)
		} else {
			what = "se usa desde la línea de comandos"
		}
	case KindFrontend:
		what = "implementa la interfaz web"
		if names, _ := depNames(c, "repo"); len(names) > 0 {
			what += " que consume " + esList(firstStrings(names, 2))
		}
	case KindLibrary:
		if len(c.Exposes.Services) > 0 {
			what = "define los contratos de " + plural(len(c.Exposes.Services), "servicio gRPC", "servicios gRPC")
		} else {
			what = "otros proyectos importan como dependencia"
		}
	case KindMonorepo:
		what = "reúne varios paquetes en un mismo repositorio"
	case KindInfra:
		what = "describe cómo se despliega el sistema"
	default:
		what = "se ejecuta como proceso propio"
	}
	head := c.Repo + " es " + article[c.Kind]
	if st := stack(c); st != "" {
		head += " en " + st
	}
	head += " que " + what
	if c.Kind == KindBackend && len(resNames) > 0 {
		head += " sobre " + esList(resNames)
	}
	t.Headline = NewSentence(strings.TrimSpace(head+" "+Ref(kindEv)) + ".")

	// What it does.
	if rd := c.Readme; rd != nil && rd.Useful {
		t.WhatItDoes = append(t.WhatItDoes, NewSentence(fmt.Sprintf("Su README lo presenta así: «%s» %s.", strings.TrimRight(FirstSentence(rd.Paragraph, 220), "."), Ref(rd.Evidence))))
	}
	if len(c.Packages) > 0 {
		var ps []string
		for _, p := range firstFacts(c.Packages, 4) {
			ps = append(ps, fmt.Sprintf("%s (%s)", code(p.Label), p.Detail))
		}
		t.WhatItDoes = append(t.WhatItDoes, NewSentence(fmt.Sprintf("Reúne %s, entre ellos %s %s.", plural(len(c.Packages), "paquete", "paquetes"), esList(ps), Ref(c.Packages[0].Evidence))))
	}
	if c.Exposes.HTTP > 0 {
		var groups []string
		for _, r := range mainResources(c, 4) {
			groups = append(groups, fmt.Sprintf("%s (%d)", code(r.Name), r.Count))
		}
		s := "Expone " + plural(c.Exposes.HTTP, "ruta HTTP", "rutas HTTP")
		if len(groups) > 0 {
			s += "; los grupos con más rutas son " + esList(groups)
		}
		ev := kindEv
		if len(res) > 0 {
			ev = res[0].Evidence
		}
		t.WhatItDoes = append(t.WhatItDoes, NewSentence(s+" "+Ref(ev)+"."))
	}
	if len(c.Exposes.Services) > 0 {
		var ns []string
		for _, s := range firstFacts(c.Exposes.Services, 3) {
			ns = append(ns, code(s.Label))
		}
		verb := "Implementa"
		if c.Exposes.GRPC == 0 {
			verb = "Declara"
		}
		t.WhatItDoes = append(t.WhatItDoes, NewSentence(fmt.Sprintf("%s %s gRPC: %s %s.", verb, plural(len(c.Exposes.Services), "servicio", "servicios"), esList(ns), Ref(c.Exposes.Services[0].Evidence))))
	}
	if len(c.Exposes.Topics) > 0 {
		var ns []string
		for _, s := range firstFacts(c.Exposes.Topics, 3) {
			ns = append(ns, code(s.Label))
		}
		t.WhatItDoes = append(t.WhatItDoes, NewSentence(fmt.Sprintf("Consume mensajes de %s %s.", esList(ns), Ref(c.Exposes.Topics[0].Evidence))))
	}
	if dbs, ev := depNames(c, "db", "cache", "search"); len(dbs) > 0 {
		s := "Guarda sus datos en " + esList(firstStrings(dbs, 3))
		if c.Stats.Tables > 0 {
			var tn []string
			for _, v := range c.Vocabulary {
				if hasStr(v.Sources, "tabla") && len(tn) < 3 {
					tn = append(tn, code(v.Term))
				}
			}
			s += "; el modelo inferido tiene " + plural(c.Stats.Tables, "tabla", "tablas")
			if len(tn) > 0 {
				s += " (entre ellas " + esList(tn) + ")"
			}
		}
		t.WhatItDoes = append(t.WhatItDoes, NewSentence(s+" "+Ref(ev)+"."))
	}
	if repos, ev := depNames(c, "repo"); len(repos) > 0 {
		lead := "Depende de otros repos del workspace: "
		if c.Kind == KindFrontend {
			lead = "Llama por HTTP a "
		}
		t.WhatItDoes = append(t.WhatItDoes, NewSentence(lead+esList(firstStrings(repos, 3))+" "+Ref(ev)+"."))
	}
	if ext, ev := depNames(c, "external"); len(ext) > 0 {
		t.WhatItDoes = append(t.WhatItDoes, NewSentence("Usa APIs externas: "+esList(firstStrings(ext, 3))+" "+Ref(ev)+"."))
	}
	if len(t.WhatItDoes) < 4 && len(c.Vocabulary) >= 2 {
		var vs []string
		for _, v := range firstTerms(c.Vocabulary, 5) {
			vs = append(vs, code(v.Term))
		}
		t.WhatItDoes = append(t.WhatItDoes, NewSentence("Su vocabulario de dominio gira en torno a "+esList(vs)+" "+Ref(c.Vocabulary[0].Evidence)+"."))
	}
	if len(t.WhatItDoes) > 4 {
		t.WhatItDoes = t.WhatItDoes[:4]
	}

	// How it works.
	for _, f := range c.Run {
		if f.Category != "runtime" {
			continue
		}
		if strings.HasSuffix(f.Evidence.Path, "package.json") {
			t.HowItWorks = append(t.HowItWorks, NewSentence(fmt.Sprintf("Se arranca con %s (%s) %s.", code(f.Label), code(truncate(f.Detail, 60)), Ref(f.Evidence))))
		} else {
			t.HowItWorks = append(t.HowItWorks, NewSentence(fmt.Sprintf("Arranca en %s (%s) %s.", code(f.Evidence.Path), strings.TrimRight(lowerFirst(f.Label), "."), Ref(f.Evidence))))
		}
		break
	}
	if files := c.EntryFiles; len(files) > 0 {
		var fs []string
		for _, f := range firstFacts(files, 3) {
			fs = append(fs, fmt.Sprintf("%s (%s)", code(f.Evidence.Path), f.Detail))
		}
		what := "Las rutas se registran en "
		if c.Exposes.HTTP == 0 {
			what = "Las entradas se registran en "
		}
		t.HowItWorks = append(t.HowItWorks, NewSentence(what+esList(fs)+" "+Ref(files[0].Evidence)+"."))
	}
	for _, r := range c.StartReading {
		if strings.HasPrefix(r.Why, "Concentra el acceso") || strings.HasPrefix(r.Why, "Define el modelo") {
			verb := "El acceso a datos vive en "
			if strings.HasPrefix(r.Why, "Define") {
				verb = "El modelo de datos se define en "
			}
			t.HowItWorks = append(t.HowItWorks, NewSentence(verb+code(r.Path)+" "+Ref(model.Evidence{Repo: c.Repo, Path: r.Path, Line: r.Line})+"."))
			break
		}
	}
	var deploy []string
	var deployEv model.Evidence
	for _, f := range c.Run {
		if f.Category == "deploy" {
			deploy = append(deploy, lowerFirst(f.Label))
			if deployEv.Path == "" {
				deployEv = f.Evidence
			}
		}
	}
	if len(deploy) > 0 {
		t.HowItWorks = append(t.HowItWorks, NewSentence("Se empaqueta y despliega con "+esList(firstStrings(deploy, 3))+" "+Ref(deployEv)+"."))
	}
	if len(t.HowItWorks) > 4 {
		t.HowItWorks = t.HowItWorks[:4]
	}

	// Capabilities: the representative resources, services, topics, jobs, commands.
	for _, r := range mainResources(c, 4) {
		t.Capabilities = append(t.Capabilities, NewSentence(fmt.Sprintf("%s: %s (%s), p. ej. %s %s.", code(r.Name), plural(r.Count, "ruta", "rutas"), strings.Join(r.Methods, ", "), code(r.Sample), Ref(r.Evidence))))
	}
	for _, s := range firstFacts(c.Exposes.Services, 2) {
		t.Capabilities = append(t.Capabilities, NewSentence(fmt.Sprintf("Servicio gRPC %s %s.", code(s.Label), Ref(s.Evidence))))
	}
	for _, s := range firstFacts(c.Exposes.Topics, 2) {
		t.Capabilities = append(t.Capabilities, NewSentence(fmt.Sprintf("Procesa mensajes de %s %s.", code(s.Label), Ref(s.Evidence))))
	}
	for _, s := range firstFacts(c.Exposes.Jobs, 2) {
		t.Capabilities = append(t.Capabilities, NewSentence(fmt.Sprintf("Tarea programada %s (%s) %s.", code(s.Label), s.Detail, Ref(s.Evidence))))
	}
	for _, s := range firstFacts(c.Exposes.Commands, 3) {
		t.Capabilities = append(t.Capabilities, NewSentence(fmt.Sprintf("Comando %s %s.", code(s.Label), Ref(s.Evidence))))
	}
	if len(t.Capabilities) > 6 {
		t.Capabilities = t.Capabilities[:6]
	}

	// Glossary: where each term shows up.
	for _, v := range firstTerms(c.Vocabulary, MaxGlossary) {
		var where []string
		for _, s := range v.Sources {
			switch s {
			case "tabla":
				where = append(where, "tabla de la base")
			case "ruta":
				where = append(where, "recurso HTTP")
			case "proto":
				where = append(where, "mensaje gRPC")
			case "entidad":
				where = append(where, "tipo del código")
			}
		}
		s := NewSentence("Aparece como " + esList(where) + " " + Ref(v.Evidence) + ".")
		t.Glossary = append(t.Glossary, GlossaryItem{Term: v.Term, Meaning: s.Text, Verified: s.Verified, Citations: s.Citations})
	}
	return t
}

// Tech is the short stack line: "Go 1.26 · gin · SQLite · Docker".
func Tech(c Card) string {
	var parts []string
	if c.Runtime != "" {
		parts = append(parts, c.Runtime)
	} else if l := mainLang(c.Languages); l != "" {
		parts = append(parts, l)
	}
	for _, f := range c.Frameworks {
		if f.Category != "auth" && len(parts) < 5 {
			parts = append(parts, f.Label)
		}
	}
	for _, d := range c.DependsOn {
		if (d.Kind == "db" || d.Kind == "cache" || d.Kind == "broker" || d.Kind == "search") && len(parts) < 7 && !hasStr(parts, d.Name) {
			parts = append(parts, d.Name)
		}
	}
	return strings.Join(parts, " · ")
}

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	if len(r) > 1 && r[1] >= 'A' && r[1] <= 'Z' {
		return s // acronym (CLI, SQL…)
	}
	return strings.ToLower(string(r[0])) + string(r[1:])
}

func hasStr(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

func firstFacts(xs []Fact, n int) []Fact {
	if len(xs) > n {
		return xs[:n]
	}
	return xs
}

func firstTerms(xs []Term, n int) []Term {
	if len(xs) > n {
		return xs[:n]
	}
	return xs
}

func firstStrings(xs []string, n int) []string {
	if len(xs) > n {
		return xs[:n]
	}
	return xs
}

// Markdown renders a summary (AI text when given, else the card's) for the
// report export: headline, what it does, how it works, capabilities, tech,
// dependencies, where to start reading and stats. Citations stay as
// [repo/path:line] markers.
func Markdown(c Card, t *Text, provenance string) string {
	if t == nil {
		t = &c.Text
	}
	var b strings.Builder
	fmt.Fprintf(&b, "## %s · %s\n\n", c.Repo, c.KindLabel)
	fmt.Fprintf(&b, "**%s**\n\n", sentenceMD(t.Headline))
	for _, s := range t.WhatItDoes {
		b.WriteString(sentenceMD(s) + " ")
	}
	b.WriteString("\n\n")
	if len(t.HowItWorks) > 0 {
		b.WriteString("**Cómo funciona**\n\n")
		for _, s := range t.HowItWorks {
			b.WriteString("- " + sentenceMD(s) + "\n")
		}
		b.WriteString("\n")
	}
	if len(t.Capabilities) > 0 {
		b.WriteString("**Capacidades**\n\n")
		for _, s := range t.Capabilities {
			b.WriteString("- " + sentenceMD(s) + "\n")
		}
		b.WriteString("\n")
	}
	if t.Tech != "" {
		fmt.Fprintf(&b, "**Tecnología:** %s\n\n", t.Tech)
	}
	if len(c.DependsOn) > 0 {
		var ds []string
		for _, d := range c.DependsOn {
			ds = append(ds, d.Name)
		}
		fmt.Fprintf(&b, "**Depende de:** %s\n\n", strings.Join(ds, ", "))
	}
	if len(t.StartReading) > 0 {
		b.WriteString("**Por dónde empezar a leer**\n\n")
		for i, r := range t.StartReading {
			fmt.Fprintf(&b, "%d. `%s` — %s\n", i+1, r.Path, r.Why)
		}
		b.WriteString("\n")
	}
	tests := "no"
	if c.Stats.HasTests {
		tests = "sí"
	}
	fmt.Fprintf(&b, "_%d líneas · %d archivos · %d endpoints · %d tablas · tests: %s", c.Stats.LOC, c.Stats.Files, c.Stats.Endpoints, c.Stats.Tables, tests)
	if provenance != "" {
		b.WriteString(" · " + provenance)
	}
	b.WriteString("_\n")
	return b.String()
}

func sentenceMD(s Sentence) string {
	if s.Verified || s.Text == "" {
		return s.Text
	}
	return s.Text + " _(no verificado)_"
}

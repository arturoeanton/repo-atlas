package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/importance"
)

// Ref is a code reference returned by the model (validated before use).
type Ref struct {
	Repo string `json:"repo"`
	Path string `json:"path"`
	Line int    `json:"line,omitempty"`
}

// TheoryAI is the model-generated part of the theory view.
type TheoryAI struct {
	Sentence    string            `json:"sentence"`
	Concepts    []TheoryConcept   `json:"concepts"`
	ReadingPath []TheoryReading   `json:"reading_path"`
	Decisions   []TheoryDecision  `json:"decisions"`
	FAQ         []TheoryFAQ       `json:"faq"`
	FlowNames   []NamedID         `json:"flow_names"`
	UseCases    []UseCaseText     `json:"use_cases"`
	Provider    string            `json:"provider"`
	Model       string            `json:"model"`
	Unverified  []string          `json:"unverified,omitempty"` // items dropped or flagged for lack of evidence
	Extra       map[string]string `json:"-"`
}

// TheoryConcept is a domain concept and where it lives.
type TheoryConcept struct {
	Name   string `json:"name"`
	Symbol string `json:"symbol"`
	Ref    *Ref   `json:"ref"`
}

// TheoryReading explains why a file is in the reading path.
type TheoryReading struct {
	Repo string `json:"repo"`
	Path string `json:"path"`
	Why  string `json:"why"`
}

// TheoryDecision is an implicit design decision, with evidence.
type TheoryDecision struct {
	Title    string `json:"title"`
	Detail   string `json:"detail"`
	Severity string `json:"severity"`
	Evidence []Ref  `json:"evidence"`
}

// TheoryFAQ is an onboarding question answered with citations.
type TheoryFAQ struct {
	Question  string `json:"question"`
	Answer    string `json:"answer"`
	Citations []Ref  `json:"citations"`
	Verified  bool   `json:"verified"`
}

// NamedID renames a flow.
type NamedID struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// UseCaseText is the business wording of a use case.
type UseCaseText struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Actor   string `json:"actor"`
	Summary string `json:"summary"`
}

var refSchema = map[string]any{"type": "object", "properties": map[string]any{"repo": map[string]any{"type": "string"}, "path": map[string]any{"type": "string"}, "line": map[string]any{"type": "integer"}}, "required": []string{"repo", "path"}}

var theorySchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"sentence":     map[string]any{"type": "string"},
		"concepts":     map[string]any{"type": "array", "items": map[string]any{"type": "object", "properties": map[string]any{"name": map[string]any{"type": "string"}, "symbol": map[string]any{"type": "string"}, "ref": refSchema}, "required": []string{"name", "ref"}}},
		"reading_path": map[string]any{"type": "array", "items": map[string]any{"type": "object", "properties": map[string]any{"repo": map[string]any{"type": "string"}, "path": map[string]any{"type": "string"}, "why": map[string]any{"type": "string"}}, "required": []string{"repo", "path", "why"}}},
		"decisions":    map[string]any{"type": "array", "items": map[string]any{"type": "object", "properties": map[string]any{"title": map[string]any{"type": "string"}, "detail": map[string]any{"type": "string"}, "severity": map[string]any{"type": "string", "enum": []string{"info", "atencion", "riesgo"}}, "evidence": map[string]any{"type": "array", "items": refSchema}}, "required": []string{"title", "detail", "severity", "evidence"}}},
		"faq":          map[string]any{"type": "array", "items": map[string]any{"type": "object", "properties": map[string]any{"question": map[string]any{"type": "string"}, "answer": map[string]any{"type": "string"}, "citations": map[string]any{"type": "array", "items": refSchema}}, "required": []string{"question", "answer", "citations"}}},
		"flow_names":   map[string]any{"type": "array", "items": map[string]any{"type": "object", "properties": map[string]any{"id": map[string]any{"type": "string"}, "name": map[string]any{"type": "string"}}, "required": []string{"id", "name"}}},
		"use_cases":    map[string]any{"type": "array", "items": map[string]any{"type": "object", "properties": map[string]any{"id": map[string]any{"type": "string"}, "name": map[string]any{"type": "string"}, "actor": map[string]any{"type": "string"}, "summary": map[string]any{"type": "string"}}, "required": []string{"id", "name"}}},
	},
	"required": []string{"sentence", "concepts", "reading_path", "decisions", "faq", "flow_names", "use_cases"},
}

const theorySystem = `Eres un arquitecto de software que explica un sistema a alguien que llega nuevo. Escribes en español, claro y breve. Solo afirmas lo que respaldan los datos del análisis que se te dan; cada referencia a código debe usar un repo y una ruta que aparezcan en los datos. Si algo no está en los datos, no lo inventes.`

// TheoryInput collects what the model receives (never whole repos).
func theoryPrompt(w *Workspace, base importance.Theory) string {
	var b strings.Builder
	b.WriteString("# Análisis\n")
	b.WriteString(Summary(w))
	b.WriteString("\n## Flujos (con pasos)\n")
	for _, f := range w.Result.Flows {
		fmt.Fprintf(&b, "- id=%s trigger=%q crítico=%v\n", f.ID, f.Trigger, f.Critical)
		for _, s := range f.Steps {
			fmt.Fprintf(&b, "    %d. %s %s→%s %s [%s/%s:%d]\n", s.N, s.Kind, s.From, s.To, s.Label, s.Evidence.Repo, s.Evidence.Path, s.Evidence.Line)
		}
	}
	b.WriteString("\n## Casos de uso (id, entrada)\n")
	for _, u := range w.Result.UseCases {
		fmt.Fprintf(&b, "- id=%s %s (%s) repos=%d\n", u.ID, u.Name, u.Trigger, u.Repos)
	}
	b.WriteString("\n## Máquinas de estado\n")
	for _, r := range w.Result.Repos {
		for _, sm := range r.StateMachines {
			var st []string
			for _, s := range sm.States {
				st = append(st, s.Name)
			}
			fmt.Fprintf(&b, "- %s (%s/%s:%d): %s\n", sm.Name, r.Repo.Name, sm.Evidence.Path, sm.Evidence.Line, strings.Join(st, ", "))
		}
	}
	b.WriteString("\n## Decisiones implícitas detectadas por reglas\n")
	for _, d := range base.Decisions {
		var ev []string
		for _, e := range d.Evidence {
			ev = append(ev, fmt.Sprintf("%s/%s:%d", e.Repo, e.Path, e.Line))
		}
		fmt.Fprintf(&b, "- [%s] %s: %s (evidencia %s)\n", d.Severity, d.Title, d.Detail, strings.Join(ev, ", "))
	}
	b.WriteString("\n## Owners (CODEOWNERS)\n")
	for _, o := range base.Owners {
		fmt.Fprintf(&b, "- %s: %s\n", o.Team, strings.Join(o.Repos, ", "))
	}
	b.WriteString("\n## Archivos clave (top 15 por importancia) con sus primeras líneas relevantes\n")
	for _, k := range base.KeyFiles {
		fmt.Fprintf(&b, "\n### %s/%s (%s)\n%s", k.Repo, k.Path, k.Role, codeBlock(relevantLines(string(w.Result.Sources[k.Repo][k.Path]), 80)))
	}
	b.WriteString(`
# Tarea
Devuelve un objeto JSON con:
- sentence: el sistema en una frase (qué hace el negocio y cómo fluye la pieza principal), nombrando los repos.
- concepts: 4 a 6 conceptos del dominio en español (p. ej. "Factura"), con el símbolo y la referencia {repo, path, line} donde se define.
- reading_path: 4 a 7 archivos en orden de lectura, con por qué leerlo (una frase).
- decisions: decisiones de diseño implícitas (usa las detectadas por reglas y redáctalas mejor), con severidad info|atencion|riesgo y evidencia.
- faq: 3 o 4 preguntas de onboarding con respuesta breve y citas.
- flow_names: un nombre de negocio en español para cada flujo (p. ej. "Emitir factura"), por id.
- use_cases: para cada caso de uso por id, nombre de negocio, actor y un resumen de una frase.`)
	return b.String()
}

// relevantLines skips license headers, imports and blank lines.
func relevantLines(src string, n int) string {
	var out []string
	for _, l := range strings.Split(src, "\n") {
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "import ") || strings.HasPrefix(t, "using ") || strings.HasPrefix(t, "package ") || strings.HasPrefix(t, "from ") && strings.Contains(t, " import ") {
			continue
		}
		out = append(out, l)
		if len(out) >= n {
			break
		}
	}
	return strings.Join(out, "\n")
}

// TheoryKey caches the theory by the set of analyzed SHAs only.
func TheoryKey(w *Workspace) string {
	return CacheKey("theory", &Workspace{Result: w.Result}, "theory")
}

// GenerateTheory asks the active provider for the theory JSON (cached by SHAs).
func GenerateTheory(ctx context.Context, sel *Selector, cache Cache, w *Workspace, base importance.Theory) (*TheoryAI, error) {
	key := TheoryKey(w)
	if cache != nil {
		if b, ok := cache.Get(ctx, key); ok {
			var t TheoryAI
			if json.Unmarshal(b, &t) == nil {
				return &t, nil
			}
		}
	}
	p, err := sel.Get(ctx)
	if err != nil {
		return nil, err
	}
	raw, err := p.JSON(ctx, theorySystem, theoryPrompt(w, base), theorySchema)
	if err != nil {
		sel.Invalidate()
		return nil, fmt.Errorf("%s: %w", p.Name(), err)
	}
	var t TheoryAI
	if err := json.Unmarshal(raw, &t); err != nil {
		return nil, fmt.Errorf("%s devolvió un JSON que no cumple el esquema: %w", p.Name(), err)
	}
	t.Provider, t.Model = p.Name(), p.Model()
	validateTheory(w, &t)
	if cache != nil {
		if b, err := json.Marshal(t); err == nil {
			cache.Put(ctx, key, "theory", b)
		}
	}
	return &t, nil
}

func validRef(w *Workspace, r *Ref) bool {
	if r == nil {
		return false
	}
	c, ok := ValidateFile(w, r.Repo, r.Path, r.Line, r.Line)
	if !ok {
		return false
	}
	r.Path = c.Path
	if r.Line > 0 {
		r.Line = c.LineStart
	}
	return true
}

// validateTheory drops references that do not exist in the analysis.
func validateTheory(w *Workspace, t *TheoryAI) {
	var concepts []TheoryConcept
	for _, c := range t.Concepts {
		if validRef(w, c.Ref) {
			concepts = append(concepts, c)
		} else {
			t.Unverified = append(t.Unverified, "concepto "+c.Name)
		}
	}
	t.Concepts = concepts
	var reading []TheoryReading
	for _, r := range t.ReadingPath {
		ref := Ref{Repo: r.Repo, Path: r.Path}
		if validRef(w, &ref) {
			r.Path = ref.Path
			reading = append(reading, r)
		} else {
			t.Unverified = append(t.Unverified, "lectura "+r.Repo+"/"+r.Path)
		}
	}
	t.ReadingPath = reading
	var decisions []TheoryDecision
	for _, d := range t.Decisions {
		var ev []Ref
		for _, e := range d.Evidence {
			if validRef(w, &e) {
				ev = append(ev, e)
			}
		}
		if len(ev) == 0 {
			t.Unverified = append(t.Unverified, "decisión "+d.Title)
			continue
		}
		d.Evidence = ev
		if d.Severity != "atencion" && d.Severity != "riesgo" {
			d.Severity = "info"
		}
		decisions = append(decisions, d)
	}
	t.Decisions = decisions
	for i := range t.FAQ {
		var cs []Ref
		for _, c := range t.FAQ[i].Citations {
			if validRef(w, &c) {
				cs = append(cs, c)
			}
		}
		if cs == nil {
			cs = []Ref{}
		}
		t.FAQ[i].Citations = cs
		_, invalid := CheckCitations(w, t.FAQ[i].Answer)
		t.FAQ[i].Verified = len(cs) > 0 && invalid == 0
	}
	flowIDs := map[string]bool{}
	for _, f := range w.Result.Flows {
		flowIDs[f.ID] = true
	}
	var names []NamedID
	for _, n := range t.FlowNames {
		if flowIDs[n.ID] && strings.TrimSpace(n.Name) != "" {
			names = append(names, n)
		}
	}
	t.FlowNames = names
	ucIDs := map[string]bool{}
	for _, u := range w.Result.UseCases {
		ucIDs[u.ID] = true
	}
	var ucs []UseCaseText
	for _, u := range t.UseCases {
		if ucIDs[u.ID] {
			ucs = append(ucs, u)
		}
	}
	t.UseCases = ucs
	if t.Concepts == nil {
		t.Concepts = []TheoryConcept{}
	}
	if t.ReadingPath == nil {
		t.ReadingPath = []TheoryReading{}
	}
	if t.Decisions == nil {
		t.Decisions = []TheoryDecision{}
	}
	if t.FAQ == nil {
		t.FAQ = []TheoryFAQ{}
	}
}

// RuleSentence describes the system without AI, from the graph only.
func RuleSentence(w *Workspace, base importance.Theory) string {
	if len(base.CriticalChain) == 0 {
		return fmt.Sprintf("%s reúne %d repositorios; no se detectó un flujo que cruce varios de ellos.", w.Slug, len(w.Result.Repos))
	}
	var parts []string
	for _, p := range base.CriticalChain {
		parts = append(parts, p.Label)
	}
	crit := ""
	for _, f := range w.Result.Flows {
		if f.Critical {
			crit = f.Trigger
		}
	}
	return fmt.Sprintf("%s: el flujo principal (%s) recorre %s.", w.Slug, crit, strings.Join(parts, " → "))
}

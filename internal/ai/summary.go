package ai

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"path"
	"strings"
	"time"
	"unicode"

	"github.com/arturoeanton/repo-atlas/internal/analysis/pipeline"
	"github.com/arturoeanton/repo-atlas/internal/analysis/summary"
)

// AI «Resumen» of one repo: the model receives the deterministic card, a
// README excerpt (≤ SummaryReadmeLines) and a few numbered excerpts of the
// most important files (≤ SummaryMaxExcerpts × SummaryExcerptLines), never
// the whole repo. Every sentence must cite [repo/path:line]; citations are
// checked against the stored sources and a sentence left without a valid
// one is flagged «no verificado».

// Budget of the summary prompt.
const (
	SummaryReadmeLines  = 60
	SummaryMaxExcerpts  = 8
	SummaryExcerptLines = 40
	// summaryPromptVersion invalidates cached summaries when the prompt changes.
	summaryPromptVersion = "3"
)

// SummaryAI is the AI-written summary of a repo.
type SummaryAI struct {
	summary.Text
	Provider      string    `json:"provider"`
	Model         string    `json:"model"`
	GeneratedAt   time.Time `json:"generated_at"`
	VerifiedRatio float64   `json:"verified_ratio"` // verified sentences / sentences (0..1)
	Dropped       int       `json:"dropped_citations"`
}

// SummaryKey caches the summary by analyzer version, repo and commit.
func SummaryKey(repo, sha string) string {
	h := sha256.Sum256([]byte(pipeline.Version + "\x00summary\x00" + summaryPromptVersion + "\x00" + repo + "\x00" + sha))
	return "summary:" + hex.EncodeToString(h[:])
}

// LoadSummary returns the cached AI summary of a repo, or nil.
func LoadSummary(ctx context.Context, cache Cache, repo, sha string) *SummaryAI {
	if cache == nil {
		return nil
	}
	b, ok := cache.Get(ctx, SummaryKey(repo, sha))
	if !ok {
		return nil
	}
	var s SummaryAI
	if json.Unmarshal(b, &s) != nil {
		return nil
	}
	return &s
}

var summarySchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"headline":          map[string]any{"type": "string"},
		"what_it_does":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		"how_it_works":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		"main_capabilities": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
		"tech":              map[string]any{"type": "string"},
		"start_reading":     map[string]any{"type": "array", "items": map[string]any{"type": "object", "properties": map[string]any{"path": map[string]any{"type": "string"}, "why": map[string]any{"type": "string"}}, "required": []string{"path", "why"}}},
		"glossary":          map[string]any{"type": "array", "items": map[string]any{"type": "object", "properties": map[string]any{"term": map[string]any{"type": "string"}, "meaning": map[string]any{"type": "string"}}, "required": []string{"term", "meaning"}}},
	},
	"required": []string{"headline", "what_it_does", "how_it_works", "main_capabilities", "tech", "start_reading", "glossary"},
}

type rawSummary struct {
	Headline     string   `json:"headline"`
	WhatItDoes   []string `json:"what_it_does"`
	HowItWorks   []string `json:"how_it_works"`
	Capabilities []string `json:"main_capabilities"`
	Tech         string   `json:"tech"`
	StartReading []struct {
		Path string `json:"path"`
		Why  string `json:"why"`
	} `json:"start_reading"`
	Glossary []struct {
		Term    string `json:"term"`
		Meaning string `json:"meaning"`
	} `json:"glossary"`
}

const summarySystem = `Eres un ingeniero senior que le explica un repositorio a alguien que llega nuevo y tiene 30 segundos. Escribes en español neutro, concreto y sin relleno: nada de marketing ("potente", "robusto", "solución integral"), nada de frases vacías.
Reglas:
- Solo afirmas lo que respaldan la ficha y los fragmentos que se te dan. Si algo no está ahí, no lo digas.
- Cada frase lleva al menos una cita con el formato [repo/ruta:línea], usando el nombre del repo tal cual y una línea que aparezca numerada en los fragmentos o como evidencia en la ficha.
- El README es una fuente más, no la verdad: si contradice el código, manda el código.
- Explica QUÉ hace el repo y PARA QUÉ sirve antes que CÓMO está hecho.`

// excerpt is a numbered window of a file.
type excerpt struct {
	path     string
	from, to int
	why      string
}

// summaryExcerpts picks up to SummaryMaxExcerpts windows of the most
// important files: entry point, the files that register entries, the data
// model and data access, then the importance ranking.
func summaryExcerpts(w *Workspace, c summary.Card) []excerpt {
	src := w.Result.Sources[c.Repo]
	var out []excerpt
	seen := map[string]bool{}
	add := func(p string, line int, why string) {
		if len(out) >= SummaryMaxExcerpts || p == "" || seen[p] {
			return
		}
		b, ok := src[p]
		if !ok {
			return
		}
		seen[p] = true
		n := strings.Count(string(b), "\n") + 1
		if line <= 0 {
			line = firstCodeLine(string(b))
		}
		from := max(1, line-6)
		to := min(n, from+SummaryExcerptLines-1)
		out = append(out, excerpt{path: p, from: from, to: to, why: why})
	}
	for _, f := range c.Run {
		if f.Category == "runtime" {
			add(f.Evidence.Path, f.Evidence.Line, "punto de entrada")
			break
		}
	}
	for _, f := range c.EntryFiles {
		add(f.Evidence.Path, f.Evidence.Line, "registra "+f.Detail)
	}
	for _, r := range c.StartReading {
		add(r.Path, r.Line, strings.TrimSuffix(lowerFirstRune(r.Why), "."))
	}
	// The files behind the vocabulary (domain types, tables).
	for _, v := range c.Vocabulary {
		add(v.Evidence.Path, v.Evidence.Line, "define "+v.Term)
	}
	return out
}

func lowerFirstRune(s string) string {
	for i, r := range s {
		return string(unicode.ToLower(r)) + s[i+len(string(r)):]
	}
	return s
}

// firstCodeLine skips license headers, package/import blocks and blanks.
func firstCodeLine(s string) int {
	inImport := false
	for i, l := range strings.Split(s, "\n") {
		t := strings.TrimSpace(l)
		switch {
		case t == "", strings.HasPrefix(t, "//"), strings.HasPrefix(t, "#"), strings.HasPrefix(t, "/*"), strings.HasPrefix(t, "*"),
			strings.HasPrefix(t, "package "), strings.HasPrefix(t, "using "), strings.HasPrefix(t, "from "), strings.HasPrefix(t, "require("):
			continue
		case strings.HasPrefix(t, "import ("):
			inImport = true
			continue
		case inImport:
			if t == ")" {
				inImport = false
			}
			continue
		case strings.HasPrefix(t, "import "):
			continue
		}
		return i + 1
	}
	return 1
}

func numberedLines(src string, from, to int) string {
	lines := strings.Split(src, "\n")
	var b strings.Builder
	for i := from; i <= to && i <= len(lines); i++ {
		l := lines[i-1]
		if len(l) > 200 {
			l = l[:200] + "…"
		}
		fmt.Fprintf(&b, "%d| %s\n", i, l)
	}
	return b.String()
}

func evRef(repo, p string, line int) string {
	if p == "" {
		return ""
	}
	return fmt.Sprintf(" [%s/%s:%d]", repo, p, max(line, 1))
}

// summaryPrompt renders the card, the README excerpt and the code excerpts.
func summaryPrompt(w *Workspace, c summary.Card) string {
	var b strings.Builder
	r := c.Repo
	fmt.Fprintf(&b, "# Ficha del repo %s (hechos deterministas con evidencia)\n", r)
	ke := ""
	if c.KindEvidence != nil {
		ke = evRef(r, c.KindEvidence.Path, c.KindEvidence.Line)
	}
	fmt.Fprintf(&b, "- Tipo: %s (%s)%s\n", c.KindLabel, c.KindReason, ke)
	var langs []string
	for _, l := range c.Languages {
		if l.Pct >= 3 {
			langs = append(langs, fmt.Sprintf("%s %.0f %%", l.Name, l.Pct))
		}
	}
	fmt.Fprintf(&b, "- Lenguajes (código propio): %s%s\n", strings.Join(langs, ", "), orEmpty(c.Runtime, " · runtime "+c.Runtime))
	for _, f := range c.Frameworks {
		fmt.Fprintf(&b, "- Framework/librería: %s (%s)%s\n", f.Label, f.Category, evRef(r, f.Evidence.Path, f.Evidence.Line))
	}
	for _, f := range c.Run {
		fmt.Fprintf(&b, "- Cómo se ejecuta: %s%s%s\n", f.Label, orEmpty(f.Detail, " — "+f.Detail), evRef(r, f.Evidence.Path, f.Evidence.Line))
	}
	x := c.Exposes
	fmt.Fprintf(&b, "- Expone: %d rutas HTTP, %d RPC gRPC, %d consumidores, %d crons, %d comandos CLI\n", x.HTTP, x.GRPC, x.Consumers, x.Crons, x.CLI)
	for _, f := range c.EntryFiles {
		fmt.Fprintf(&b, "  - %s registra %s%s\n", f.Label, f.Detail, evRef(r, f.Evidence.Path, f.Evidence.Line))
	}
	for _, g := range x.Resources {
		ops := ""
		if g.Ops {
			ops = " (operación/infra)"
		}
		fmt.Fprintf(&b, "  - grupo %s: %d rutas %s, ej. %s%s%s\n", g.Name, g.Count, strings.Join(g.Methods, "/"), g.Sample, ops, evRef(r, g.Evidence.Path, g.Evidence.Line))
	}
	for _, list := range [][]summary.Fact{x.Services, x.Topics, x.Jobs, x.Commands} {
		for _, f := range list {
			fmt.Fprintf(&b, "  - %s %s%s%s\n", f.Category, f.Label, orEmpty(f.Detail, " ("+f.Detail+")"), evRef(r, f.Evidence.Path, f.Evidence.Line))
		}
	}
	for _, d := range c.DependsOn {
		fmt.Fprintf(&b, "- Depende de (%s): %s%s\n", d.Kind, d.Name, evRef(r, d.Evidence.Path, d.Evidence.Line))
	}
	var voc []string
	for _, v := range c.Vocabulary {
		voc = append(voc, fmt.Sprintf("%s (%s)%s", v.Term, strings.Join(v.Sources, "/"), evRef(r, v.Evidence.Path, v.Evidence.Line)))
	}
	if len(voc) > 0 {
		fmt.Fprintf(&b, "- Vocabulario del dominio: %s\n", strings.Join(voc, "; "))
	}
	if c.License != nil {
		fmt.Fprintf(&b, "- Licencia: %s%s\n", c.License.Label, evRef(r, c.License.Evidence.Path, c.License.Evidence.Line))
	}
	fmt.Fprintf(&b, "- Tamaño: %d líneas propias en %d archivos; %d archivos de test; %d tablas\n", c.Stats.LOC, c.Stats.Files, c.Stats.TestFiles, c.Stats.Tables)
	for _, s := range c.StartReading {
		fmt.Fprintf(&b, "- Lectura sugerida: %s — %s\n", s.Path, s.Why)
	}
	if c.Readme != nil {
		if src, ok := w.Result.Sources[r][c.Readme.Path]; ok {
			fmt.Fprintf(&b, "\n# README (%s/%s, extracto con líneas numeradas; es una fuente, no la verdad)\n%s", r, c.Readme.Path, codeBlock(summary.ReadmeExcerpt(string(src), SummaryReadmeLines)))
		}
	} else {
		b.WriteString("\n# README\nEl repo no tiene README: explica qué hace solo a partir del código.\n")
	}
	b.WriteString("\n# Fragmentos de código (líneas numeradas; cita esas líneas)\n")
	for _, e := range summaryExcerpts(w, c) {
		fmt.Fprintf(&b, "\n## %s/%s líneas %d-%d (%s)\n%s", r, e.path, e.from, e.to, e.why, codeBlock(numberedLines(string(w.Result.Sources[r][e.path]), e.from, e.to)))
	}
	fmt.Fprintf(&b, `
# Tarea
Escribe el resumen del repo %[1]s para alguien que llega nuevo: en menos de media carilla (150 a 220 palabras en total) debe entender qué hace y para qué sirve, aunque no haya README.
Devuelve un objeto JSON con:
- headline: una frase de 18 palabras como máximo que empiece por "%[1]s es …" y diga qué es y para qué sirve, con una cita al final.
- what_it_does: 2 a 4 frases (una por elemento): qué problema resuelve, para quién o qué sistema, qué hace con qué datos. Una cita por frase como mínimo.
- how_it_works: 2 a 4 frases (una por elemento) sobre el flujo principal y las piezas: dónde arranca, cómo entra una petición o un trabajo, dónde se guardan los datos. Con citas.
- main_capabilities: 3 a 6 capacidades concretas (una frase corta cada una, con verbo: "Crea y busca usuarios…"), con cita.
- tech: la tecnología en una línea corta, p. ej. "Go 1.26 · gin · SQLite · Docker" (sin citas).
- start_reading: hasta 5 archivos (ruta dentro del repo, sin el nombre del repo) en orden de lectura, con por qué leerlo (una frase corta, sin cita).
- glossary: hasta 6 términos del dominio que un recién llegado no conoce (deja el término como aparece en el código), con su significado en una frase con cita.
Formato de cita: [%[1]s/ruta/del/archivo:línea]. Nunca inventes rutas ni líneas: usa solo las que aparecen en la ficha o en los fragmentos.`, r)
	return b.String()
}

func orEmpty(cond, s string) string {
	if cond == "" {
		return ""
	}
	return s
}

// GenerateSummary asks the active provider for the summary of one repo
// (cached by version, repo and commit unless force).
func GenerateSummary(ctx context.Context, sel *Selector, cache Cache, w *Workspace, c summary.Card, force bool) (*SummaryAI, error) {
	key := SummaryKey(c.Repo, c.CommitSHA)
	if !force {
		if s := LoadSummary(ctx, cache, c.Repo, c.CommitSHA); s != nil {
			return s, nil
		}
	}
	p, err := sel.Get(ctx)
	if err != nil {
		return nil, err
	}
	raw, err := p.JSON(ctx, summarySystem, summaryPrompt(w, c), summarySchema)
	if err != nil {
		sel.Invalidate()
		return nil, fmt.Errorf("%s: %w", p.Name(), err)
	}
	var rs rawSummary
	if err := json.Unmarshal(raw, &rs); err != nil {
		return nil, fmt.Errorf("%s devolvió un JSON que no cumple el esquema: %w", p.Name(), err)
	}
	s := validateSummary(w, c, rs)
	s.Provider, s.Model, s.GeneratedAt = p.Name(), p.Model(), time.Now().UTC()
	if cache != nil {
		if b, err := json.Marshal(s); err == nil {
			cache.Put(ctx, key, "summary", b)
		}
	}
	return s, nil
}

// validateSummary keeps only citations that exist in the analysis, flags
// sentences left without one and computes the verified ratio.
func validateSummary(w *Workspace, c summary.Card, rs rawSummary) *SummaryAI {
	v := &summaryValidator{w: w, repo: c.Repo}
	s := &SummaryAI{}
	t := &s.Text
	t.Headline = v.sentence(rs.Headline)
	t.WhatItDoes = v.list(rs.WhatItDoes, 4, true)
	t.HowItWorks = v.list(rs.HowItWorks, 4, false)
	t.Capabilities = v.list(rs.Capabilities, 6, false)
	t.Tech = strings.TrimSpace(summary.CiteRe.ReplaceAllString(rs.Tech, ""))
	if t.Tech == "" {
		t.Tech = summary.Tech(c)
	}
	t.StartReading = []summary.Reading{}
	seen := map[string]bool{}
	for _, r := range rs.StartReading {
		p := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(r.Path), c.Repo+"/"), "./")
		cit, ok := ValidateFile(w, c.Repo, p, 0, 0)
		if !ok || seen[cit.Path] || len(t.StartReading) >= summary.MaxReading {
			if !ok {
				v.dropped++
			}
			continue
		}
		seen[cit.Path] = true
		line := 0
		for _, d := range c.StartReading {
			if d.Path == cit.Path {
				line = d.Line
			}
		}
		t.StartReading = append(t.StartReading, summary.Reading{Path: cit.Path, Line: line, Why: strings.TrimSpace(summary.CiteRe.ReplaceAllString(r.Why, ""))})
	}
	if len(t.StartReading) == 0 {
		t.StartReading = c.StartReading
	}
	t.Glossary = []summary.GlossaryItem{}
	for _, g := range rs.Glossary {
		if strings.TrimSpace(g.Term) == "" || len(t.Glossary) >= summary.MaxGlossary {
			continue
		}
		m := v.sentence(g.Meaning)
		t.Glossary = append(t.Glossary, summary.GlossaryItem{Term: strings.TrimSpace(g.Term), Meaning: m.Text, Verified: m.Verified, Citations: m.Citations})
	}
	s.Dropped = v.dropped
	if v.total > 0 {
		s.VerifiedRatio = math.Round(float64(v.verified)*100/float64(v.total)) / 100
	}
	return s
}

type summaryValidator struct {
	w                        *Workspace
	repo                     string
	total, verified, dropped int
}

// list validates each item; what_it_does items with several sentences are
// split so each sentence is judged on its own.
func (v *summaryValidator) list(items []string, n int, split bool) []summary.Sentence {
	out := []summary.Sentence{}
	for _, it := range items {
		parts := []string{it}
		if split {
			parts = splitSentences(it)
		}
		for _, p := range parts {
			if s := v.sentence(p); s.Text != "" && len(out) < n {
				out = append(out, s)
			}
		}
	}
	return out
}

// sentence validates the citations of a text: invalid markers are removed,
// valid ones normalized (full path); every sub-sentence needs one.
func (v *summaryValidator) sentence(text string) summary.Sentence {
	text = strings.TrimSpace(text)
	s := summary.Sentence{Citations: []summary.Cite{}}
	if text == "" {
		return s
	}
	allOK := true
	var parts []string
	for _, sub := range splitSentences(text) {
		has := false
		sub = summary.CiteRe.ReplaceAllStringFunc(sub, func(m string) string {
			g := summary.CiteRe.FindStringSubmatch(m)
			c, ok := v.resolve(g[1], g[2], atoi(g[3]), atoi(g[4]))
			if !ok {
				v.dropped++
				return ""
			}
			has = true
			s.Citations = append(s.Citations, summary.Cite{Repo: c.Repo, Path: c.Path, LineStart: c.LineStart, LineEnd: lineEndOf(c, g[4])})
			marker := fmt.Sprintf("[%s/%s:%d", c.Repo, c.Path, c.LineStart)
			if g[4] != "" && c.LineEnd > c.LineStart {
				marker += fmt.Sprintf("-%d", c.LineEnd)
			}
			return marker + "]"
		})
		sub = tidy(sub)
		if sub == "" {
			continue
		}
		v.total++
		if has {
			v.verified++
		} else {
			allOK = false
		}
		parts = append(parts, sub)
	}
	s.Text = strings.Join(parts, " ")
	s.Verified = allOK && len(s.Citations) > 0
	return s
}

func lineEndOf(c Citation, end string) int {
	if end == "" || c.LineEnd <= c.LineStart {
		return 0
	}
	return c.LineEnd
}

// resolve accepts [repo/path:line] of the summarized repo and, when the
// model forgot the repo, [path:line] read as a path of that repo.
func (v *summaryValidator) resolve(repo, p string, start, end int) (Citation, bool) {
	// Only the summarized repo: a summary is shown to whoever sees that
	// repo, so it must not quote others.
	if c, ok := ValidateFile(v.w, v.repo, p, start, end); ok && start > 0 && repo == v.repo {
		return c, true
	}
	if repo != v.repo {
		if c, ok := ValidateFile(v.w, v.repo, path.Join(repo, p), start, end); ok && start > 0 {
			return c, true
		}
	}
	return Citation{}, false
}

// tidy removes the blanks and punctuation left by dropped markers.
func tidy(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	for _, x := range [][2]string{{" .", "."}, {" ,", ","}, {" ;", ";"}, {"( )", ""}, {"()", ""}, {" )", ")"}} {
		s = strings.ReplaceAll(s, x[0], x[1])
	}
	return strings.TrimSpace(s)
}

// splitSentences splits on ". " / "! " / "? " outside [citations] and
// `code`, keeping the citation that follows a period with its sentence.
func splitSentences(s string) []string {
	var out []string
	depth, inCode := 0, false
	start := 0
	rs := []rune(s)
	openAt := 0
	for i := 0; i < len(rs); i++ {
		switch rs[i] {
		case '[':
			if depth == 0 {
				openAt = i
			}
			depth++
		case ']':
			if depth > 0 {
				depth--
			}
			// "… hace C. [r/b.go:2] Luego …": the citation closes the sentence.
			if depth == 0 && !inCode {
				before := strings.TrimRight(string(rs[start:openAt]), " ")
				j := i + 1
				for j < len(rs) && rs[j] == ' ' {
					j++
				}
				ends := strings.HasSuffix(before, ".") || strings.HasSuffix(before, "!") || strings.HasSuffix(before, "?")
				if ends && j > i+1 && j < len(rs) && (unicode.IsUpper(rs[j]) || rs[j] == '¿' || rs[j] == '¡') {
					out = append(out, strings.TrimSpace(string(rs[start:i+1])))
					start = j
				}
			}
		case '`':
			inCode = !inCode
		case '.', '!', '?':
			if depth > 0 || inCode || i+1 >= len(rs) || rs[i+1] != ' ' {
				continue
			}
			// "p. ej." / "e.g." and decimals are not sentence ends.
			j := i + 1
			for j < len(rs) && rs[j] == ' ' {
				j++
			}
			if j < len(rs) && rs[j] == '[' {
				continue // the citation belongs to this sentence
			}
			if j >= len(rs) || !startsSentence(rs[j]) || abbrev(rs[:i+1]) {
				continue
			}
			out = append(out, strings.TrimSpace(string(rs[start:i+1])))
			start = j
		}
	}
	if rest := strings.TrimSpace(string(rs[start:])); rest != "" {
		out = append(out, rest)
	}
	return out
}

func startsSentence(r rune) bool { return unicode.IsUpper(r) || r == '¿' || r == '¡' || r == '`' }

func abbrev(prev []rune) bool {
	s := strings.ToLower(string(prev))
	for _, a := range []string{"p. ej.", "ej.", "e.g.", "i.e.", "etc.", "vs.", "aprox.", "núm."} {
		if strings.HasSuffix(s, a) {
			return true
		}
	}
	return false
}

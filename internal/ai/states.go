package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/states"
	"github.com/arturoeanton/repo-atlas/internal/analysis/summary"
	"github.com/arturoeanton/repo-atlas/internal/analysis/symbols"
)

// AI completion of the «Estados» view. The deterministic detector finds
// declared enums and lifecycles written in SQL. What it cannot follow — a
// state written as a literal in code («p.State = "failed"»), or an UPDATE
// whose new state is a parameter — is sent here, only those files (a window
// around the writes) with numbered lines. Every transition the model returns
// is verified against the sources (states.VerifyAI) and marked «IA».

// Budget of the completion prompt.
const (
	StatesAIMaxFiles      = 12
	StatesAIMaxFileLines  = 220
	StatesAIMaxTotalLines = 2000
	StatesAIMaxAnswer     = 1 << 20
)

// ErrNoStateGaps means every state write the code has is already covered.
var ErrNoStateGaps = errors.New("no quedan escrituras de estado sin cubrir: no hay nada que completar con IA")

// A write of a state literal in code: «x.status = "paid"», «State: "failed"»,
// «if p.State != "pending"». HTTP-ish names (readyState, statusText) and
// response bodies ({"status": "success"}) are not lifecycles.
var (
	codeStateRe = regexp.MustCompile(`(?i)(?:^|[^\w])(?:[\w\])]+\.)?(status|state|phase|stage|estado|fase)\s*(?:=|==|===|!=|!==|:)\s*["'][A-Za-z][\w\- ]{0,39}["']`)
	notStateRe  = regexp.MustCompile(`(?i)(readystate|statustext|http_?status|status_?code|["'](status|state)["']\s*:\s*["'](success|ok|error|fail)["'])`)
	// SQL filters inside query strings («AND t.status = 'ACTIVE'», «WHERE
	// status IN …»): reads, not lifecycle writes (SQL writes are the detector's).
	sqlFilterRe  = regexp.MustCompile(`(?i)\b(where|and|or|when|filter|on|having|select|count)\b[\s(]+(?:[\w]+\.)?(?:\w*_)?(status|state|phase|stage|estado|fase)\s*(=|<>|!=|\bin\b)`)
	stateWriteRe = regexp.MustCompile(`(?i)(status|state|phase|stage|estado|fase)\s*(?:=|:)\s*["']`)
)

// StateGap is one file region the AI reads.
type StateGap struct {
	Repo, Path string
	From, To   int
	Why        string
	Signals    int
}

// StatesAIKey caches the completion by pipeline version and analyzed SHAs.
func StatesAIKey(w *Workspace) string {
	return CacheKey("states-ai", &Workspace{Result: w.Result}, "states-ai")
}

// LoadStatesAI returns the cached completion, or nil.
func LoadStatesAI(ctx context.Context, cache Cache, w *Workspace) *states.AIPatch {
	if cache == nil || w == nil || w.Result == nil {
		return nil
	}
	b, ok := cache.Get(ctx, StatesAIKey(w))
	if !ok {
		return nil
	}
	var p states.AIPatch
	if json.Unmarshal(b, &p) != nil {
		return nil
	}
	return &p
}

// MergedMachines returns, per repo, its machines with the cached AI
// completion applied.
func MergedMachines(ctx context.Context, cache Cache, w *Workspace) map[string][]model.StateMachine {
	out := map[string][]model.StateMachine{}
	p := LoadStatesAI(ctx, cache, w)
	for _, r := range w.Result.Repos {
		ms := r.StateMachines
		if p != nil {
			ms = states.ApplyAI(r.Repo.Name, ms, p, r.Facts, p.Provider, p.Model)
		}
		out[r.Repo.Name] = ms
	}
	return out
}

// StateGaps lists the regions with state writes no machine explains, best first.
func StateGaps(w *Workspace) []StateGap {
	var gaps []StateGap
	for _, r := range w.Result.Repos {
		repo := r.Repo.Name
		if !w.visible(repo) {
			continue
		}
		src := w.Result.Sources[repo]
		covered := map[string]bool{}
		for _, sm := range r.StateMachines {
			for _, t := range sm.Transitions {
				covered[fmt.Sprintf("%s:%d", t.Evidence.Path, t.Evidence.Line)] = true
			}
		}
		funcs := map[string][]model.Function{}
		for _, f := range r.Facts.Functions {
			funcs[f.Path] = append(funcs[f.Path], f)
		}
		// UPDATE … SET status = $1: the function and where it is called.
		for _, sm := range r.StateMachines {
			for _, d := range sm.Dynamic {
				from, to := d.Line-30, d.Line+10
				var fn *model.Function
				for i, f := range funcs[d.Path] {
					if f.Start <= d.Line && d.Line <= f.End && (fn == nil || f.End-f.Start < fn.End-fn.Start) {
						fn = &funcs[d.Path][i]
					}
				}
				if fn != nil {
					from, to = fn.Start, fn.End
				}
				gaps = append(gaps, StateGap{Repo: repo, Path: d.Path, From: from, To: to, Signals: 3, Why: "escribe " + sm.Name + " con un valor que llega por parámetro"})
				if fn == nil {
					continue
				}
				n := 0
				for _, c := range r.Facts.Calls {
					if c.Name != fn.Name || n >= 2 || c.Path == d.Path && c.Line >= fn.Start && c.Line <= fn.End {
						continue
					}
					n++
					gaps = append(gaps, StateGap{Repo: repo, Path: c.Path, From: c.Line - 25, To: c.Line + 8, Signals: 2, Why: "llama a " + fn.Name + " (¿con qué estado?)"})
				}
			}
		}
		paths := make([]string, 0, len(src))
		for p := range src {
			paths = append(paths, p)
		}
		sort.Strings(paths)
		for _, p := range paths {
			if symbols.LangKeyForPath(p) == "" || symbols.IsTestPath(p) || summary.Vendored(p, nil) {
				continue
			}
			text := string(src[p])
			if !stateWriteRe.MatchString(text) && !strings.Contains(strings.ToLower(text), "state") {
				continue
			}
			var hits []int
			writes := 0
			for i, ln := range strings.Split(text, "\n") {
				if len(ln) > 400 || !codeStateRe.MatchString(ln) || notStateRe.MatchString(ln) || sqlFilterRe.MatchString(ln) || covered[fmt.Sprintf("%s:%d", p, i+1)] {
					continue
				}
				hits = append(hits, i+1)
				if stateWriteRe.MatchString(ln) {
					writes++
				}
			}
			// A lifecycle needs at least one write and something else (another
			// write or a comparison).
			if writes == 0 || len(hits) < 2 {
				continue
			}
			gaps = append(gaps, StateGap{Repo: repo, Path: p, From: hits[0] - 25, To: hits[len(hits)-1] + 10, Signals: len(hits), Why: fmt.Sprintf("%d escrituras o comparaciones de estado sin máquina", len(hits))})
		}
	}
	sort.SliceStable(gaps, func(i, j int) bool { return gaps[i].Signals > gaps[j].Signals })
	return gaps
}

// selectStateFiles clamps the gaps to the budget (one region per file).
func selectStateFiles(w *Workspace) []StateGap {
	var out []StateGap
	total := 0
	seen := map[string]int{}
	for _, g := range StateGaps(w) {
		lines := strings.Count(string(w.Result.Sources[g.Repo][g.Path]), "\n") + 1
		g.From, g.To = max(1, g.From), min(lines, g.To)
		if g.To-g.From+1 > StatesAIMaxFileLines {
			g.To = g.From + StatesAIMaxFileLines - 1
		}
		key := g.Repo + "/" + g.Path
		if i, ok := seen[key]; ok { // widen the region already chosen
			o := &out[i]
			from, to := min(o.From, g.From), max(o.To, g.To)
			if to-from+1 <= StatesAIMaxFileLines && total+(to-from)-(o.To-o.From) <= StatesAIMaxTotalLines {
				total += (to - from) - (o.To - o.From)
				o.From, o.To, o.Why = from, to, o.Why+"; "+g.Why
			}
			continue
		}
		n := g.To - g.From + 1
		if len(out) >= StatesAIMaxFiles || total+n > StatesAIMaxTotalLines {
			continue
		}
		seen[key] = len(out)
		total += n
		out = append(out, g)
	}
	return out
}

var stateRefSchema = map[string]any{"type": "object", "properties": map[string]any{"repo": map[string]any{"type": "string"}, "path": map[string]any{"type": "string"}, "line": map[string]any{"type": "integer"}}, "required": []string{"repo", "path", "line"}}

var statesSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"machines": map[string]any{"type": "array", "items": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"entity":  map[string]any{"type": "string"},
				"field":   map[string]any{"type": "string"},
				"repo":    map[string]any{"type": "string"},
				"initial": map[string]any{"type": "string"},
				"transitions": map[string]any{"type": "array", "items": map[string]any{
					"type": "object",
					"properties": map[string]any{
						"from": map[string]any{"type": "string"}, "to": map[string]any{"type": "string"},
						"evidence": stateRefSchema, "guard": stateRefSchema, "note": map[string]any{"type": "string"},
					},
					"required": []string{"from", "to", "evidence"},
				}},
			},
			"required": []string{"entity", "field", "repo", "transitions"},
		}},
	},
	"required": []string{"machines"},
}

const statesSystem = `Eres un experto en ciclos de vida de entidades (máquinas de estado) en código de backend y frontend. Lees SOLO el código que se te da y extraes transiciones de estado reales: una línea que escribe un estado nuevo en un campo o columna (status, state, phase…). Nunca inventas estados ni transiciones: cada una cita la línea exacta que escribe el estado destino. Si el código no comprueba el estado anterior antes de escribir, el origen es "*".`

func statesPrompt(w *Workspace, files []StateGap) string {
	var b strings.Builder
	b.WriteString("# Máquinas de estado ya detectadas (si encuentras más transiciones de ellas, usa la misma entity y field)\n")
	n := 0
	for _, r := range w.Result.Repos {
		if !w.visible(r.Repo.Name) {
			continue
		}
		for _, sm := range r.StateMachines {
			var ss []string
			for _, s := range sm.States {
				ss = append(ss, s.Name)
			}
			entity, field := sm.Entity, "estado"
			if sm.Source == "sql" {
				if i := strings.LastIndexByte(sm.Name, '.'); i > 0 {
					entity, field = sm.Name[:i], sm.Name[i+1:]
				}
			}
			fmt.Fprintf(&b, "- repo=%s entity=%s field=%s: %s\n", r.Repo.Name, entity, field, orDash(ss))
			n++
		}
	}
	if n == 0 {
		b.WriteString("(ninguna)\n")
	}
	var files_ strings.Builder
	for _, f := range files {
		lines := strings.Split(string(w.Result.Sources[f.Repo][f.Path]), "\n")
		fmt.Fprintf(&files_, "\n## repo=%s path=%s (%s)\n", f.Repo, f.Path, f.Why)
		var code strings.Builder
		for i := f.From; i <= f.To && i <= len(lines); i++ {
			fmt.Fprintf(&code, "%d| %s\n", i, lines[i-1])
		}
		files_.WriteString(codeBlock(code.String()))
	}
	b.WriteString("\n# Código con escrituras de estado que el análisis determinista no explicó (líneas numeradas)\n")
	b.WriteString(toolEnvelope("codigo", files_.String()))
	b.WriteString(`

# Tarea
Devuelve un objeto JSON {machines: [...]}. Cada máquina: entity (la tabla, clase o tipo que tiene el estado; usa el nombre real del código), field (el campo o columna), repo, initial (el estado con que nace, solo si el código lo muestra) y transitions.
Cada transición: from (estado anterior; "*" si el código no lo comprueba), to (estado nuevo, escrito exactamente como en el código), evidence {repo, path, line} = la línea que escribe "to", guard {repo, path, line} = la línea que comprueba "from" (obligatoria si from no es "*"), note (una frase: qué la dispara).
Si el código escribe una constante (core.TenantActive), puedes devolver el nombre de la constante: se resuelve a su valor.
Reglas: solo estados de ciclo de vida (no códigos HTTP ni respuestas como {"status": "ok"}); usa exactamente los repo y path de los encabezados y los números de la izquierda; si no hay transiciones reales devuelve {"machines": []}.`)
	return b.String()
}

// CompleteStates asks the active provider to complete the state machines and
// caches the verified patch. A cached completion is returned as is.
func CompleteStates(ctx context.Context, sel *Selector, cache Cache, w *Workspace) (*states.AIPatch, error) {
	if p := LoadStatesAI(ctx, cache, w); p != nil {
		return p, nil
	}
	files := selectStateFiles(w)
	if len(files) == 0 {
		return nil, ErrNoStateGaps
	}
	p, err := sel.Get(ctx)
	if err != nil {
		return nil, err
	}
	raw, err := p.JSON(ctx, statesSystem, statesPrompt(w, files), statesSchema)
	if err != nil {
		sel.Invalidate()
		return nil, fmt.Errorf("%s: %w", p.Name(), err)
	}
	if len(raw) > StatesAIMaxAnswer {
		return nil, fmt.Errorf("%s devolvió una respuesta demasiado grande (%d bytes)", p.Name(), len(raw))
	}
	var prop states.AIProposal
	if err := json.Unmarshal(raw, &prop); err != nil {
		return nil, fmt.Errorf("%s devolvió un JSON que no cumple el esquema: %w", p.Name(), err)
	}
	scope := states.AIScope{}
	for _, f := range files {
		scope[f.Repo+"/"+f.Path] = [2]int{f.From, f.To}
	}
	consts := states.Consts{}
	for _, r := range w.Result.Repos {
		consts[r.Repo.Name] = states.ConstsOf(r.Facts.Consts)
	}
	patch := states.VerifyAI(prop, w.Result.Sources, scope, consts)
	patch.Provider, patch.Model, patch.GeneratedAt = p.Name(), p.Model(), time.Now().UTC()
	if cache != nil {
		if b, err := json.Marshal(patch); err == nil {
			cache.Put(ctx, StatesAIKey(w), "states-ai", b)
		}
	}
	return &patch, nil
}

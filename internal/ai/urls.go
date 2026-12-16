package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/arturoeanton/repo-atlas/internal/analysis/flows"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/summary"
	"github.com/arturoeanton/repo-atlas/internal/analysis/symbols"
)

// AI completion of the «Secuencia» view: HTTP calls whose URL is built from
// a variable («base + "/v1/messages"», «c.baseURL»). The detector draws them
// as «API externa (URL dinámica)». The model reads the call and the lines
// where that variable is defined, and must cite a line that literally holds
// the URL or the environment variable it comes from; otherwise it is dropped.

const (
	URLAIMaxGaps       = 16
	URLAIMaxTotalLines = 2000
	URLAIMaxAnswer     = 512 << 10
)

// ErrNoURLGaps means every HTTP call has a known host.
var ErrNoURLGaps = errors.New("todas las llamadas HTTP tienen la URL resuelta: no hay nada que completar con IA")

// URLGap is one unresolved base of HTTP calls in a file.
type URLGap struct {
	Repo, Path, Base string
	Lines            []int // call sites
	Routes           []string
	regions          [][2]int
}

// URLTarget is a resolved base (cached, verified).
type URLTarget struct {
	Repo  string `json:"repo"`
	Path  string `json:"path"`
	Base  string `json:"base"`
	Kind  string `json:"kind"`  // url | env
	Value string `json:"value"` // https://api.x.com | MP_BASE_URL
	Label string `json:"label"` // api.x.com | $MP_BASE_URL
	Note  string `json:"note,omitempty"`
	// Evidence is the line that holds Value.
	Evidence model.Evidence `json:"evidence"`
}

// URLPatch is the verified completion.
type URLPatch struct {
	Targets     []URLTarget `json:"targets"`
	Rejected    int         `json:"rejected"`
	Provider    string      `json:"provider"`
	Model       string      `json:"model,omitempty"`
	GeneratedAt time.Time   `json:"generated_at"`
}

func urlGapKey(repo, path, base string) string { return repo + "\x00" + path + "\x00" + base }

// URLAIKey caches the completion by pipeline version and analyzed SHAs.
func URLAIKey(w *Workspace) string {
	return CacheKey("urls-ai", &Workspace{Result: w.Result}, "urls-ai")
}

// LoadURLAI returns the cached completion, or nil.
func LoadURLAI(ctx context.Context, cache Cache, w *Workspace) *URLPatch {
	if cache == nil || w == nil || w.Result == nil {
		return nil
	}
	b, ok := cache.Get(ctx, URLAIKey(w))
	if !ok {
		return nil
	}
	var p URLPatch
	if json.Unmarshal(b, &p) != nil {
		return nil
	}
	return &p
}

var identRe = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*$`)

func summaryVendored(p string) bool { return summary.Vendored(p, nil) }

// URLGaps lists the unresolved HTTP bases, most used first.
func URLGaps(w *Workspace) []URLGap {
	byKey := map[string]*URLGap{}
	var order []string
	for _, r := range w.Result.Repos {
		if !w.visible(r.Repo.Name) {
			continue
		}
		for _, o := range r.Outbounds {
			if o.Kind != "http" || o.Host != "" || o.BaseRef == "" {
				continue
			}
			k := urlGapKey(r.Repo.Name, o.Evidence.Path, o.BaseRef)
			g := byKey[k]
			if g == nil {
				g = &URLGap{Repo: r.Repo.Name, Path: o.Evidence.Path, Base: o.BaseRef}
				byKey[k] = g
				order = append(order, k)
			}
			g.Lines = append(g.Lines, o.Evidence.Line)
			if len(g.Routes) < 4 && o.Route != "" {
				g.Routes = append(g.Routes, strings.TrimSpace(o.Method+" "+o.Route))
			}
		}
	}
	out := make([]URLGap, 0, len(order))
	for _, k := range order {
		out = append(out, *byKey[k])
	}
	sort.SliceStable(out, func(i, j int) bool { return len(out[i].Lines) > len(out[j].Lines) })
	return out
}

// regionsFor: the function around each call (or ±25 lines), plus up to three
// places in the repo where the base identifier is assigned or declared.
func regionsFor(w *Workspace, r *model.RepoResult, g URLGap) [][2]int {
	src := w.Result.Sources[g.Repo][g.Path]
	n := strings.Count(string(src), "\n") + 1
	var regs [][2]int
	for _, ln := range g.Lines {
		from, to := ln-25, ln+5
		for _, f := range r.Facts.Functions {
			if f.Path == g.Path && f.Start <= ln && ln <= f.End && f.End-f.Start < 120 {
				from, to = f.Start, f.End
			}
		}
		regs = append(regs, [2]int{max(1, from), min(n, to)})
	}
	return regs
}

// baseIdents names what the URL of a call is built from: the identifier of
// BaseRef («c.baseURL» → baseURL), or, when the detector could not name it
// («?»), the identifier or call before «+ "/path"» on the call line
// («c.base()+"/preapproval"» → base).
func baseIdents(w *Workspace, g URLGap) []string {
	if id := identRe.FindString(g.Base); id != "" && len(id) >= 3 {
		return []string{id}
	}
	lines := strings.Split(string(w.Result.Sources[g.Repo][g.Path]), "\n")
	var out []string
	seen := map[string]bool{}
	for _, ln := range g.Lines {
		if ln < 1 || ln > len(lines) {
			continue
		}
		for _, m := range concatBaseRe.FindAllStringSubmatch(lines[ln-1], -1) {
			if !seen[m[1]] && len(m[1]) >= 3 {
				seen[m[1]] = true
				out = append(out, m[1])
			}
		}
	}
	return out
}

var (
	concatBaseRe = regexp.MustCompile("([A-Za-z_][A-Za-z0-9_]*)\\s*(?:\\(\\))?\\s*\\+\\s*[\"'`]")
	// Identifiers on the right side worth a second hop: they name a URL.
	urlishRe  = regexp.MustCompile(`(?i)[A-Za-z_]*(url|base|host|endpoint|addr|server)[A-Za-z0-9_]*`)
	literalRe = regexp.MustCompile("[\"'`](https?://[^\"'`\\s]+)[\"'`]")
)

// definitionSites finds where the base gets its value, in any file of the
// repo («base := …», «baseURL = …», «BaseURL: …», «func (c) base()»), then
// one more hop through the URL-like names those lines use
// («normalizeBaseURL(profile.BaseURL)» → «BaseURL: "https://…"»).
func definitionSites(w *Workspace, g URLGap, limit int) []URLGap {
	ids := baseIdents(w, g)
	if len(ids) == 0 {
		return nil
	}
	paths := make([]string, 0)
	for p := range w.Result.Sources[g.Repo] {
		if !summaryVendored(p) && !symbols.IsTestPath(p) {
			paths = append(paths, p)
		}
	}
	sort.Slice(paths, func(i, j int) bool { // the call's own file first
		if (paths[i] == g.Path) != (paths[j] == g.Path) {
			return paths[i] == g.Path
		}
		return paths[i] < paths[j]
	})
	var out []URLGap
	seen := map[string]bool{}
	budget := limit
	find := func(id string, literalOnly bool) []string {
		limit := budget
		assign := regexp.MustCompile(`\b` + regexp.QuoteMeta(id) + `\b\s*(?:,\s*\w+\s*)?(:=|=|:|\s+string\s*=)`)
		fn := regexp.MustCompile(`\bfunc\s*(?:\([^)]*\)\s*)?` + regexp.QuoteMeta(id) + `\s*\(|\bdef\s+` + regexp.QuoteMeta(id) + `\s*\(|\b` + regexp.QuoteMeta(id) + `\s*\([^)]*\)\s*\{`)
		var rhs []string
		for _, p := range paths {
			// A name defined in the call's own file is local to it: other
			// files' «base := …» are other variables.
			if len(out) >= limit || (!literalOnly && p != g.Path && len(rhs) > 0) {
				break
			}
			lines := strings.Split(string(w.Result.Sources[g.Repo][p]), "\n")
			for i, l := range lines {
				if len(out) >= limit {
					break
				}
				if len(l) > 300 {
					continue
				}
				isFn := fn.MatchString(l)
				if !isFn && !assign.MatchString(l) {
					continue
				}
				if literalOnly && !isFn && !literalRe.MatchString(l) {
					continue
				}
				k := fmt.Sprintf("%s:%d", p, i/8)
				if seen[k] {
					continue
				}
				seen[k] = true
				// A function: its body and the lines above it (constants it returns).
				from, to := i+1-6, i+1+6
				if isFn {
					from, to = i+1-12, i+1+12
				}
				out = append(out, URLGap{Repo: g.Repo, Path: p, regions: [][2]int{{max(1, from), min(len(lines), to)}}})
				if _, r, ok := strings.Cut(l, "="); ok {
					rhs = append(rhs, r)
				} else if _, r, ok := strings.Cut(l, ":"); ok {
					rhs = append(rhs, r)
				}
			}
		}
		return rhs
	}
	var hop []string
	for _, id := range ids {
		hop = append(hop, find(id, false)...)
	}
	// Second hop: URL-like names used to compute the base, only where they
	// get a literal URL (defaults, config structs).
	next := map[string]bool{}
	budget = len(out) + limit // the second hop has its own share
	for _, r := range hop {
		for _, m := range urlishRe.FindAllString(r, -1) {
			if len(m) >= 4 && !next[m] && !contains(ids, m) {
				next[m] = true
				find(m, true)
			}
		}
	}
	return out
}

func contains(xs []string, x string) bool {
	for _, y := range xs {
		if y == x {
			return true
		}
	}
	return false
}

type urlFile struct {
	repo, path string
	from, to   int
}

func mergeRegions(files []urlFile) []urlFile {
	sort.Slice(files, func(i, j int) bool {
		if files[i].repo+files[i].path != files[j].repo+files[j].path {
			return files[i].repo+files[i].path < files[j].repo+files[j].path
		}
		return files[i].from < files[j].from
	})
	var out []urlFile
	for _, f := range files {
		if k := len(out) - 1; k >= 0 && out[k].repo == f.repo && out[k].path == f.path && f.from <= out[k].to+3 {
			out[k].to = max(out[k].to, f.to)
			continue
		}
		out = append(out, f)
	}
	return out
}

func selectURLGaps(w *Workspace) ([]URLGap, []urlFile) {
	repos := map[string]*model.RepoResult{}
	for i := range w.Result.Repos {
		repos[w.Result.Repos[i].Repo.Name] = &w.Result.Repos[i]
	}
	var gaps []URLGap
	var files []urlFile
	total := 0
	for _, g := range URLGaps(w) {
		if len(gaps) >= URLAIMaxGaps {
			break
		}
		var add []urlFile
		for _, rg := range regionsFor(w, repos[g.Repo], g) {
			add = append(add, urlFile{g.Repo, g.Path, rg[0], rg[1]})
		}
		for _, d := range definitionSites(w, g, 6) {
			add = append(add, urlFile{d.Repo, d.Path, d.regions[0][0], d.regions[0][1]})
		}
		n := 0
		for _, f := range add {
			n += f.to - f.from + 1
		}
		if total+n > URLAIMaxTotalLines {
			continue
		}
		total += n
		gaps = append(gaps, g)
		files = append(files, add...)
	}
	return gaps, mergeRegions(files)
}

var urlSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"targets": map[string]any{"type": "array", "items": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"repo": map[string]any{"type": "string"}, "path": map[string]any{"type": "string"}, "base": map[string]any{"type": "string"},
				"kind":     map[string]any{"type": "string", "enum": []string{"url", "env"}},
				"value":    map[string]any{"type": "string"},
				"note":     map[string]any{"type": "string"},
				"evidence": stateRefSchema,
			},
			"required": []string{"repo", "path", "base", "kind", "value", "evidence"},
		}},
	},
	"required": []string{"targets"},
}

const urlSystem = `Eres un experto en integraciones HTTP. Para cada llamada HTTP cuya URL se arma con una variable, encuentras en el código que se te da de dónde sale esa variable: una URL literal (https://api.ejemplo.com) o una variable de entorno (EJEMPLO_URL). Nunca adivinas: citas la línea exacta que contiene esa URL o ese nombre de variable de entorno. Si el código mostrado no lo dice, no devuelves nada para esa llamada.`

func urlPrompt(w *Workspace, gaps []URLGap, files []urlFile) string {
	var b strings.Builder
	b.WriteString("# Llamadas HTTP con URL dinámica (repo, archivo, variable base, rutas)\n")
	for _, g := range gaps {
		fmt.Fprintf(&b, "- repo=%s path=%s base=%s líneas %v: %s\n", g.Repo, g.Path, g.Base, g.Lines, strings.Join(g.Routes, ", "))
	}
	var code strings.Builder
	for _, f := range files {
		lines := strings.Split(string(w.Result.Sources[f.repo][f.path]), "\n")
		fmt.Fprintf(&code, "\n## repo=%s path=%s\n", f.repo, f.path)
		var c strings.Builder
		for i := f.from; i <= f.to && i <= len(lines); i++ {
			fmt.Fprintf(&c, "%d| %s\n", i, lines[i-1])
		}
		code.WriteString(codeBlock(c.String()))
	}
	b.WriteString("\n# Código (líneas numeradas)\n")
	b.WriteString(toolEnvelope("codigo", code.String()))
	b.WriteString(`

# Tarea
Devuelve {targets: [...]}, uno por llamada que puedas resolver: repo, path y base exactamente como en la lista; kind "url" si la base es una URL literal o "env" si sale de una variable de entorno; value = la URL (con esquema y host) o el nombre de la variable de entorno, copiado tal cual del código; evidence {repo, path, line} = la línea que contiene ese value; note = una frase (p. ej. "por defecto si OLLAMA_URL está vacía").
Si la base admite varias URLs (configurable por el usuario, una por proveedor…), devuelve la variable de entorno o la URL por defecto que el código muestra, y dilo en note. No incluyas llamadas que no puedas resolver con el código mostrado.`)
	return b.String()
}

var envNameRe = regexp.MustCompile(`^[A-Z][A-Z0-9_]{2,80}$`)

// verifyURLs keeps the targets of a known gap whose evidence line (shown to
// the model) literally contains the value.
func verifyURLs(prop URLPatch, gaps []URLGap, files []urlFile, sources map[string]map[string][]byte) URLPatch {
	known := map[string]bool{}
	for _, g := range gaps {
		known[urlGapKey(g.Repo, g.Path, g.Base)] = true
	}
	inScope := func(repo, path string, line int) bool {
		for _, f := range files {
			if f.repo == repo && f.path == path && line >= f.from && line <= f.to {
				return true
			}
		}
		return false
	}
	var out URLPatch
	seen := map[string]bool{}
	for _, t := range prop.Targets {
		k := urlGapKey(t.Repo, t.Path, t.Base)
		t.Value = strings.TrimSpace(t.Value)
		if t.Evidence.Repo == "" {
			t.Evidence.Repo = t.Repo
		}
		ev := t.Evidence
		ok := known[k] && !seen[k] && inScope(ev.Repo, ev.Path, ev.Line)
		if ok {
			lines := strings.Split(string(sources[ev.Repo][ev.Path]), "\n")
			ok = ev.Line >= 1 && ev.Line <= len(lines) && t.Value != "" && strings.Contains(lines[ev.Line-1], t.Value)
			if ok {
				ev.Snippet = strings.TrimSpace(lines[ev.Line-1])
			}
		}
		switch {
		case !ok:
		case t.Kind == "url":
			u, err := url.Parse(t.Value)
			ok = err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
			if ok {
				t.Label = u.Host
			}
		case t.Kind == "env":
			ok = envNameRe.MatchString(t.Value)
			t.Label = "$" + t.Value
		default:
			ok = false
		}
		if !ok {
			out.Rejected++
			continue
		}
		if len(t.Note) > 200 {
			t.Note = t.Note[:200]
		}
		if len(ev.Snippet) > 200 {
			ev.Snippet = ev.Snippet[:200]
		}
		t.Evidence = model.Evidence{Repo: ev.Repo, Path: ev.Path, Line: ev.Line, Snippet: ev.Snippet}
		seen[k] = true
		out.Targets = append(out.Targets, t)
	}
	return out
}

// CompleteURLs asks the provider to resolve the dynamic URLs and caches the
// verified result.
func CompleteURLs(ctx context.Context, sel *Selector, cache Cache, w *Workspace) (*URLPatch, error) {
	if p := LoadURLAI(ctx, cache, w); p != nil {
		return p, nil
	}
	gaps, files := selectURLGaps(w)
	if len(gaps) == 0 {
		return nil, ErrNoURLGaps
	}
	p, err := sel.Get(ctx)
	if err != nil {
		return nil, err
	}
	raw, err := p.JSON(ctx, urlSystem, urlPrompt(w, gaps, files), urlSchema)
	if err != nil {
		sel.Invalidate()
		return nil, fmt.Errorf("%s: %w", p.Name(), err)
	}
	if len(raw) > URLAIMaxAnswer {
		return nil, fmt.Errorf("%s devolvió una respuesta demasiado grande (%d bytes)", p.Name(), len(raw))
	}
	var prop URLPatch
	if err := json.Unmarshal(raw, &prop); err != nil {
		return nil, fmt.Errorf("%s devolvió un JSON que no cumple el esquema: %w", p.Name(), err)
	}
	patch := verifyURLs(prop, gaps, files, w.Result.Sources)
	patch.Provider, patch.Model, patch.GeneratedAt = p.Name(), p.Model(), time.Now().UTC()
	if cache != nil {
		if b, err := json.Marshal(patch); err == nil {
			cache.Put(ctx, URLAIKey(w), "urls-ai", b)
		}
	}
	return &patch, nil
}

// ApplyURLs relabels the «URL dinámica» participants of a flow whose calls
// were resolved: each resolved target becomes its own participant (marked
// AI, with the evidence), and the steps of those calls point to it.
func ApplyURLs(f flows.Flow, p *URLPatch, outbounds map[string][]model.Outbound) flows.Flow {
	if p == nil || len(p.Targets) == 0 {
		return f
	}
	byLoc := map[string]URLTarget{} // repo|path|line of the call -> target
	targets := map[string]URLTarget{}
	for _, t := range p.Targets {
		targets[urlGapKey(t.Repo, t.Path, t.Base)] = t
	}
	for repo, os := range outbounds {
		for _, o := range os {
			if t, ok := targets[urlGapKey(repo, o.Evidence.Path, o.BaseRef)]; ok && o.Host == "" {
				byLoc[fmt.Sprintf("%s|%s|%d", repo, o.Evidence.Path, o.Evidence.Line)] = t
			}
		}
	}
	if len(byLoc) == 0 {
		return f
	}
	parts := append([]flows.Participant(nil), f.Participants...)
	steps := append([]flows.Step(nil), f.Steps...)
	have := map[string]bool{}
	for _, x := range parts {
		have[x.ID] = true
	}
	changed := false
	for i, s := range steps {
		t, ok := byLoc[fmt.Sprintf("%s|%s|%d", s.Evidence.Repo, s.Evidence.Path, s.Evidence.Line)]
		if !ok || (!strings.HasPrefix(s.To, "ext:") && !strings.HasPrefix(s.From, "ext:")) {
			continue
		}
		id := "ext:ai:" + t.Label
		if !have[id] {
			ev := t.Evidence
			sub := "API externa · inferida por IA de `" + t.Base + "`"
			switch {
			case t.Kind == "env":
				sub = "URL de la variable de entorno · inferida por IA"
			case localHost(t.Label):
				sub = "servicio local · inferido por IA de `" + t.Base + "`"
			}
			parts = append(parts, flows.Participant{ID: id, Label: t.Label, Kind: "ext", Subtitle: sub, AI: true, Evidence: &ev, Note: t.Note})
			have[id] = true
		}
		if strings.HasPrefix(s.To, "ext:") && !strings.HasPrefix(s.To, "ext:ai:") {
			steps[i].To = id
		}
		if strings.HasPrefix(s.From, "ext:") && !strings.HasPrefix(s.From, "ext:ai:") {
			steps[i].From = id
		}
		changed = true
	}
	if !changed {
		return f
	}
	// Drop the «URL dinámica» participants no step uses any more.
	used := map[string]bool{}
	for _, s := range steps {
		used[s.From], used[s.To] = true, true
	}
	var keep []flows.Participant
	for _, x := range parts {
		if used[x.ID] || !strings.HasPrefix(x.ID, "ext:") {
			keep = append(keep, x)
		}
	}
	f.Participants, f.Steps = keep, steps
	ext := map[string]bool{}
	f.External = nil
	for _, x := range keep {
		if x.Kind == "ext" && !ext[x.Label] {
			ext[x.Label] = true
			f.External = append(f.External, x.Label)
		}
	}
	return f
}

func localHost(host string) bool {
	h := host
	if i := strings.LastIndexByte(h, ':'); i > 0 && !strings.Contains(h[i:], "]") {
		h = h[:i]
	}
	return h == "localhost" || h == "127.0.0.1" || h == "0.0.0.0" || h == "[::1]" || strings.HasSuffix(h, ".local")
}

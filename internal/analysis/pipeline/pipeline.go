// Package pipeline runs the analysis stages over checked-out repos. It never
// executes code from the analyzed repos: it only reads files and git history.
package pipeline

import (
	"context"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/arturoeanton/repo-atlas/internal/analysis/codemetrics"
	"github.com/arturoeanton/repo-atlas/internal/analysis/config"
	"github.com/arturoeanton/repo-atlas/internal/analysis/coverage"
	"github.com/arturoeanton/repo-atlas/internal/analysis/csindex"
	"github.com/arturoeanton/repo-atlas/internal/analysis/datamodel"
	"github.com/arturoeanton/repo-atlas/internal/analysis/deploy"
	"github.com/arturoeanton/repo-atlas/internal/analysis/detect"
	"github.com/arturoeanton/repo-atlas/internal/analysis/findings"
	"github.com/arturoeanton/repo-atlas/internal/analysis/flows"
	"github.com/arturoeanton/repo-atlas/internal/analysis/gitlog"
	"github.com/arturoeanton/repo-atlas/internal/analysis/importance"
	"github.com/arturoeanton/repo-atlas/internal/analysis/inspect"
	"github.com/arturoeanton/repo-atlas/internal/analysis/inventory"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/monorepo"
	"github.com/arturoeanton/repo-atlas/internal/analysis/nuget"
	"github.com/arturoeanton/repo-atlas/internal/analysis/people"
	"github.com/arturoeanton/repo-atlas/internal/analysis/repotype"
	"github.com/arturoeanton/repo-atlas/internal/analysis/states"
	"github.com/arturoeanton/repo-atlas/internal/analysis/summary"
	"github.com/arturoeanton/repo-atlas/internal/analysis/symbols"
	"github.com/arturoeanton/repo-atlas/internal/analysis/tsindex"
	"github.com/arturoeanton/repo-atlas/internal/graph"
	"github.com/arturoeanton/repo-atlas/internal/metrics"
)

// Version identifies the analyzer's rules. Bump it whenever detection changes
// what a repo yields: AI answers cached for the same commits are keyed by it,
// so they don't describe a previous (worse) analysis. A stored analysis made
// by another version is shown as such, so its reader knows to run it again.
const Version = "2026.12.17-1"

// Stage keys, in order, with their Spanish labels for the UI.
var Stages = []struct{ Key, Label string }{
	{"clone", "Clonado"},
	{"inventory", "Inventario"},
	{"symbols", "Símbolos y llamadas"},
	{"graph", "Grafo entre repos"},
	{"monorepo", "Monorepo"},
	{"flows", "Flujos"},
	{"states", "Máquinas de estado"},
	{"metrics", "Métricas de código"},
	{"importance", "Importancia de archivos"},
	{"people", "Personas y contexto"},
}

// RepoInput is a repo already checked out at Dir.
type RepoInput struct {
	Ref model.RepoRef
	Dir string
}

// Progress reports stage progress (0-100).
type Progress func(stage string, pct int, detail string)

// Options tune the pipeline.
type Options struct {
	Now        time.Time
	MaxCommits int
	// Budget bounds the parse of all the files of a repo (0 = DefaultBudget):
	// when it runs out the remaining files are skipped and the stage is
	// reported as partial instead of failing the analysis.
	Budget time.Duration
	// PeopleTime bounds git blame over the whole workspace (0 =
	// DefaultPeopleTime).
	PeopleTime time.Duration
}

// DefaultPeopleTime is how long git blame may take over a workspace.
const DefaultPeopleTime = 8 * time.Minute

// DefaultBudget is the parse budget per repo when Options.Budget is 0.
const DefaultBudget = 20 * time.Minute

// WorkspaceResult is everything computed for a workspace.
type WorkspaceResult struct {
	Repos     []model.RepoResult  `json:"repos"`
	Topology  graph.Topology      `json:"topology"`
	Flows     []flows.Flow        `json:"flows"`
	UseCases  []flows.UseCase     `json:"use_cases"`
	Theory    importance.Theory   `json:"theory"`
	Code      metrics.CodeHealth  `json:"code"`
	DataModel datamodel.DataModel `json:"data_model"`
	Security  inspect.Inspection  `json:"security"`
	Quality   inspect.Inspection  `json:"quality"`
	// Summaries are the «Resumen» cards, one per repo (deterministic).
	Summaries []summary.Card `json:"summaries"`
	// People is the «Personas» view: who knows each area, activity and
	// intent comments, from the git history of the clone.
	People  people.Workspace             `json:"people"`
	Sources map[string]map[string][]byte `json:"-"` // repo -> path -> content
	// Degraded lists, per stage key, what was skipped or failed (a hostile
	// or pathological repo): the analysis is partial, not failed.
	Degraded map[string][]string `json:"degraded,omitempty"`
}

// blameBudget is how long git blame may take in each repo: the workspace
// shares total, so many repos do not add up to an analysis that never ends
// (a repo that runs out says so and keeps what it blamed). One repo never
// takes more than half of it.
func blameBudget(repos int, total time.Duration) time.Duration {
	if total <= 0 {
		total = DefaultPeopleTime
	}
	return min(total/2, max(total/time.Duration(max(repos, 1)), 12*time.Second))
}

// Degrade records what a stage run after the pipeline left out.
func (ws *WorkspaceResult) Degrade(stage string, notes ...string) { ws.degrade(stage, notes...) }

func (ws *WorkspaceResult) degrade(stage string, notes ...string) {
	if len(notes) == 0 {
		return
	}
	if ws.Degraded == nil {
		ws.Degraded = map[string][]string{}
	}
	ws.Degraded[stage] = append(ws.Degraded[stage], notes...)
}

// guard runs one stage and turns a panic into a degraded note: a detector
// that trips on an odd file must not take the whole analysis down.
func guard(notes *[]string, what string, f func()) {
	defer func() {
		if r := recover(); r != nil {
			*notes = append(*notes, fmt.Sprintf("%s: error interno (%v); resultado parcial", what, r))
		}
	}()
	f()
}

type partial struct {
	res     model.RepoResult
	sources map[string][]byte
	docs    map[string][]byte // README/LICENSE/Dockerfiles: only for the «Resumen» card
	dir     string
	notes   map[string][]string // stage -> degraded notes
}

// Prepare runs stages 1-3 (inventory, config, facts) for one repo.
func Prepare(ctx context.Context, in RepoInput) (*partial, error) {
	return prepare(ctx, in, DefaultBudget)
}

func prepare(ctx context.Context, in RepoInput, budget time.Duration) (*partial, error) {
	inv, err := inventory.Run(in.Dir)
	if err != nil {
		return nil, fmt.Errorf("inventario de %s: %w", in.Ref.Name, err)
	}
	p := &partial{dir: in.Dir, sources: inv.Sources, docs: inv.Docs, notes: map[string][]string{}}
	p.notes["inventory"] = prefixed(in.Ref.Name, inv.Skipped)
	p.res.Repo = in.Ref
	p.res.Inventory = inv.Inventory
	p.res.Files = inv.Files
	var cfgNotes []string
	guard(&cfgNotes, in.Ref.Name+": configuración", func() { p.res.Config = config.Parse(in.Ref.Name, inv.Inventory, inv.Sources) })
	p.notes["inventory"] = append(p.notes["inventory"], cfgNotes...)
	if budget <= 0 {
		budget = DefaultBudget
	}
	bctx, cancel := context.WithTimeout(ctx, budget)
	var skipped []string
	p.res.Facts, skipped = extractAll(bctx, inv.Sources)
	cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p.notes["symbols"] = prefixed(in.Ref.Name, skipped)
	for _, pp := range inv.Inventory.Protos {
		p.res.Facts.Protos = append(p.res.Facts.Protos, symbols.ParseProto(pp, inv.Sources[pp]))
	}
	return p, nil
}

func prefixed(repo string, notes []string) []string {
	out := make([]string, 0, len(notes))
	for _, n := range notes {
		out = append(out, repo+": "+n)
	}
	return out
}

// extractAll parses the files in parallel. A file that panics the
// extractor, exceeds symbols.MaxParseTime or arrives after ctx's budget is
// skipped and reported, never fatal.
func extractAll(ctx context.Context, src map[string][]byte) (model.Facts, []string) {
	paths := make([]string, 0, len(src))
	for p := range src {
		if symbols.LangKeyForPath(p) != "" {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	results := make([]model.Facts, len(paths))
	failed := make([]bool, len(paths))
	var wg sync.WaitGroup
	sem := make(chan struct{}, runtime.GOMAXPROCS(0))
	notStarted := 0
	for i, p := range paths {
		if ctx.Err() != nil {
			notStarted = len(paths) - i
			break
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(i int, p string) {
			defer wg.Done()
			defer func() { <-sem }()
			defer func() {
				if recover() != nil {
					failed[i] = true
				}
			}()
			f, err := symbols.ExtractFileCtx(ctx, symbols.LangKeyForPath(p), p, src[p])
			if err == nil {
				results[i] = f
			} else {
				failed[i] = true
			}
		}(i, p)
	}
	wg.Wait()
	var notes []string
	var bad []string
	for i, f := range failed {
		if f {
			bad = append(bad, paths[i])
		}
	}
	if len(bad) > 0 {
		ex := bad[:min(len(bad), 3)]
		notes = append(notes, fmt.Sprintf("%d archivos no se pudieron parsear a tiempo (p. ej. %s)", len(bad), strings.Join(ex, ", ")))
	}
	if notStarted > 0 {
		notes = append(notes, fmt.Sprintf("se agotó el tiempo de análisis: %d archivos sin parsear", notStarted))
	}
	var all model.Facts
	for _, f := range results {
		all.Functions = append(all.Functions, f.Functions...)
		all.Calls = append(all.Calls, f.Calls...)
		all.Annotations = append(all.Annotations, f.Annotations...)
		all.Imports = append(all.Imports, f.Imports...)
		all.Enums = append(all.Enums, f.Enums...)
		all.Consts = append(all.Consts, f.Consts...)
		all.Classes = append(all.Classes, f.Classes...)
	}
	return all, notes
}

// Finish runs the per-repo stages that need the workspace proto index.
func Finish(ctx context.Context, p *partial, protos detect.ProtoIndex, opts Options) model.RepoResult {
	r := p.res
	name := r.Repo.Name
	if p.notes == nil {
		p.notes = map[string][]string{}
	}
	var notes []string
	cs := csharpIndex(ctx, name, p, &notes)
	if cs != nil {
		// The receiver types the compiler resolved, for the calls into the
		// repo's own code: sequences follow them instead of names.
		for i := range r.Facts.Calls {
			c := &r.Facts.Calls[i]
			if !strings.HasSuffix(c.Path, ".cs") || c.New {
				continue
			}
			if ci, ok := cs.Lookup(c.Path, c.Line, c.Name); ok && ci.RecvKind == csindex.KindRepo {
				c.RecvType = ci.Recv
			}
		}
	}
	guard(&notes, name+": índice de TypeScript", func() { bindTS(tsIndex(ctx, name, p, &notes), &r.Facts) })
	guard(&notes, name+": detección", func() {
		d := detect.Run(detect.Input{Repo: name, Facts: r.Facts, Config: r.Config, Inv: r.Inventory, Protos: protos, Sources: p.sources, CS: cs})
		r.Entries, r.Outbounds, r.StatusCodes, r.DBVia, r.Clients, r.Dispatches = d.Entries, d.Outbounds, d.StatusCodes, d.DBVia, d.Clients, d.Dispatches
		r.ClientCalls = d.ClientCalls
		r.Exits = d.Exits
		r.Entries = detect.BindInlineHandlers(&r.Facts, r.Entries)
	})
	guard(&notes, name+": tipo de repo", func() { r.Type = repotype.Classify(r.Inventory, p.sources, r.Entries) })
	guard(&notes, name+": hallazgos", func() {
		r.Findings = findings.Run(findings.Input{Repo: name, Kind: r.Type.Kind, Inv: r.Inventory, Facts: r.Facts, Entries: r.Entries, Outbounds: r.Outbounds, Sources: p.sources})
	})
	p.notes["symbols"] = append(p.notes["symbols"], notes...)
	notes = nil
	guard(&notes, name+": monorepo", func() {
		r.Monorepo = monorepo.Run(monorepo.Input{Repo: name, Inv: r.Inventory, Facts: r.Facts, Files: r.Files, Sources: p.sources, Dir: p.dir})
		if r.Monorepo == nil {
			r.Type = repotype.WithoutPackages(r.Type, r.Inventory, r.Entries)
		}
	})
	guard(&notes, name+": desplegables", func() {
		in := deploy.Input{Repo: name, Inv: r.Inventory, Facts: r.Facts, Entries: r.Entries, Outbounds: r.Outbounds,
			Read: func(rel string) []byte {
				if b, ok := p.sources[rel]; ok {
					return b
				}
				if p.dir == "" || rel == "" || !filepath.IsLocal(filepath.FromSlash(rel)) {
					return nil
				}
				return monorepo.ReadInside(p.dir, rel)
			}}
		in.Sources = p.sources
		r.Units = deploy.Units(in)
		// A repo of several programs: each database by the name the program
		// that owns the code registers.
		if stores := deploy.Stores(in, r.Units, r.Config.Env); len(stores) > 0 {
			for i := range r.Outbounds {
				if n := stores[r.Outbounds[i].ID]; n != "" {
					r.Outbounds[i].Store = n
				}
			}
		}
	})
	p.notes["monorepo"] = append(p.notes["monorepo"], notes...)
	notes = nil
	guard(&notes, name+": máquinas de estado", func() { r.StateMachines = states.Run(name, r.Facts, p.sources) })
	p.notes["states"] = append(p.notes["states"], notes...)
	notes = nil
	guard(&notes, name+": métricas", func() {
		r.Code = codemetrics.Compute(r.Files, r.Facts, p.sources)
		// A coverage report the repo carries: read as data, no token needed.
		if v, at := coverage.Find(p.dir); v != nil {
			r.Code.Coverage, r.Code.CoverageSource = v, model.CoverageFromRepo+" · "+at
		}
	})
	r.Git = gitlog.Read(ctx, p.dir, opts.Now, opts.MaxCommits)
	if sha := gitlog.HeadSHA(ctx, p.dir); sha != "" {
		r.CommitSHA = sha
	}
	var full bool
	r.TestRefs, full = testRefs(r, p.sources)
	if !full {
		notes = append(notes, name+": referencias desde tests incompletas (repo demasiado grande)")
	}
	p.notes["metrics"] = append(p.notes["metrics"], notes...)
	ensureSlices(&r)
	return r
}

// csharpIndex runs the Roslyn indexer on a repo with C# code. Without the
// tool (or when it fails) detection uses the syntactic rules, and the note
// says so: the C# results are then less precise.
func csharpIndex(ctx context.Context, name string, p *partial, notes *[]string) *csindex.Index {
	hasCS := false
	for path := range p.sources {
		if strings.HasSuffix(path, ".cs") {
			hasCS = true
			break
		}
	}
	if !hasCS || os.Getenv("CSINDEX_DISABLED") == "1" {
		return nil
	}
	bin := csindex.Find()
	if bin == "" {
		*notes = append(*notes, name+": sin el analizador de C# (Roslyn): el acceso a datos de C# se infiere por nombres y puede fallar")
		return nil
	}
	// The real types of the public SDKs the projects declare (never a
	// private package: see nuget.Public). CSINDEX_NUGET=off skips it; tests
	// stay offline unless they ask for it.
	var refs []string
	if v := os.Getenv("CSINDEX_NUGET"); v != "off" && (v == "on" || !testing.Testing()) {
		// The organization's own feed, when the operator configured one:
		// only its packages are asked to it.
		priv, err := nuget.PrivateFromEnv()
		if err != nil {
			*notes = append(*notes, name+": "+err.Error()+"; se ignora ese feed")
		}
		warn := func(msg string) { *notes = append(*notes, name+": "+msg) }
		refs, _ = nuget.Resolver{Cache: nuget.DefaultCache(), Private: priv, Warn: warn}.Assemblies(ctx, p.dir)
	}
	ix, err := csindex.Run(ctx, bin, p.dir, refs...)
	if err != nil {
		*notes = append(*notes, name+": analizador de C# (Roslyn): "+err.Error()+"; se usa el análisis sintáctico")
		return nil
	}
	return ix
}

// tsIndex runs the TypeScript compiler index on a repo with TypeScript or
// JavaScript. nil when there is none, or the tool cannot run (the analysis
// then follows names, and says so).
func tsIndex(ctx context.Context, name string, p *partial, notes *[]string) *tsindex.Index {
	n := 0
	for path := range p.sources {
		if isTSPath(path) {
			n++
		}
	}
	if n == 0 || os.Getenv("TSINDEX_DISABLED") == "1" {
		return nil
	}
	tool, ok := tsindex.Find()
	if !ok {
		*notes = append(*notes, name+": sin el analizador de TypeScript (Node y el compilador): las llamadas de TypeScript/JavaScript se siguen por nombres y pueden fallar")
		return nil
	}
	ix, err := tsindex.Run(ctx, tool, p.dir)
	if err != nil {
		*notes = append(*notes, name+": "+err.Error()+"; se usa el análisis por nombres")
		return nil
	}
	if ix.Truncated {
		*notes = append(*notes, name+": el índice de TypeScript es parcial (el repo supera el máximo de archivos o de llamadas)")
	}
	return ix
}

func isTSPath(p string) bool {
	switch path.Ext(p) {
	case ".ts", ".tsx", ".mts", ".cts", ".js", ".jsx", ".mjs", ".cjs":
		return true
	}
	return false
}

// bindTS writes on each call what the compiler bound it to: the function
// of the repo, the interface whose implementations answer, or nothing of
// the repo.
func bindTS(ix *tsindex.Index, facts *model.Facts) {
	if ix.Len() == 0 {
		return
	}
	byPath := map[string][]model.Function{}
	for _, f := range facts.Functions {
		if isTSPath(f.Path) {
			byPath[f.Path] = append(byPath[f.Path], f)
		}
	}
	for i := range facts.Calls {
		c := &facts.Calls[i]
		if c.New || !isTSPath(c.Path) {
			continue
		}
		b, ok := ix.Lookup(c.Path, c.Line, c.Name)
		if !ok {
			continue
		}
		if b.Ext || b.To == nil {
			c.NotRepo = true
			continue
		}
		if !b.To.Body {
			if b.To.Owner != "" {
				c.RecvType = b.To.Owner // an interface: its implementations answer
			} else {
				c.NotRepo = true // a parameter, a variable: a value, not a function of the repo
			}
			continue
		}
		if id := funcAt(byPath[b.To.Path], b.To.Name, b.To.Line); id != "" {
			c.Target = id
		}
	}
}

// funcAt returns the function declared at a line: the innermost one of
// that name that contains it, else the one that starts there.
func funcAt(fns []model.Function, name string, line int) string {
	best, span := "", 0
	for _, f := range fns {
		if line < f.Start || line > f.End || f.Name != name && f.Start != line {
			continue
		}
		if s := f.End - f.Start; best == "" || s < span || s == span && f.Name == name {
			best, span = f.ID, s
		}
	}
	return best
}

// maxTestRefScan bounds testRefs (handlers × bytes of tests): a repo with
// thousands of routes and of test files would otherwise take hours.
const maxTestRefScan = 4 << 30

// testRefs counts, per handler, the test files that mention it. full is
// false when the scan budget ran out.
func testRefs(r model.RepoResult, src map[string][]byte) (out map[string]int, full bool) {
	out = map[string]int{}
	var tests []string
	for _, f := range r.Files {
		if f.Test {
			if b, ok := src[f.Path]; ok {
				tests = append(tests, string(b))
			}
		}
	}
	scanned := 0
	for _, e := range r.Entries {
		if e.Handler == "" || len(e.Handler) < 4 {
			continue
		}
		if _, done := out[e.Handler]; done {
			continue
		}
		n := 0
		for _, t := range tests {
			if scanned += len(t); scanned > maxTestRefScan {
				return out, false
			}
			if strings.Contains(t, e.Handler) {
				n++
			}
		}
		out[e.Handler] = n
	}
	return out, true
}

func ensureSlices(r *model.RepoResult) {
	if r.Entries == nil {
		r.Entries = []model.Entry{}
	}
	if r.Outbounds == nil {
		r.Outbounds = []model.Outbound{}
	}
	if r.Findings == nil {
		r.Findings = []model.Finding{}
	}
	if r.StateMachines == nil {
		r.StateMachines = []model.StateMachine{}
	}
}

// Run analyzes a set of repos together.
func Run(ctx context.Context, inputs []RepoInput, opts Options, progress Progress) (*WorkspaceResult, error) {
	if opts.Now.IsZero() {
		opts.Now = time.Now()
	}
	if progress == nil {
		progress = func(string, int, string) {}
	}
	var parts []*partial
	for i, in := range inputs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		progress("inventory", (i*100)/len(inputs), in.Ref.Name)
		p, err := prepare(ctx, in, opts.Budget)
		if err != nil {
			return nil, err
		}
		parts = append(parts, p)
		progress("symbols", ((i+1)*100)/len(inputs), in.Ref.Name)
	}
	progress("inventory", 100, "")
	protos := detect.ProtoIndex{}
	for _, p := range parts {
		for _, pf := range p.res.Facts.Protos {
			for _, s := range pf.Services {
				for _, rpc := range s.RPCs {
					rpc.RepoName = p.res.Repo.Name
					protos[s.Name] = append(protos[s.Name], rpc)
				}
			}
		}
	}
	ws := &WorkspaceResult{Sources: map[string]map[string][]byte{}}
	for _, p := range parts {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		r := Finish(ctx, p, protos, opts)
		ws.Repos = append(ws.Repos, r)
		ws.Sources[r.Repo.Name] = p.sources
		for _, st := range Stages {
			ws.degrade(st.Key, p.notes[st.Key]...)
		}
	}
	progress("symbols", 100, "")
	progress("monorepo", 100, "")
	progress("states", 100, "")
	var notes []string
	guard(&notes, "grafo", func() {
		graph.SuggestTargets(ws.Repos)
		ws.Topology = graph.Build(ws.Repos)
	})
	ws.degrade("graph", notes...)
	progress("graph", 100, "")
	notes = nil
	guard(&notes, "flujos", func() { ws.Flows = flows.BuildWithSources(ws.Repos, ws.Topology, ws.Sources) })
	guard(&notes, "casos de uso", func() { ws.UseCases = flows.UseCases(ws.Repos, ws.Topology, ws.Flows) })
	guard(&notes, "modelo de datos", func() {
		ws.DataModel = datamodel.Build(ws.Repos, ws.Sources, ws.Topology)
		notes = append(notes, ws.DataModel.Notes...)
	})
	ws.degrade("flows", notes...)
	progress("flows", 100, "")
	// Fan-in/out and health need the graph.
	for i := range ws.Repos {
		r := &ws.Repos[i]
		in, out := map[string]bool{}, map[string]bool{}
		id := graph.RepoNodeID(r.Repo.Name)
		for _, e := range ws.Topology.Edges {
			if e.To == id {
				in[e.From] = true
			}
			if e.From == id {
				out[e.To] = true
			}
		}
		r.Code.FanIn, r.Code.FanOut = len(in), len(out)
		all := append([]model.Finding{}, r.Findings...)
		for _, sm := range r.StateMachines {
			all = append(all, sm.Alerts...)
		}
		if r.Monorepo != nil {
			all = append(all, r.Monorepo.Findings...)
		}
		r.Code.Health, r.Code.HealthDetail = codemetrics.Health(r.Code, r.Git, all)
	}
	ws.Code = metrics.BuildCodeHealth(ws.Repos)
	progress("metrics", 100, "")
	notes = nil
	guard(&notes, "importancia", func() { ws.Theory = importance.Build(ws.Repos, ws.Topology, ws.Flows) })
	// Inspections («Seguridad» and «Calidad»): static rules over the sources,
	// the facts and the data model (sql-concat is shared with «Datos»).
	guard(&notes, "seguridad", func() { ws.Security = inspect.Security(ws.Repos, ws.Sources, ws.DataModel) })
	guard(&notes, "calidad", func() { ws.Quality = inspect.Quality(ws.Repos, ws.Sources) })
	// README/LICENSE/Dockerfiles join the stored sources only now: the
	// detectors above never see them (a README sample is not a route), but
	// the card and the citation viewer do.
	for _, p := range parts {
		src := ws.Sources[p.res.Repo.Name]
		for k, v := range p.docs {
			if _, ok := src[k]; !ok && src != nil {
				src[k] = v
			}
		}
	}
	guard(&notes, "resumen", func() {
		ws.Summaries = summary.BuildAll(ws.Repos, ws.Sources, ws.DataModel, ws.Topology, ws.Theory)
	})
	ws.degrade("importance", notes...)
	progress("importance", 100, "")
	// «Personas»: git blame and history of each checkout (still on disk).
	notes = nil
	ws.People.Repos = make([]people.Repo, 0, len(parts))
	for i, p := range parts {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		progress("people", i*100/len(parts), p.res.Repo.Name)
		blame := blameBudget(len(parts), opts.PeopleTime)
		r := ws.Repos[i]
		pr := people.Repo{Repo: r.Repo.Name}
		guard(&notes, "personas de "+r.Repo.Name, func() {
			pr = people.Analyze(ctx, people.Input{Repo: r.Repo.Name, Dir: p.dir, Files: r.Files, Sources: ws.Sources[r.Repo.Name],
				Entries: r.Entries, Outbounds: r.Outbounds, Functions: r.Facts.Functions, CodeOwners: r.Inventory.CodeOwners},
				people.Options{Now: opts.Now, MaxCommits: opts.MaxCommits, Budget: blame})
		})
		if pr.BudgetHit {
			notes = append(notes, fmt.Sprintf("personas de %s: se alcanzó el tiempo máximo de git blame (%d s por repo; se amplía con ANALYSIS_PEOPLE_TIME); se analizaron %d archivos", r.Repo.Name, int(blame.Seconds()), pr.BlamedFiles))
		}
		ws.People.Repos = append(ws.People.Repos, pr)
	}
	ws.degrade("people", notes...)
	progress("people", 100, "")
	if ws.Flows == nil {
		ws.Flows = []flows.Flow{}
	}
	if ws.UseCases == nil {
		ws.UseCases = []flows.UseCase{}
	}
	return ws, nil
}

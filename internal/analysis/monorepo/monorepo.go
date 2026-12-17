// Package monorepo is stage 5: it builds the graph of internal packages of a
// monorepo from the workspace manifests and the real imports, and detects
// cycles, orphan packages and imports into another package's internals.
//
// Everything is static parsing: manifests (package.json, pnpm-workspace.yaml,
// lerna.json, project.json, tsconfig.json, go.work, go.mod, pom.xml,
// settings.gradle, build.gradle, .sln, .slnx, .csproj) are read as text and
// no build tool of the analyzed repo is ever executed.
package monorepo

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/repotype"
)

// Input for the monorepo stage.
type Input struct {
	Repo    string
	Inv     model.Inventory
	Facts   model.Facts
	Files   []model.FileInfo
	Sources map[string][]byte
	// Dir is the optional checkout root. When set, manifests the inventory
	// does not keep in Sources (.slnx, project.json, tsconfig*.json) are read
	// from disk. Only regular files inside Dir are read.
	Dir string
}

// Package kinds.
const (
	kindApp     = "app"
	kindLibrary = "library"
	kindTest    = "test"
)

// Ecosystems of a package, used to pick how imports are matched.
const (
	ecoJS     = "js"
	ecoGo     = "go"
	ecoJVM    = "jvm"
	ecoDotnet = "dotnet"
)

type pkgInfo struct {
	model.Package
	eco string
	// JS
	exports    any
	hasExports bool
	// declIDs are dependencies already resolved to package IDs
	// (ProjectReference, Gradle project(), Nx implicitDependencies…).
	declIDs []string
	// aliases are extra names the package is imported by (go replace).
	aliases []string
	// roots are namespace prefixes (csproj RootNamespace / project name).
	roots []string
}

type scan struct {
	in      Input
	tools   []string
	pkgs    []*pkgInfo
	byName  map[string]*pkgInfo
	byDir   map[string]*pkgInfo
	cache   map[string][]byte
	exists  map[string]bool
	tsCache map[string][]tsAlias
	jvmIdx  map[string][]*pkgInfo
	nsIdx   *nsIndex
	// owned maps each package to the source files it owns (deepest
	// package wins). Built lazily once every package is registered.
	owned map[*pkgInfo][]string
}

// Run computes the monorepo graph. It returns nil if the repo is not a monorepo.
func Run(in Input) *model.Monorepo {
	tools, toolFiles := repotype.WorkspaceTools(in.Inv, in.Sources)
	s := &scan{in: in, byName: map[string]*pkgInfo{}, byDir: map[string]*pkgInfo{}, cache: map[string][]byte{}, exists: map[string]bool{}, tsCache: map[string][]tsAlias{}}
	for p := range in.Sources {
		s.exists[p] = true
	}
	for _, f := range in.Files {
		s.exists[f.Path] = true
	}
	// .slnx solutions are not part of the inventory's manifests yet: look for
	// them at the root of the checkout.
	slnx := s.rootSlnx()
	if len(slnx) > 0 && !contains(tools, ".sln") && !contains(tools, ".slnx") {
		tools = append(tools, ".slnx")
		toolFiles = append(toolFiles, slnx[0])
	}
	if len(tools) == 0 {
		return nil
	}
	s.tools = tools
	mr := &model.Monorepo{Tools: tools, ToolFiles: toolFiles, Languages: in.Inv.Languages}

	s.jsWorkspaces()
	if contains(tools, "Nx") {
		s.nxProjects()
	}
	s.goWork()
	s.maven()
	s.gradle()
	s.dotnet(slnx)

	sort.Slice(s.pkgs, func(i, j int) bool { return s.pkgs[i].Dir < s.pkgs[j].Dir })
	s.classifyGo()
	layerSeen := map[string]bool{}
	for _, p := range s.pkgs {
		if p.Layer == "" {
			p.Layer = strings.SplitN(p.Dir, "/", 2)[0]
		}
		if !layerSeen[p.Layer] {
			layerSeen[p.Layer] = true
			mr.Layers = append(mr.Layers, model.Layer{ID: p.Layer, Label: layerLabel(p.Layer), Detail: layerDetail(p.Layer, p.Lang, tools)})
		}
	}

	g := newGraph()
	for _, p := range s.pkgs {
		for _, d := range p.Declared {
			if t, ok := s.byName[d]; ok && t != p {
				g.edge(p.ID, t.ID).Declared = true
			}
		}
		for _, id := range p.declIDs {
			if id != p.ID && s.byDir[id] != nil {
				g.edge(p.ID, id).Declared = true
			}
		}
	}
	mr.Violations = s.importEdges(g)
	mr.Edges = g.sorted()
	for _, p := range s.pkgs {
		mr.Packages = append(mr.Packages, p.Package)
	}
	mr.Cycles = cycles(mr.Packages, mr.Edges)
	for _, c := range mr.Cycles {
		mr.Findings = append(mr.Findings, model.Finding{
			ID: fmt.Sprintf("%s:mono:cycle:%s", in.Repo, strings.Join(c, ",")), Repo: in.Repo, Rule: "dependency-cycle", Severity: model.SevHigh,
			Title: "Ciclo de dependencias: " + strings.Join(append(c, c[0]), " → "), Evidence: model.Evidence{Repo: in.Repo, Path: c[0]},
		})
	}
	incoming := map[string]bool{}
	for _, e := range mr.Edges {
		incoming[e.To] = true
	}
	for _, p := range s.pkgs {
		if incoming[p.ID] || p.Kind == kindApp || p.Kind == kindTest || isAppLayer(p.Layer) || isAppLayer(strings.SplitN(p.Dir, "/", 2)[0]) {
			continue
		}
		mr.Orphans = append(mr.Orphans, p.ID)
		mr.Findings = append(mr.Findings, model.Finding{
			ID: fmt.Sprintf("%s:mono:orphan:%s", in.Repo, p.ID), Repo: in.Repo, Rule: "orphan-package", Severity: model.SevMedium,
			Title: fmt.Sprintf("%s no lo importa ningún paquete.", p.Dir), Evidence: model.Evidence{Repo: in.Repo, Path: p.Manifest}, NodeID: p.ID,
		})
	}
	mr.Findings = append(mr.Violations, mr.Findings...)
	return mr
}

// addPkg registers a package and returns the registered one. Packages are
// unique by directory: a second manifest for the same directory (e.g.
// project.json next to package.json, or a project listed by two solutions)
// only fills the blanks of the first one.
func (s *scan) addPkg(p *pkgInfo) *pkgInfo {
	p.Dir = cleanRel(p.Dir)
	if p.Dir == "" || p.Dir == "." || p.Name == "" {
		return nil
	}
	if q, ok := s.byDir[p.Dir]; ok {
		if q.Kind == "" {
			q.Kind = p.Kind
		}
		if q.Framework == "" {
			q.Framework = p.Framework
		}
		if q.Entry == "" {
			q.Entry = p.Entry
		}
		q.declIDs = append(q.declIDs, p.declIDs...)
		q.aliases = append(q.aliases, p.aliases...)
		q.roots = uniqSorted(append(q.roots, p.roots...))
		q.Declared = uniqSorted(append(q.Declared, p.Declared...))
		if _, taken := s.byName[p.Name]; !taken {
			s.byName[p.Name] = q
		}
		return q
	}
	p.ID = p.Dir
	s.pkgs = append(s.pkgs, p)
	s.byDir[p.Dir] = p
	if _, dup := s.byName[p.Name]; !dup {
		s.byName[p.Name] = p
	}
	return p
}

// read returns a file of the repo: from the inventory sources or, if Dir is
// set, from disk (regular files under 4 MiB inside the checkout only).
func (s *scan) read(p string) []byte {
	p = cleanRel(p)
	if b, ok := s.in.Sources[p]; ok {
		return b
	}
	if b, ok := s.cache[p]; ok {
		return b
	}
	var b []byte
	if s.in.Dir != "" && p != "" && filepath.IsLocal(filepath.FromSlash(p)) {
		b = readInside(s.in.Dir, p)
	}
	s.cache[p] = b
	return b
}

// readInside reads a regular file under 4 MiB at rel inside dir. os.Root
// refuses any path that leaves dir, also through a symlinked parent
// directory (a/ -> /etc, then "a/passwd"); FIFOs and devices are refused
// without blocking.
func readInside(dir, rel string) []byte { return ReadInside(dir, rel) }

// ReadInside reads a regular text file of the checked-out repo by its
// relative path, never following a link out of dir (nil when it cannot).
func ReadInside(dir, rel string) []byte {
	const limit = 4 << 20
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil
	}
	defer root.Close() //nolint:errcheck // read-only
	if fi, err := root.Lstat(filepath.FromSlash(rel)); err != nil || !fi.Mode().IsRegular() {
		return nil
	}
	f, err := root.OpenFile(filepath.FromSlash(rel), os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil
	}
	defer f.Close() //nolint:errcheck // read-only
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() || fi.Size() >= limit {
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(f, limit))
	if err != nil || bytes.IndexByte(b, 0) >= 0 {
		return nil
	}
	return bytes.ToValidUTF8(b, []byte("\uFFFD"))
}

func (s *scan) has(p string) bool {
	p = cleanRel(p)
	if s.exists[p] {
		return true
	}
	return s.read(p) != nil
}

// rootSlnx lists the .slnx solutions at the root (manifests or disk).
func (s *scan) rootSlnx() []string {
	var out []string
	for _, m := range s.in.Inv.Manifests {
		if !strings.Contains(m, "/") && strings.HasSuffix(strings.ToLower(m), ".slnx") {
			out = append(out, m)
		}
	}
	if len(out) == 0 && s.in.Dir != "" {
		if ents, err := os.ReadDir(s.in.Dir); err == nil {
			for _, e := range ents {
				if e.Type().IsRegular() && strings.HasSuffix(strings.ToLower(e.Name()), ".slnx") {
					out = append(out, e.Name())
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

// owner returns the package with the deepest directory containing file.
func (s *scan) owner(file string) *pkgInfo {
	var best *pkgInfo
	for _, p := range s.pkgs {
		if strings.HasPrefix(file, p.Dir+"/") && (best == nil || len(p.Dir) > len(best.Dir)) {
			best = p
		}
	}
	return best
}

// ownedFiles returns the source files (with one of exts) whose deepest
// owning package is p. Only valid once every package is registered.
func (s *scan) ownedFiles(p *pkgInfo, exts ...string) []string {
	if s.owned == nil {
		s.owned = map[*pkgInfo][]string{}
		for f := range s.in.Sources {
			if o := s.owner(f); o != nil {
				s.owned[o] = append(s.owned[o], f)
			}
		}
		for _, fs := range s.owned {
			sort.Strings(fs)
		}
	}
	var out []string
	for _, f := range s.owned[p] {
		if contains(exts, strings.ToLower(path.Ext(f))) {
			out = append(out, f)
		}
	}
	return out
}

var goMainRe = regexp.MustCompile(`(?m)^package\s+main\s*$`)

// classifyGo marks Go modules with a main package as apps.
func (s *scan) classifyGo() {
	for _, p := range s.pkgs {
		if p.eco != ecoGo || p.Kind != "" {
			continue
		}
		p.Kind = kindLibrary
		for _, f := range s.ownedFiles(p, ".go") {
			if !strings.HasSuffix(f, "_test.go") && goMainRe.Match(s.in.Sources[f]) {
				p.Kind = kindApp
				break
			}
		}
	}
}

type edgeKey struct{ from, to string }

type graph struct {
	edges map[edgeKey]*model.PackageEdge
}

func newGraph() *graph { return &graph{edges: map[edgeKey]*model.PackageEdge{}} }

func (g *graph) edge(from, to string) *model.PackageEdge {
	k := edgeKey{from, to}
	if e, ok := g.edges[k]; ok {
		return e
	}
	e := &model.PackageEdge{From: from, To: to}
	g.edges[k] = e
	return e
}

func (g *graph) sorted() []model.PackageEdge {
	out := make([]model.PackageEdge, 0, len(g.edges))
	for _, e := range g.edges {
		out = append(out, *e)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].From != out[j].From {
			return out[i].From < out[j].From
		}
		return out[i].To < out[j].To
	})
	return out
}

// importTarget is a package reached by one import.
type importTarget struct {
	pkg      *pkgInfo
	internal bool
}

// importEdges adds the edges seen in real imports and returns the boundary
// violations (imports into another package's internals).
func (s *scan) importEdges(g *graph) []model.Finding {
	var out []model.Finding
	for _, im := range s.in.Facts.Imports {
		from := s.owner(im.Path)
		if from == nil {
			continue
		}
		var targets []importTarget
		switch ext := strings.ToLower(path.Ext(im.Path)); ext {
		case ".go":
			targets = s.goTargets(im.Module)
		case ".java", ".kt", ".kts", ".scala", ".groovy":
			targets = s.jvmTargets(from, im.Module)
		case ".cs", ".fs", ".vb":
			targets = s.dotnetTargets(from, im.Module)
		default:
			targets = s.jsTargets(from, im)
		}
		for _, t := range targets {
			if t.pkg == nil || t.pkg == from {
				continue
			}
			e := g.edge(from.ID, t.pkg.ID)
			e.Imported = true
			ev := model.Evidence{Repo: s.in.Repo, Path: im.Path, Line: im.Line, Snippet: im.Module}
			if len(e.Evidence) < 5 {
				e.Evidence = append(e.Evidence, ev)
			}
			if t.internal {
				e.Violation = true
				out = append(out, model.Finding{
					ID: fmt.Sprintf("%s:mono:boundary:%s:%d", s.in.Repo, im.Path, im.Line), Repo: s.in.Repo, Rule: "boundary-violation", Severity: model.SevMedium,
					Title:    fmt.Sprintf("%s importa una ruta interna de %s en lugar de su API pública.", from.Dir, t.pkg.Dir),
					Evidence: ev, NodeID: from.ID,
				})
			}
		}
	}
	return out
}

func isAppLayer(l string) bool {
	switch l {
	case "apps", "app", "services", "cmd", "examples", "tools", "e2e":
		return true
	}
	return false
}

func layerLabel(l string) string {
	if strings.Contains(l, ".") {
		return l
	}
	return l + "/"
}

func layerDetail(layer, lang string, tools []string) string {
	if layer == "go.work" {
		return "módulos Go"
	}
	if isAppLayer(layer) {
		var ts []string
		for _, t := range tools {
			switch t {
			case "pnpm":
				ts = append(ts, "pnpm")
			case "Turborepo":
				ts = append(ts, "turbo")
			case "Nx":
				ts = append(ts, "nx")
			}
		}
		if len(ts) > 0 {
			return strings.Join(ts, " · ")
		}
		return "aplicaciones " + lang
	}
	short := map[string]string{"TypeScript": "TS", "JavaScript": "JS"}[lang]
	if short == "" {
		short = lang
	}
	return "librerías " + short
}

func langOf(files []model.FileInfo, dir, def string) string {
	count := map[string]int{}
	for _, f := range files {
		if strings.HasPrefix(f.Path, dir+"/") {
			count[f.Lang] += f.Lines
		}
	}
	best, n := def, 0
	for l, c := range count {
		if c > n || (c == n && l < best) {
			best, n = l, c
		}
	}
	return best
}

// cleanRel normalizes a repo-relative path: forward slashes, no "./", no
// trailing slash. Paths escaping the repo return "".
func cleanRel(p string) string {
	p = strings.TrimSpace(strings.ReplaceAll(p, `\`, "/"))
	if p == "" {
		return ""
	}
	p = path.Clean(p)
	if p == ".." || strings.HasPrefix(p, "../") || strings.HasPrefix(p, "/") {
		return ""
	}
	return p
}

// joinRel joins rel to the directory base and normalizes the result.
func joinRel(base, rel string) string {
	rel = strings.ReplaceAll(strings.TrimSpace(rel), `\`, "/")
	if strings.HasPrefix(rel, "/") {
		return ""
	}
	return cleanRel(path.Join(base, rel))
}

func stripBOM(b []byte) []byte { return bytes.TrimPrefix(b, []byte("\xef\xbb\xbf")) }

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

func uniqSorted(xs []string) []string {
	if len(xs) == 0 {
		return xs
	}
	sort.Strings(xs)
	out := xs[:1]
	for _, x := range xs[1:] {
		if x != out[len(out)-1] {
			out = append(out, x)
		}
	}
	return out
}

// cycles returns strongly connected components with more than one package.
func cycles(pkgs []model.Package, edges []model.PackageEdge) [][]string {
	adj := map[string][]string{}
	for _, e := range edges {
		adj[e.From] = append(adj[e.From], e.To)
	}
	index := map[string]int{}
	low := map[string]int{}
	on := map[string]bool{}
	var stack []string
	var out [][]string
	i := 0
	var strong func(v string)
	strong = func(v string) {
		index[v], low[v] = i, i
		i++
		stack = append(stack, v)
		on[v] = true
		for _, w := range adj[v] {
			if _, ok := index[w]; !ok {
				strong(w)
				low[v] = min(low[v], low[w])
			} else if on[w] {
				low[v] = min(low[v], index[w])
			}
		}
		if low[v] == index[v] {
			var comp []string
			for {
				w := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				on[w] = false
				comp = append(comp, w)
				if w == v {
					break
				}
			}
			if len(comp) > 1 {
				sort.Strings(comp)
				out = append(out, comp)
			}
		}
	}
	for _, p := range pkgs {
		if _, ok := index[p.ID]; !ok {
			strong(p.ID)
		}
	}
	return out
}

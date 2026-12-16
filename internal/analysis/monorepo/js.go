package monorepo

import (
	"encoding/json"
	"path"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

var nextMajorRe = regexp.MustCompile(`[\^~]?(\d+)`)

type packageJSON struct {
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Main        string            `json:"main"`
	Module      string            `json:"module"`
	Types       string            `json:"types"`
	Typings     string            `json:"typings"`
	Exports     any               `json:"exports"`
	Bin         any               `json:"bin"`
	Scripts     map[string]string `json:"scripts"`
	Deps        map[string]string `json:"dependencies"`
	DevDeps     map[string]string `json:"devDependencies"`
	PeerDeps    map[string]string `json:"peerDependencies"`
	Workspaces  any               `json:"workspaces"`
}

// workspaceGlobs collects the member globs of every JS workspace manifest.
func (s *scan) workspaceGlobs() *workspaceGlobs {
	w := &workspaceGlobs{}
	if b := s.read("pnpm-workspace.yaml"); b != nil {
		var y struct {
			Packages []string `yaml:"packages"`
		}
		if yaml.Unmarshal(b, &y) == nil {
			w.add(y.Packages...)
		}
	}
	if b := s.read("package.json"); b != nil {
		var pj packageJSON
		if json.Unmarshal(b, &pj) == nil {
			w.add(anyStrings(pj.Workspaces)...)
			if m, ok := pj.Workspaces.(map[string]any); ok {
				w.add(anyStrings(m["packages"])...)
			}
		}
	}
	if b := s.read("lerna.json"); b != nil {
		var l struct {
			Packages []string `json:"packages"`
		}
		if json.Unmarshal(b, &l) == nil {
			if len(l.Packages) == 0 && w.empty() {
				l.Packages = []string{"packages/*"} // lerna's default
			}
			w.add(l.Packages...)
		}
	}
	return w
}

func anyStrings(v any) []string {
	xs, ok := v.([]any)
	if !ok {
		return nil
	}
	var out []string
	for _, x := range xs {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// jsWorkspaces registers the package.json members of a JS workspace.
func (s *scan) jsWorkspaces() {
	w := s.workspaceGlobs()
	if w.empty() && !contains(s.tools, "Turborepo") && !contains(s.tools, "Nx") && !contains(s.tools, "Lerna") {
		return
	}
	for _, m := range s.in.Inv.Manifests {
		if path.Base(m) != "package.json" || m == "package.json" {
			continue
		}
		dir := path.Dir(m)
		if !w.empty() && !w.match(dir) {
			continue
		}
		var pj packageJSON
		if json.Unmarshal(s.read(m), &pj) != nil || pj.Name == "" {
			continue
		}
		p := &pkgInfo{Package: model.Package{Name: pj.Name, Dir: dir, Manifest: m, Lang: langOf(s.in.Files, dir, "TypeScript")}, eco: ecoJS, exports: pj.Exports, hasExports: pj.Exports != nil}
		for _, deps := range []map[string]string{pj.Deps, pj.DevDeps, pj.PeerDeps} {
			for d := range deps {
				p.Declared = append(p.Declared, d)
			}
		}
		p.Declared = uniqSorted(p.Declared)
		p.Framework = jsFramework(pj.Deps, pj.Description)
		p.Kind = jsKind(pj)
		p.Entry = s.jsEntry(dir, pj)
		s.addPkg(p)
	}
}

// jsKind: Next.js, a start script, a bin or a Vite app without a library
// entry point are apps; everything else is a library.
func jsKind(pj packageJSON) string {
	has := func(n string) bool {
		_, a := pj.Deps[n]
		_, b := pj.DevDeps[n]
		return a || b
	}
	libEntry := pj.Main != "" || pj.Module != "" || pj.Exports != nil || pj.Types != ""
	switch {
	case has("next"), has("expo"), has("react-native"), has("@nestjs/core"), has("@angular/core") && !libEntry:
		return kindApp
	case pj.Scripts["start"] != "", pj.Scripts["dev"] != "" && !libEntry, pj.Bin != nil:
		return kindApp
	case has("vite") && !libEntry:
		return kindApp
	}
	return kindLibrary
}

func jsFramework(deps map[string]string, desc string) string {
	if desc != "" {
		return desc
	}
	if v, ok := deps["next"]; ok {
		if m := nextMajorRe.FindStringSubmatch(v); m != nil {
			return "Next.js " + m[1]
		}
		return "Next.js"
	}
	if _, ok := deps["@nestjs/core"]; ok {
		return "NestJS"
	}
	_, react := deps["react"]
	_, vite := deps["vite"]
	switch {
	case react && vite:
		return "React · Vite"
	case react:
		return "React"
	case deps["express"] != "":
		return "Express"
	}
	return ""
}

var jsExts = []string{".ts", ".tsx", ".js", ".jsx", ".mjs", ".cjs", ".mts", ".cts", ".d.ts", ".vue", ".svelte"}

// resolveFile resolves a module path the way bundlers do: exact file, file
// plus an extension, .js written for a .ts source, or dir/index.
func (s *scan) resolveFile(p string) string {
	p = cleanRel(p)
	if p == "" {
		return ""
	}
	if s.has(p) && path.Ext(p) != "" {
		return p
	}
	base := p
	if ext := path.Ext(p); ext == ".js" || ext == ".mjs" || ext == ".cjs" || ext == ".jsx" {
		base = strings.TrimSuffix(p, ext)
	}
	for _, e := range jsExts {
		if s.has(base + e) {
			return base + e
		}
	}
	for _, e := range jsExts {
		if s.has(p + "/index" + e) {
			return p + "/index" + e
		}
	}
	return ""
}

// exportsEntry picks the file of the "." export following the usual
// condition order.
func exportsEntry(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []any:
		for _, it := range x {
			if e := exportsEntry(it); e != "" {
				return e
			}
		}
	case map[string]any:
		if dot, ok := x["."]; ok {
			return exportsEntry(dot)
		}
		for _, c := range []string{"source", "import", "module", "default", "require", "node", "browser", "types"} {
			if e := exportsEntry(x[c]); e != "" {
				return e
			}
		}
	}
	return ""
}

// jsEntry resolves the public entry of a package (exports, module, main,
// types) to a source file of the repo, mapping build dirs back to src/.
func (s *scan) jsEntry(dir string, pj packageJSON) string {
	cands := []string{exportsEntry(pj.Exports), pj.Module, pj.Main, pj.Types, pj.Typings, "src/index", "index"}
	for _, c := range cands {
		if c == "" {
			continue
		}
		c = strings.TrimPrefix(c, "./")
		if f := s.resolveFile(path.Join(dir, c)); f != "" {
			return f
		}
		for _, build := range []string{"dist/", "build/", "lib/", "out/", "esm/", "cjs/"} {
			if strings.HasPrefix(c, build) {
				rest := strings.TrimSuffix(strings.TrimSuffix(strings.TrimPrefix(c, build), ".d.ts"), path.Ext(c))
				if f := s.resolveFile(path.Join(dir, "src", rest)); f != "" {
					return f
				}
			}
		}
	}
	return ""
}

// exportsAllows reports whether the subpath sub (without "./") is exported.
// known is false when the package has no usable "exports" map.
func exportsAllows(exports any, sub string) (allowed, known bool) {
	if exports == nil {
		return false, false
	}
	m, ok := exports.(map[string]any)
	if !ok || !hasDotKeys(m) {
		return sub == "", true // a single entry: only the root is public
	}
	want := "./" + sub
	if sub == "" {
		want = "."
	}
	if v, ok := m[want]; ok {
		return v != nil, true
	}
	best, bestLen := any(nil), -1
	for k, v := range m {
		if i := strings.Index(k, "*"); i >= 0 {
			pre, suf := k[:i], k[i+1:]
			if strings.HasPrefix(want, pre) && strings.HasSuffix(want, suf) && len(want) >= len(pre)+len(suf) && len(pre) > bestLen {
				best, bestLen = v, len(pre)
			}
		} else if strings.HasSuffix(k, "/") && strings.HasPrefix(want, k) && len(k) > bestLen {
			best, bestLen = v, len(k)
		}
	}
	return bestLen >= 0 && best != nil, true
}

func hasDotKeys(m map[string]any) bool {
	for k := range m {
		if strings.HasPrefix(k, ".") {
			return true
		}
	}
	return false
}

// nxProjects registers Nx project.json projects (with or without package.json).
func (s *scan) nxProjects() {
	dirs := map[string]bool{}
	add := func(p string) {
		for d := path.Dir(p); d != "." && d != "/" && !dirs[d]; d = path.Dir(d) {
			dirs[d] = true
		}
	}
	for _, m := range s.in.Inv.Manifests {
		add(m)
	}
	for _, f := range s.in.Files {
		add(f.Path)
	}
	for p := range s.in.Sources {
		if path.Base(p) == "project.json" {
			dirs[path.Dir(p)] = true
		}
	}
	var list []string
	for d := range dirs {
		list = append(list, d)
	}
	sort.Strings(list)
	type projectJSON struct {
		Name         string   `json:"name"`
		ProjectType  string   `json:"projectType"`
		SourceRoot   string   `json:"sourceRoot"`
		ImplicitDeps []string `json:"implicitDependencies"`
		Tags         []string `json:"tags"`
	}
	implicit := map[*pkgInfo][]string{}
	for _, d := range list {
		m := path.Join(d, "project.json")
		b := s.read(m)
		if b == nil {
			continue
		}
		var pj projectJSON
		if json.Unmarshal(b, &pj) != nil {
			continue
		}
		if pj.Name == "" {
			pj.Name = path.Base(d)
		}
		p := &pkgInfo{Package: model.Package{Name: pj.Name, Dir: d, Manifest: m, Lang: langOf(s.in.Files, d, "TypeScript"), Framework: "Nx"}, eco: ecoJS}
		switch pj.ProjectType {
		case "application":
			p.Kind = kindApp
		case "library":
			p.Kind = kindLibrary
		}
		if existing := s.byDir[cleanRel(d)]; existing != nil {
			if pj.ProjectType != "" {
				existing.Kind = p.Kind
			}
			if _, taken := s.byName[pj.Name]; !taken {
				s.byName[pj.Name] = existing
			}
			implicit[existing] = pj.ImplicitDeps
			continue
		}
		root := cleanRel(pj.SourceRoot) // repo-relative in project.json
		if root == "" {
			root = path.Join(d, "src")
		}
		p.Entry = s.resolveFile(path.Join(root, "index"))
		s.addPkg(p)
		implicit[p] = pj.ImplicitDeps
	}
	// implicitDependencies name Nx projects; "!x" removes an inferred one.
	for p, deps := range implicit {
		for _, d := range deps {
			if strings.HasPrefix(d, "!") || strings.Contains(d, "*") {
				continue
			}
			p.Declared = uniqSorted(append(p.Declared, d))
		}
	}
}

// tsAlias is one compilerOptions.paths entry with repo-relative targets.
type tsAlias struct {
	pattern string
	targets []string
}

// tsAliases returns the path aliases visible from a package: its own
// tsconfig.json (following "extends"), else the root tsconfig.base.json or
// tsconfig.json.
func (s *scan) tsAliases(dir string) []tsAlias {
	if a, ok := s.tsCache[dir]; ok {
		return a
	}
	a := s.tsconfigPaths(path.Join(dir, "tsconfig.json"), 0)
	if a == nil {
		a = s.tsconfigPaths("tsconfig.base.json", 0)
	}
	if a == nil {
		a = s.tsconfigPaths("tsconfig.json", 0)
	}
	s.tsCache[dir] = a
	return a
}

func (s *scan) tsconfigPaths(file string, depth int) []tsAlias {
	b := s.read(file)
	if b == nil || depth > 4 {
		return nil
	}
	var tc struct {
		Extends         any `json:"extends"`
		CompilerOptions struct {
			BaseURL string              `json:"baseUrl"`
			Paths   map[string][]string `json:"paths"`
		} `json:"compilerOptions"`
	}
	if json.Unmarshal(jsonc(b), &tc) != nil {
		return nil
	}
	dir := path.Dir(file)
	if len(tc.CompilerOptions.Paths) == 0 {
		var ext []string
		switch e := tc.Extends.(type) {
		case string:
			ext = []string{e}
		case []any:
			ext = anyStrings(e)
		}
		for i := len(ext) - 1; i >= 0; i-- {
			if strings.HasPrefix(ext[i], ".") {
				f := joinRel(dir, ext[i])
				if !strings.HasSuffix(f, ".json") {
					f += ".json"
				}
				if a := s.tsconfigPaths(f, depth+1); a != nil {
					return a
				}
			}
		}
		return nil
	}
	base := dir
	if tc.CompilerOptions.BaseURL != "" {
		base = joinRel(dir, tc.CompilerOptions.BaseURL)
	}
	var out []tsAlias
	for pat, ts := range tc.CompilerOptions.Paths {
		a := tsAlias{pattern: pat}
		for _, t := range ts {
			if r := joinRel(base, t); r != "" {
				a.targets = append(a.targets, r)
			}
		}
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].pattern < out[j].pattern })
	if out == nil {
		out = []tsAlias{}
	}
	return out
}

// matchAlias applies the longest-prefix compilerOptions.paths pattern.
func matchAlias(aliases []tsAlias, mod string) ([]string, bool) {
	var best *tsAlias
	capture, bestLen := "", -1
	for i := range aliases {
		a := &aliases[i]
		if j := strings.Index(a.pattern, "*"); j >= 0 {
			pre, suf := a.pattern[:j], a.pattern[j+1:]
			if strings.HasPrefix(mod, pre) && strings.HasSuffix(mod, suf) && len(mod) >= len(pre)+len(suf) && len(pre) > bestLen {
				best, bestLen, capture = a, len(pre), mod[len(pre):len(mod)-len(suf)]
			}
		} else if a.pattern == mod {
			best, capture = a, "" // an exact pattern always wins
			break
		}
	}
	if best == nil {
		return nil, false
	}
	var out []string
	for _, t := range best.targets {
		out = append(out, strings.Replace(t, "*", capture, 1))
	}
	return out, true
}

// jsonc removes // and /* */ comments and trailing commas (tsconfig syntax),
// leaving string contents untouched.
func jsonc(b []byte) []byte {
	out := make([]byte, 0, len(b))
	inStr := false
	for i := 0; i < len(b); i++ {
		c := b[i]
		if inStr {
			out = append(out, c)
			if c == '\\' && i+1 < len(b) {
				i++
				out = append(out, b[i])
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		switch {
		case c == '"':
			inStr = true
			out = append(out, c)
		case c == '/' && i+1 < len(b) && b[i+1] == '/':
			for i < len(b) && b[i] != '\n' {
				i++
			}
			if i < len(b) {
				out = append(out, '\n')
			}
		case c == '/' && i+1 < len(b) && b[i+1] == '*':
			i += 2
			for i+1 < len(b) && (b[i] != '*' || b[i+1] != '/') {
				i++
			}
			i++
		case c == '}' || c == ']':
			j := len(out) - 1
			for j >= 0 && (out[j] == ' ' || out[j] == '\t' || out[j] == '\n' || out[j] == '\r') {
				j--
			}
			if j >= 0 && out[j] == ',' {
				out = append(out[:j], out[j+1:]...)
			}
			out = append(out, c)
		default:
			out = append(out, c)
		}
	}
	return out
}

// jsTargets resolves a JS/TS import to workspace packages: relative paths,
// tsconfig path aliases, "@/" and "~/" aliases and bare package names.
func (s *scan) jsTargets(from *pkgInfo, im model.Import) []importTarget {
	mod := im.Module
	if mod == "" {
		return nil
	}
	// Relative imports: a cross-package relative import bypasses the public API.
	if strings.HasPrefix(mod, "./") || strings.HasPrefix(mod, "../") || mod == "." || mod == ".." {
		f := joinRel(path.Dir(im.Path), mod)
		if f == "" {
			return nil
		}
		if r := s.resolveFile(f); r != "" {
			f = r
		}
		if t := s.owner(f); t != nil && t != from {
			return []importTarget{{pkg: t, internal: true}}
		}
		return nil
	}
	if targets, ok := matchAlias(s.tsAliases(from.Dir), mod); ok {
		var out []importTarget
		for _, f := range targets {
			if r := s.resolveFile(f); r != "" {
				f = r
			}
			t := s.owner(f)
			if t == nil {
				continue
			}
			if t == from {
				return nil
			}
			sub := strings.TrimPrefix(f, t.Dir+"/")
			out = append(out, importTarget{pkg: t, internal: f != t.Entry && strings.Contains("/"+sub+"/", "/internal/")})
			break
		}
		return out
	}
	if strings.HasPrefix(mod, "@/") || strings.HasPrefix(mod, "~/") || strings.HasPrefix(mod, "#") {
		return nil // package-local alias / subpath import
	}
	var best *pkgInfo
	for _, t := range s.pkgs {
		if t.eco != ecoJS {
			continue
		}
		if (mod == t.Name || strings.HasPrefix(mod, t.Name+"/")) && (best == nil || len(t.Name) > len(best.Name)) {
			best = t
		}
	}
	if best == nil {
		return nil
	}
	sub := strings.TrimPrefix(strings.TrimPrefix(mod, best.Name), "/")
	return []importTarget{{pkg: best, internal: s.jsDeepImport(best, sub)}}
}

// jsDeepImport reports whether importing pkg/sub bypasses the public API.
func (s *scan) jsDeepImport(t *pkgInfo, sub string) bool {
	if sub == "" {
		return false
	}
	if allowed, known := exportsAllows(t.exports, sub); known {
		return !allowed
	}
	if t.Entry != "" {
		if f := s.resolveFile(path.Join(t.Dir, sub)); f != "" && f == t.Entry {
			return false
		}
	}
	return strings.HasPrefix(sub, "src/") || strings.Contains(sub, "internal") || strings.HasPrefix(sub, "lib/")
}

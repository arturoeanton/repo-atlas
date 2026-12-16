package monorepo

import (
	"path"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// goDirective is one directive of a go.work or go.mod file, with block
// forms ("use ( … )") flattened to one entry per line.
type goDirective struct {
	verb string
	args []string
}

// parseGoDirectives tokenizes go.work / go.mod: strips // comments, expands
// "verb ( … )" blocks and unquotes "quoted" arguments.
func parseGoDirectives(b []byte) []goDirective {
	var out []goDirective
	block := ""
	for _, ln := range strings.Split(string(b), "\n") {
		if i := strings.Index(ln, "//"); i >= 0 {
			ln = ln[:i]
		}
		f := strings.Fields(ln)
		if len(f) == 0 {
			continue
		}
		for i := range f {
			f[i] = strings.Trim(f[i], "\"`")
		}
		if block != "" {
			if f[0] == ")" {
				block = ""
				continue
			}
			out = append(out, goDirective{verb: block, args: f})
			continue
		}
		if len(f) >= 2 && f[len(f)-1] == "(" {
			block = f[0]
			continue
		}
		if len(f) == 1 && len(f[0]) > 1 && strings.HasSuffix(f[0], "(") { // "use(" glued
			block = strings.TrimSuffix(f[0], "(")
			continue
		}
		out = append(out, goDirective{verb: f[0], args: f[1:]})
	}
	return out
}

// goReplace parses "old [v] => new [v]" and returns old and a local
// directory (relative to base) when the replacement is a filesystem path.
func goReplace(args []string, base string) (mod, dir string) {
	i := -1
	for j, a := range args {
		if a == "=>" {
			i = j
		}
	}
	if i < 1 || i+1 >= len(args) {
		return "", ""
	}
	target := args[i+1]
	if !strings.HasPrefix(target, "./") && !strings.HasPrefix(target, "../") && target != "." && target != ".." {
		return "", ""
	}
	return args[0], joinRel(base, target)
}

// goWork registers the modules of a go.work file and their go.mod requires.
func (s *scan) goWork() {
	b := s.read("go.work")
	if b == nil {
		return
	}
	aliases := map[string]string{} // module path -> dir
	var uses []string
	for _, d := range parseGoDirectives(b) {
		switch d.verb {
		case "use":
			for _, a := range d.args {
				if dir := joinRel(".", a); dir != "" {
					uses = append(uses, dir)
				}
			}
		case "replace":
			if mod, dir := goReplace(d.args, "."); mod != "" && dir != "" {
				aliases[mod] = dir
			}
		}
	}
	for _, dir := range uses {
		gm := s.read(path.Join(dir, "go.mod"))
		if gm == nil {
			continue
		}
		var modPath string
		var reqs []string
		for _, d := range parseGoDirectives(gm) {
			switch d.verb {
			case "module":
				if len(d.args) > 0 {
					modPath = d.args[0]
				}
			case "require":
				if len(d.args) >= 2 {
					reqs = append(reqs, d.args[0])
				}
			case "replace":
				if mod, rdir := goReplace(d.args, dir); mod != "" && rdir != "" {
					if _, ok := aliases[mod]; !ok {
						aliases[mod] = rdir
					}
				}
			}
		}
		if modPath == "" {
			continue
		}
		s.addPkg(&pkgInfo{Package: model.Package{Name: modPath, Dir: dir, Manifest: path.Join(dir, "go.mod"), Lang: "Go", Layer: "go.work", Framework: "Go · módulo", Declared: uniqSorted(reqs)}, eco: ecoGo})
	}
	// A replace => ./dir makes the module path an alias of that package.
	for mod, dir := range aliases {
		if p := s.byDir[dir]; p != nil && p.eco == ecoGo && mod != p.Name {
			p.aliases = append(p.aliases, mod)
			if _, taken := s.byName[mod]; !taken {
				s.byName[mod] = p
			}
		}
	}
}

// goTargets matches a Go import path against the module paths (and replace
// aliases) of the workspace; the longest module path wins.
func (s *scan) goTargets(mod string) []importTarget {
	var best *pkgInfo
	bestName := ""
	for _, t := range s.pkgs {
		if t.eco != ecoGo {
			continue
		}
		for _, n := range append([]string{t.Name}, t.aliases...) {
			if (mod == n || strings.HasPrefix(mod, n+"/")) && len(n) > len(bestName) {
				best, bestName = t, n
			}
		}
	}
	if best == nil {
		return nil
	}
	sub := strings.TrimPrefix(strings.TrimPrefix(mod, bestName), "/")
	return []importTarget{{pkg: best, internal: strings.Contains("/"+sub+"/", "/internal/")}}
}

package monorepo

import (
	"path"
	"strings"
)

// workspaceGlobs holds the include and exclude ("!pattern") globs of a JS
// workspace (pnpm-workspace.yaml, package.json workspaces, lerna.json).
type workspaceGlobs struct {
	include, exclude []string
}

func (w *workspaceGlobs) add(patterns ...string) {
	for _, g := range patterns {
		g = strings.TrimSpace(g)
		neg := strings.HasPrefix(g, "!")
		g = normGlob(strings.TrimPrefix(g, "!"))
		if g == "" {
			continue
		}
		if neg {
			w.exclude = append(w.exclude, g)
		} else {
			w.include = append(w.include, g)
		}
	}
}

func (w *workspaceGlobs) empty() bool { return len(w.include) == 0 }

// match reports whether dir is a workspace member: it must match an include
// glob and no exclude glob.
func (w *workspaceGlobs) match(dir string) bool {
	in := false
	for _, g := range w.include {
		if globMatch(g, dir) {
			in = true
			break
		}
	}
	if !in {
		return false
	}
	for _, g := range w.exclude {
		if globMatch(g, dir) {
			return false
		}
	}
	return true
}

func normGlob(g string) string {
	g = strings.TrimPrefix(strings.TrimSpace(g), "./")
	g = strings.TrimSuffix(g, "/package.json")
	return strings.TrimSuffix(g, "/")
}

// globMatch matches a slash-separated path against a glob where "**" matches
// zero or more whole segments and every other segment uses path.Match.
func globMatch(pattern, name string) bool {
	return matchSegs(strings.Split(pattern, "/"), strings.Split(name, "/"))
}

func matchSegs(ps, ns []string) bool {
	for len(ps) > 0 {
		if ps[0] == "**" {
			rest := ps[1:]
			for i := 0; i <= len(ns); i++ {
				if matchSegs(rest, ns[i:]) {
					return true
				}
			}
			return false
		}
		if len(ns) == 0 {
			return false
		}
		if ok, err := path.Match(ps[0], ns[0]); err != nil || !ok {
			return false
		}
		ps, ns = ps[1:], ns[1:]
	}
	return len(ns) == 0
}

package detect

import (
	"sort"
	"strings"
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/symbols"
)

// runSrc extracts facts from inline sources with the same tree-sitter path
// the pipeline uses and runs detection over them.
func runSrc(t *testing.T, files map[string]string, cfg ...model.Config) Result {
	t.Helper()
	return runSrcWith(t, files, func(in *Input) {
		if len(cfg) > 0 {
			in.Config = cfg[0]
		}
	})
}

// runSrcWith is runSrc with a hook to adjust the input (inventory, config…).
func runSrcWith(t *testing.T, files map[string]string, adjust func(*Input)) Result {
	t.Helper()
	var facts model.Facts
	sources := map[string][]byte{}
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		src := []byte(files[p])
		sources[p] = src
		f, err := symbols.ExtractFile(symbols.LangKeyForPath(p), p, src)
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		facts.Functions = append(facts.Functions, f.Functions...)
		facts.Calls = append(facts.Calls, f.Calls...)
		facts.Annotations = append(facts.Annotations, f.Annotations...)
		facts.Imports = append(facts.Imports, f.Imports...)
		facts.Enums = append(facts.Enums, f.Enums...)
		facts.Consts = append(facts.Consts, f.Consts...)
		facts.Classes = append(facts.Classes, f.Classes...)
	}
	in := Input{Repo: "r", Facts: facts, Sources: sources}
	adjust(&in)
	return Run(in)
}

// routes lists "METHOD /route" of the HTTP entries, sorted.
func routes(r Result) []string {
	var out []string
	for _, e := range r.Entries {
		if e.Kind == model.EntryHTTP {
			out = append(out, e.Method+" "+e.Route)
		}
	}
	sort.Strings(out)
	return out
}

func wantSet(t *testing.T, got []string, want ...string) {
	t.Helper()
	sort.Strings(want)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

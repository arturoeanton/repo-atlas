package inspect

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/datamodel"
	"github.com/arturoeanton/repo-atlas/internal/analysis/detect"
	"github.com/arturoeanton/repo-atlas/internal/analysis/findings"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/symbols"
	"github.com/arturoeanton/repo-atlas/internal/graph"
)

// repoFrom builds a repo result from inline sources with the same
// tree-sitter extraction and detection the pipeline uses.
func repoFrom(t *testing.T, files map[string]string) ([]model.RepoResult, map[string]map[string][]byte) {
	t.Helper()
	return repoNamed(t, "r", files)
}

// repoNamed is repoFrom with the repo name.
func repoNamed(t *testing.T, name string, files map[string]string) ([]model.RepoResult, map[string]map[string][]byte) {
	t.Helper()
	var facts model.Facts
	src := map[string][]byte{}
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		src[p] = []byte(files[p])
		if symbols.LangKeyForPath(p) == "" {
			continue
		}
		f, err := symbols.ExtractFile(symbols.LangKeyForPath(p), p, src[p])
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		facts.Functions = append(facts.Functions, f.Functions...)
		facts.Calls = append(facts.Calls, f.Calls...)
		facts.Annotations = append(facts.Annotations, f.Annotations...)
		facts.Imports = append(facts.Imports, f.Imports...)
		facts.Consts = append(facts.Consts, f.Consts...)
		facts.Classes = append(facts.Classes, f.Classes...)
	}
	d := detect.Run(detect.Input{Repo: name, Facts: facts, Sources: src})
	r := model.RepoResult{Repo: model.RepoRef{Name: name}, Facts: facts, Entries: d.Entries, Outbounds: d.Outbounds}
	r.Findings = findings.Run(findings.Input{Repo: name, Kind: model.KindService, Facts: facts, Entries: d.Entries, Outbounds: d.Outbounds, Sources: src})
	return []model.RepoResult{r}, map[string]map[string][]byte{name: src}
}

func secOf(t *testing.T, files map[string]string) Inspection {
	t.Helper()
	repos, src := repoFrom(t, files)
	dm := datamodel.Build(repos, src, graph.Build(repos))
	return Security(repos, src, dm)
}

func qualOf(t *testing.T, files map[string]string) Inspection {
	t.Helper()
	repos, src := repoFrom(t, files)
	return Quality(repos, src)
}

// rulesOf lists "rule:path:line" of every finding.
func rulesOf(in Inspection) []string {
	var out []string
	for _, f := range in.Findings {
		out = append(out, fmt.Sprintf("%s:%s:%d", f.Rule, f.Evidence.Path, f.Evidence.Line))
	}
	return out
}

func find(in Inspection, rule string) *Finding {
	for i := range in.Findings {
		if in.Findings[i].Rule == rule {
			return &in.Findings[i]
		}
	}
	return nil
}

// expect checks that rule fires (want) or not, and returns the finding.
func expect(t *testing.T, in Inspection, rule string, want bool) *Finding {
	t.Helper()
	f := find(in, rule)
	if want && f == nil {
		t.Errorf("quiero %s; hallazgos: %v", rule, rulesOf(in))
	}
	if !want && f != nil {
		t.Errorf("no quiero %s; hallazgos: %v", rule, rulesOf(in))
	}
	return f
}

func noSecretIn(t *testing.T, in Inspection, secret string) {
	t.Helper()
	b, _ := json.Marshal(in)
	if strings.Contains(string(b), secret) {
		t.Errorf("el JSON contiene el secreto %q", secret)
	}
}

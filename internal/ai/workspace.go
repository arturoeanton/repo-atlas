package ai

import (
	"context"
	"sort"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/datamodel"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/pipeline"
	"github.com/arturoeanton/repo-atlas/internal/analysis/states"
	"github.com/arturoeanton/repo-atlas/internal/metrics"
)

// Workspace is the analysis the AI works on. Sources hold the analyzed text
// files (repo -> path -> content); the AI only sees them through tools.
type Workspace struct {
	Slug     string
	Result   *pipeline.WorkspaceResult
	Delivery *metrics.DeliveryRaw
	// Allowed restricts tools to repos the user can see (nil = all).
	Allowed map[string]bool
	// DataModelAI is the cached AI completion of the data model (nil = none).
	DataModelAI *datamodel.AIPatch
	// StatesAI and URLAI are the cached completions of «Estados» and of the
	// dynamic URLs of «Secuencia» (nil = none); tools show them merged.
	StatesAI *states.AIPatch
	URLAI    *URLPatch
}

// LoadCompletions fills the cached AI completions (verified against the
// code) so the tools answer with the same model the views show.
func (w *Workspace) LoadCompletions(ctx context.Context, cache Cache) {
	if cache == nil || w == nil || w.Result == nil {
		return
	}
	base := &Workspace{Result: w.Result}
	if w.DataModelAI == nil {
		w.DataModelAI = LoadDataModelAI(ctx, cache, base)
	}
	if w.StatesAI == nil {
		w.StatesAI = LoadStatesAI(ctx, cache, base)
	}
	if w.URLAI == nil {
		w.URLAI = LoadURLAI(ctx, cache, base)
	}
}

// SHAs identifies the analyzed state (cache key component).
func (w *Workspace) SHAs() string {
	var xs []string
	for _, r := range w.Result.Repos {
		xs = append(xs, r.Repo.Name+"@"+r.CommitSHA)
	}
	sort.Strings(xs)
	return strings.Join(xs, ",")
}

func (w *Workspace) repos() []model.RepoResult {
	var out []model.RepoResult
	for _, r := range w.Result.Repos {
		if w.Allowed == nil || w.Allowed[r.Repo.Name] {
			out = append(out, r)
		}
	}
	return out
}

func (w *Workspace) repo(name string) *model.RepoResult {
	for i := range w.Result.Repos {
		r := &w.Result.Repos[i]
		if r.Repo.Name == name && (w.Allowed == nil || w.Allowed[name]) {
			return r
		}
	}
	return nil
}

// FileLines returns the number of lines of a file, or -1 if it does not exist.
func (w *Workspace) FileLines(repo, path string) int {
	src, ok := w.Result.Sources[repo][path]
	if !ok || (w.Allowed != nil && !w.Allowed[repo]) {
		return -1
	}
	return strings.Count(string(src), "\n") + 1
}

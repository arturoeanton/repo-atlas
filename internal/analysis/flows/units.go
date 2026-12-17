package flows

import (
	"sort"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/symbols"
)

// Unit is a component of a repo's code, whether or not a flow crosses it:
// a class, or a file of functions, with the layer its name and place give
// it.
type Unit struct {
	ID    string
	Label string
	Layer string
	Repo  string
	Path  string
	Line  int
	Funcs int
}

// structural are the layers that are parts of the architecture: what
// receives, decides and stores. Models, configuration, utilities and what no
// rule names are code, not components of a C4 diagram.
var structural = map[string]bool{LayerController: true, LayerMiddleware: true, LayerService: true, LayerPort: true, LayerRepository: true}

// Units lists the structural components of a repo, from its functions:
// the same identity and layer a flow gives them when it crosses them.
// Tests are left out.
func Units(r model.RepoResult) []Unit {
	byID := map[string]*Unit{}
	// A file whose functions are methods of its classes is those classes:
	// the free functions beside them (the wiring of its routes, a
	// constructor) are not one more component.
	classed := map[string]bool{}
	for _, f := range r.Facts.Functions {
		if f.Class != "" {
			classed[f.Path] = true
		}
	}
	for _, f := range r.Facts.Functions {
		if f.Test || symbols.IsTestPath(f.Path) || f.Class == "" && classed[f.Path] {
			continue
		}
		c := componentOf(r.Repo.Name, f)
		if !structural[c.layer] {
			continue
		}
		id := ComponentID(r.Repo.Name, c.key)
		u := byID[id]
		if u == nil {
			u = &Unit{ID: id, Label: c.label, Layer: c.layer, Repo: r.Repo.Name, Path: f.Path, Line: f.Start}
			byID[id] = u
		}
		if f.Path < u.Path || f.Path == u.Path && f.Start < u.Line {
			u.Path, u.Line = f.Path, f.Start
		}
		u.Funcs++
	}
	out := make([]Unit, 0, len(byID))
	for _, u := range byID {
		out = append(out, *u)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// UnitIndex finds the component a line of code belongs to.
type UnitIndex struct {
	byPath map[string][]model.Function // repo|path -> its functions
}

// NewUnitIndex indexes the functions of the repos.
func NewUnitIndex(repos []model.RepoResult) *UnitIndex {
	ix := &UnitIndex{byPath: map[string][]model.Function{}}
	for _, r := range repos {
		for _, f := range r.Facts.Functions {
			k := r.Repo.Name + "|" + f.Path
			ix.byPath[k] = append(ix.byPath[k], f)
		}
	}
	return ix
}

// At is the component whose code holds a line: the class of the innermost
// function around it, or its file. A line outside every function belongs
// to none.
func (ix *UnitIndex) At(repo, p string, line int) (Unit, bool) {
	var best *model.Function
	fs := ix.byPath[repo+"|"+p]
	for i := range fs {
		f := &fs[i]
		if f.Start <= line && line <= max(f.End, f.Start) && (best == nil || f.End-f.Start < best.End-best.Start) {
			best = f
		}
	}
	if best == nil {
		return Unit{}, false
	}
	c := componentOf(repo, *best)
	return Unit{ID: ComponentID(repo, c.key), Label: c.label, Layer: c.layer, Repo: repo, Path: p, Line: best.Start, Funcs: 1}, true
}

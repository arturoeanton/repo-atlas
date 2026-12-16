package people

import (
	"sort"
	"strings"
)

// Person returns a contributor by id.
func (r *Repo) Person(id string) *Person {
	for i := range r.Contributors {
		if r.Contributors[i].ID == id {
			return &r.Contributors[i]
		}
	}
	return nil
}

// File returns the people context of a file (nil when it was not analyzed).
func (r *Repo) File(path string) *File {
	i := sort.Search(len(r.Files), func(i int) bool { return r.Files[i].Path >= path })
	if i < len(r.Files) && r.Files[i].Path == path {
		return &r.Files[i]
	}
	return nil
}

// Area returns an area by path.
func (r *Repo) Area(path string) *Area {
	for i := range r.Areas {
		if r.Areas[i].Path == path {
			return &r.Areas[i]
		}
	}
	return nil
}

// AreaFor returns the deepest analyzed area that contains path.
func (r *Repo) AreaFor(path string) *Area {
	var best *Area
	for i := range r.Areas {
		a := &r.Areas[i]
		if path == a.Path || strings.HasPrefix(path, a.Path+"/") {
			if best == nil || len(a.Path) > len(best.Path) {
				best = a
			}
		}
	}
	return best
}

// LineOrigin is who brought a line, from the stored blame.
type LineOrigin struct {
	// Blamed is false when the file was not among the blamed files.
	Blamed bool `json:"blamed"`
	// PreWindow: the line is older than the analyzed history.
	PreWindow bool       `json:"pre_window"`
	Commit    *CommitRef `json:"commit,omitempty"`
}

// Line returns the origin of a line of a blamed file.
func (r *Repo) Line(path string, line int) LineOrigin {
	for _, b := range r.Blame {
		if b.Path != path {
			continue
		}
		for _, rg := range b.Ranges {
			if int(rg[0]) <= line && line <= int(rg[1]) {
				if rg[2] < 0 || int(rg[2]) >= len(r.BlameCommits) {
					return LineOrigin{Blamed: true, PreWindow: true}
				}
				c := r.BlameCommits[rg[2]]
				return LineOrigin{Blamed: true, Commit: &c}
			}
		}
		return LineOrigin{Blamed: true}
	}
	return LineOrigin{}
}

// Filter keeps the repos the user can see.
func (w Workspace) Filter(visible func(string) bool) Workspace {
	out := Workspace{Repos: []Repo{}}
	for _, r := range w.Repos {
		if visible(r.Repo) {
			out.Repos = append(out.Repos, r)
		}
	}
	return out
}

// Repo returns the people data of a repo.
func (w *Workspace) Repo(name string) *Repo {
	for i := range w.Repos {
		if w.Repos[i].Repo == name {
			return &w.Repos[i]
		}
	}
	return nil
}

// Public returns a copy without the raw blame (served on demand by line).
func (r Repo) Public() Repo {
	r.Blame, r.BlameCommits = nil, nil
	return r
}

// Normalize replaces nil lists with empty ones (results from a failed or
// older stage), so the API always returns lists.
func (r *Repo) Normalize() {
	if r.Weekly == nil {
		r.Weekly = []Week{}
	}
	if r.Calendar == nil {
		r.Calendar = []Day{}
	}
	if r.Contributors == nil {
		r.Contributors = []Person{}
	}
	if r.Areas == nil {
		r.Areas = []Area{}
	}
	if r.Files == nil {
		r.Files = []File{}
	}
	if r.Notes == nil {
		r.Notes = []Note{}
	}
	if !r.Available && r.Reason == "" {
		r.Reason = "Este repo no tiene historial git disponible (p. ej. se analizó una copia sin .git)."
	}
	for i := range r.Contributors {
		p := &r.Contributors[i]
		if p.Areas == nil {
			p.Areas = []AreaShare{}
		}
		if p.Languages == nil {
			p.Languages = []string{}
		}
		if p.Recent == nil {
			p.Recent = []CommitRef{}
		}
		if p.Weekly == nil {
			p.Weekly = []int{}
		}
	}
	for i := range r.Areas {
		a := &r.Areas[i]
		if a.Experts == nil {
			a.Experts = []Expert{}
		}
		if a.DeclaredOwners == nil {
			a.DeclaredOwners = []string{}
		}
		if a.Recent == nil {
			a.Recent = []CommitRef{}
		}
	}
	for i := range r.Files {
		f := &r.Files[i]
		if f.Experts == nil {
			f.Experts = []Expert{}
		}
		if f.DeclaredOwners == nil {
			f.DeclaredOwners = []string{}
		}
	}
}

// Package metrics aggregates code health per repo, hotspots (changes ×
// complexity) and delivery metrics (DORA and PR flow) from the GitHub API.
package metrics

import (
	"math"
	"path"
	"sort"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// RepoHealth is a row of the code-health table.
type RepoHealth struct {
	Repo           string   `json:"repo"`
	RepoID         int64    `json:"repo_id"`
	Lang           string   `json:"lang"`
	LOC            int      `json:"loc"`
	AvgComplexity  *float64 `json:"avg_complexity"`
	DuplicationPct *float64 `json:"duplication_pct"`
	Coverage       *float64 `json:"coverage"`
	OutdatedDeps   *int     `json:"outdated_deps"`
	BusFactor      *int     `json:"bus_factor"`
	FanIn          int      `json:"fan_in"`
	FanOut         int      `json:"fan_out"`
	Health         int      `json:"health"`
	Flags          []string `json:"flags"` // fields out of the team threshold
}

// Hotspot is a file that changes a lot and is complex.
type Hotspot struct {
	Repo       string  `json:"repo"`
	Path       string  `json:"path"`
	File       string  `json:"file"`
	Changes    int     `json:"changes"`
	Complexity int     `json:"complexity"`
	Score      float64 `json:"score"`
	Relative   float64 `json:"relative"`
}

// CodeHealth is the workspace-level code metrics.
type CodeHealth struct {
	Repos        []RepoHealth `json:"repos"`
	Hotspots     []Hotspot    `json:"hotspots"`
	Thresholds   Thresholds   `json:"thresholds"`
	GitAvailable bool         `json:"git_available"`
}

// Thresholds mark a value in red in the UI.
type Thresholds struct {
	AvgComplexity  float64 `json:"avg_complexity"`
	DuplicationPct float64 `json:"duplication_pct"`
	Coverage       float64 `json:"coverage"`
	BusFactor      int     `json:"bus_factor"`
}

// DefaultThresholds are the team defaults.
var DefaultThresholds = Thresholds{AvgComplexity: 8, DuplicationPct: 8, Coverage: 60, BusFactor: 1}

func primaryLang(r model.RepoResult) string {
	langs := ""
	n := 0
	for _, l := range r.Inventory.Languages {
		if l.Name == "SQL" || l.Name == "Shell" || (l.Name == "Protobuf" && len(r.Inventory.Languages) > 1) {
			continue
		}
		if l.Pct < 10 && n > 0 {
			continue
		}
		short := map[string]string{"TypeScript": "TS", "JavaScript": "JS"}[l.Name]
		if short == "" || len(r.Inventory.Languages) == 1 {
			short = l.Name
		}
		if n > 0 {
			langs += " · "
		}
		langs += short
		n++
		if n == 2 {
			break
		}
	}
	if n == 1 {
		for _, l := range r.Inventory.Languages {
			if l.Name != "SQL" && l.Name != "Shell" && (l.Name != "Protobuf" || len(r.Inventory.Languages) == 1) {
				return l.Name
			}
		}
	}
	return langs
}

// BuildCodeHealth computes the code-health table and hotspots.
func BuildCodeHealth(repos []model.RepoResult) CodeHealth {
	ch := CodeHealth{Thresholds: DefaultThresholds}
	for _, r := range repos {
		row := RepoHealth{Repo: r.Repo.Name, RepoID: r.Repo.ID, Lang: primaryLang(r), LOC: r.Code.LOC, Coverage: r.Code.Coverage,
			OutdatedDeps: r.Code.OutdatedDeps, BusFactor: r.Git.BusFactor, FanIn: r.Code.FanIn, FanOut: r.Code.FanOut, Health: r.Code.Health, Flags: []string{}}
		if r.Code.Functions > 0 {
			v := r.Code.AvgComplexity
			row.AvgComplexity = &v
			if v > ch.Thresholds.AvgComplexity {
				row.Flags = append(row.Flags, "avg_complexity")
			}
		}
		if r.Code.LOC > 0 {
			v := r.Code.DuplicationPct
			row.DuplicationPct = &v
			if v > ch.Thresholds.DuplicationPct {
				row.Flags = append(row.Flags, "duplication_pct")
			}
		}
		if row.Coverage != nil && *row.Coverage < ch.Thresholds.Coverage {
			row.Flags = append(row.Flags, "coverage")
		}
		if row.BusFactor != nil && *row.BusFactor <= ch.Thresholds.BusFactor && r.Git.Commits >= 20 {
			row.Flags = append(row.Flags, "bus_factor")
		}
		if r.Git.Available {
			ch.GitAvailable = true
		}
		ch.Repos = append(ch.Repos, row)
		for p, c := range r.Code.FileComplexity {
			changes := r.Git.Churn90[p]
			if changes == 0 || c == 0 {
				continue
			}
			ch.Hotspots = append(ch.Hotspots, Hotspot{Repo: r.Repo.Name, Path: p, File: path.Base(p), Changes: changes, Complexity: c, Score: float64(changes * c)})
		}
	}
	sort.Slice(ch.Hotspots, func(i, j int) bool {
		if ch.Hotspots[i].Score != ch.Hotspots[j].Score {
			return ch.Hotspots[i].Score > ch.Hotspots[j].Score
		}
		return ch.Hotspots[i].Path < ch.Hotspots[j].Path
	})
	if len(ch.Hotspots) > 8 {
		ch.Hotspots = ch.Hotspots[:8]
	}
	if len(ch.Hotspots) > 0 {
		top := ch.Hotspots[0].Score
		for i := range ch.Hotspots {
			ch.Hotspots[i].Relative = math.Round(ch.Hotspots[i].Score/top*100) / 100
		}
	}
	if ch.Hotspots == nil {
		ch.Hotspots = []Hotspot{}
	}
	if ch.Repos == nil {
		ch.Repos = []RepoHealth{}
	}
	return ch
}

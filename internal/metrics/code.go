// Package metrics aggregates code health per repo, hotspots (changes ×
// complexity) and delivery metrics (DORA and PR flow) from the GitHub API.
package metrics

import (
	"fmt"
	"math"
	"path"
	"sort"

	"github.com/arturoeanton/repo-atlas/internal/analysis/coverage"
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
	CoverageSource string   `json:"coverage_source,omitempty"`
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
	// HotspotDays is the window the hotspots count changes over.
	HotspotDays int `json:"hotspot_days"`
}

// Thresholds mark a value in red in the UI.
type Thresholds struct {
	AvgComplexity  float64 `json:"avg_complexity"`
	DuplicationPct float64 `json:"duplication_pct"`
	Coverage       float64 `json:"coverage"`
	BusFactor      int     `json:"bus_factor"`
	// BusFactorMinCommits: with fewer commits than this a low bus factor
	// says nothing yet, and is not flagged.
	BusFactorMinCommits int `json:"bus_factor_min_commits"`
}

// DefaultThresholds are the team defaults.
var DefaultThresholds = Thresholds{AvgComplexity: 8, DuplicationPct: 8, Coverage: 60, BusFactor: 1, BusFactorMinCommits: 20}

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
		row := RepoHealth{Repo: r.Repo.Name, RepoID: r.Repo.ID, Lang: primaryLang(r), LOC: r.Code.LOC, Coverage: r.Code.Coverage, CoverageSource: r.Code.CoverageSource,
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
		if row.BusFactor != nil && *row.BusFactor <= ch.Thresholds.BusFactor && r.Git.Commits >= ch.Thresholds.BusFactorMinCommits {
			row.Flags = append(row.Flags, "bus_factor")
		}
		if r.Git.Available {
			ch.GitAvailable = true
		}
		ch.Repos = append(ch.Repos, row)
	}
	ch.Hotspots, ch.HotspotDays = HotspotsFor(repos, 90, nil)
	if ch.Hotspots == nil {
		ch.Hotspots = []Hotspot{}
	}
	if ch.Repos == nil {
		ch.Repos = []RepoHealth{}
	}
	return ch
}

// churnFor is the changes per file of a repo over a period, and the period
// it really covers: an analysis made before the 30 and 365-day counts
// existed only has the 90-day one.
func churnFor(g model.GitStats, days int) (map[string]int, int) {
	switch {
	case days <= 30 && g.Churn30 != nil:
		return g.Churn30, 30
	case days >= 365 && g.Churn365 != nil:
		return g.Churn365, 365
	}
	return g.Churn90, 90
}

// HotspotsFor ranks the files that change a lot and are complex over a
// period (30, 90 or 365 days) in the given repos (nil: all), and returns
// the period the counts cover.
func HotspotsFor(repos []model.RepoResult, days int, filter map[string]bool) ([]Hotspot, int) {
	hs := []Hotspot{}
	window := 0
	for _, r := range repos {
		if filter != nil && !filter[r.Repo.Name] {
			continue
		}
		churn, w := churnFor(r.Git, days)
		if r.Git.Available {
			window = max(window, w)
		}
		for p, c := range r.Code.FileComplexity {
			changes := churn[p]
			if changes == 0 || c == 0 {
				continue
			}
			hs = append(hs, Hotspot{Repo: r.Repo.Name, Path: p, File: path.Base(p), Changes: changes, Complexity: c, Score: float64(changes * c)})
		}
	}
	if window == 0 {
		window = 90
	}
	sort.Slice(hs, func(i, j int) bool {
		if hs[i].Score != hs[j].Score {
			return hs[i].Score > hs[j].Score
		}
		if hs[i].Repo != hs[j].Repo {
			return hs[i].Repo < hs[j].Repo
		}
		return hs[i].Path < hs[j].Path
	})
	if len(hs) > 8 {
		hs = hs[:8]
	}
	if len(hs) > 0 {
		top := hs[0].Score
		for i := range hs {
			hs[i].Relative = math.Round(hs[i].Score/top*100) / 100
		}
	}
	return hs, window
}

// Source is where a group of metrics comes from and whether the analysis
// had it.
type Source struct {
	Key    string `json:"key"` // code | git | github | coverage
	Label  string `json:"label"`
	Feeds  string `json:"feeds"` // what it feeds
	State  string `json:"state"` // ok | parcial | sin_conexion | sin_datos
	Detail string `json:"detail"`
	With   int    `json:"with"`  // repos that have it
	Total  int    `json:"total"` // repos in the selection
}

// StatePartial: some repos of the selection have the source, not all.
const StatePartial = "parcial"

// CoverageOverride is a figure handed to the workspace for a repo.
type CoverageOverride struct {
	Pct    float64
	Source string
}

// ApplyCoverage returns the rows with the handed figures in place (they
// win over what the analysis found) and the coverage flag recomputed.
func ApplyCoverage(rows []RepoHealth, t Thresholds, over map[string]CoverageOverride) []RepoHealth {
	out := make([]RepoHealth, len(rows))
	for i, r := range rows {
		if o, ok := over[r.Repo]; ok {
			v := o.Pct
			r.Coverage, r.CoverageSource = &v, o.Source
		}
		flags := []string{}
		for _, f := range r.Flags {
			if f != "coverage" {
				flags = append(flags, f)
			}
		}
		if r.Coverage != nil && *r.Coverage < t.Coverage {
			flags = append(flags, "coverage")
		}
		r.Flags = flags
		out[i] = r
	}
	return out
}

// BuildSources says, for the selected repos, which sources the metrics
// have: the code itself, the git history, the GitHub API and coverage
// reports.
func BuildSources(repos []model.RepoResult, rows []RepoHealth, raw DeliveryRaw, filter map[string]bool) []Source {
	total, git, shallow := 0, 0, 0
	for _, r := range repos {
		if filter != nil && !filter[r.Repo.Name] {
			continue
		}
		total++
		if r.Git.Available {
			git++
			if r.Git.Commits <= 1 {
				shallow++
			}
		}
	}
	cov := 0
	for _, r := range rows {
		if r.Coverage != nil {
			cov++
		}
	}
	state := func(n int, none string) string {
		switch {
		case total > 0 && n == total:
			return StateOK
		case n > 0:
			return StatePartial
		}
		return none
	}
	of := func(n int) string { return fmt.Sprintf("%d de %d repos", n, total) }
	out := []Source{{Key: "code", Label: "Código", Feeds: "LOC, complejidad media, duplicación, acoplamiento y dependencias desactualizadas",
		State: StateOK, Detail: "Se calcula leyendo el código analizado; no depende de nada externo.", With: total, Total: total}}

	g := Source{Key: "git", Label: "Historial de git", Feeds: "hotspots (cambios × complejidad) y bus factor", State: state(git, StateNoData), With: git, Total: total}
	switch {
	case git == 0:
		g.Detail = "Ningún repo de la selección es un checkout de git (repos de demostración o carpetas sin historial): no hay cambios que contar."
	case shallow > 0:
		g.Detail = fmt.Sprintf("Historial local en %s; %d con un solo commit (clon superficial): sus hotspots y bus factor no son representativos.", of(git), shallow)
	default:
		g.Detail = fmt.Sprintf("Historial local en %s (git log del clon; sin llamadas externas).", of(git))
	}
	out = append(out, g)

	gh := Source{Key: "github", Label: "API de GitHub", Feeds: "DORA y flujo de pull requests", Total: total}
	failed := 0
	for r := range raw.Errors {
		if filter == nil || filter[r] {
			failed++
		}
	}
	switch {
	case !raw.Available:
		gh.State, gh.Detail = StateNoConnection, NoConnection+" Para conectarla, inicia sesión con GitHub (o configura un token con acceso de lectura a los repos) y vuelve a analizar."
	case failed > 0:
		gh.State, gh.With = StatePartial, max(total-failed, 0)
		gh.Detail = fmt.Sprintf("Conectada; %d repos no se pudieron leer (permisos o límite de la API). Leída el %s.", failed, raw.FetchedAt.Format("2006-01-02 15:04"))
	default:
		gh.State, gh.With = StateOK, total
		gh.Detail = fmt.Sprintf("Conectada: deployments, releases, workflows, pull requests e issues de incidente. Leída el %s.", raw.FetchedAt.Format("2006-01-02 15:04"))
	}
	out = append(out, gh)

	c := Source{Key: "coverage", Label: "Informes de cobertura", Feeds: "columna Cobertura", State: state(cov, StateNoData), With: cov, Total: total}
	if cov == 0 {
		c.Detail = "Ningún repo tiene un informe. Se toma, en este orden: uno cargado aquí, un artefacto de GitHub Actions cuyo nombre contenga «coverage», o un informe dentro del repo (" + coverage.Formats + ")."
	} else {
		c.Detail = "Informe en " + of(cov) + ". Se toma, en este orden: uno cargado aquí, un artefacto de GitHub Actions cuyo nombre contenga «coverage», o un informe dentro del repo."
	}
	return append(out, c)
}

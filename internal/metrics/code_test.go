package metrics

import (
	"strings"
	"testing"
	"time"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

func ip(v int) *int { return &v }

func repo(name string, git bool) model.RepoResult {
	r := model.RepoResult{Repo: model.RepoRef{Name: name}}
	r.Code = model.CodeMetrics{LOC: 1000, Functions: 10, AvgComplexity: 9, DuplicationPct: 2, FanIn: 2, FanOut: 3,
		FileComplexity: map[string]int{"a.go": 10, "b.go": 4, "quiet.go": 50}}
	if git {
		r.Git = model.GitStats{Available: true, Commits: 40, BusFactor: ip(1),
			Churn30:  map[string]int{"b.go": 5},
			Churn90:  map[string]int{"a.go": 3, "b.go": 5},
			Churn365: map[string]int{"a.go": 20, "b.go": 6}}
	}
	return r
}

// Code-only mode: no token, no git, no coverage. What the code gives is
// there; nothing else is invented and every source says why it is empty.
func TestCodeOnlyMode(t *testing.T) {
	repos := []model.RepoResult{repo("demo", false)}
	ch := BuildCodeHealth(repos)
	row := ch.Repos[0]
	if row.AvgComplexity == nil || *row.AvgComplexity != 9 || row.DuplicationPct == nil || row.LOC != 1000 || row.FanIn != 2 || row.FanOut != 3 {
		t.Fatalf("code metrics: %+v", row)
	}
	if row.Coverage != nil || row.BusFactor != nil || len(ch.Hotspots) != 0 || ch.GitAvailable {
		t.Fatalf("invented data: %+v %+v", row, ch.Hotspots)
	}
	if strings.Join(row.Flags, ",") != "avg_complexity" {
		t.Errorf("flags %v", row.Flags)
	}
	d := ComputeDelivery(DeliveryRaw{}, time.Now(), 90, nil)
	for _, c := range d.DORA {
		if c.Value != nil || c.State != StateNoConnection || c.Needs == "" || c.Why == "" {
			t.Errorf("%s: %+v", c.Key, c)
		}
	}
	if d.PRs.State != StateNoConnection || d.PRs.Needs == "" {
		t.Errorf("prs %+v", d.PRs)
	}
	got := map[string]string{}
	for _, s := range BuildSources(repos, ch.Repos, DeliveryRaw{}, nil) {
		got[s.Key] = s.State
		if s.Detail == "" || s.Feeds == "" {
			t.Errorf("%s without explanation", s.Key)
		}
	}
	want := map[string]string{"code": StateOK, "git": StateNoData, "github": StateNoConnection, "coverage": StateNoData}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("source %s: %q, want %q", k, got[k], v)
		}
	}
}

// Hotspots are changes × complexity over the chosen period, in the chosen
// repos; bus factor and coupling come through as computed.
func TestHotspotsBusFactorAndCoupling(t *testing.T) {
	repos := []model.RepoResult{repo("api", true), repo("web", true), repo("demo", false)}
	ch := BuildCodeHealth(repos)
	if !ch.GitAvailable || ch.HotspotDays != 90 {
		t.Fatalf("%+v", ch)
	}
	if bf := ch.Repos[0].BusFactor; bf == nil || *bf != 1 || !strings.Contains(strings.Join(ch.Repos[0].Flags, ","), "bus_factor") {
		t.Errorf("bus factor: %+v", ch.Repos[0])
	}
	if ch.Repos[0].FanIn != 2 || ch.Repos[0].FanOut != 3 {
		t.Errorf("coupling: %+v", ch.Repos[0])
	}
	top := func(days int, filter map[string]bool) (string, int, int) {
		hs, w := HotspotsFor(repos, days, filter)
		if len(hs) == 0 {
			return "", 0, w
		}
		if hs[0].Relative != 1 {
			t.Errorf("top is not the reference: %+v", hs[0])
		}
		for _, h := range hs {
			if h.Path == "quiet.go" || h.Repo == "demo" {
				t.Errorf("a file without changes is a hotspot: %+v", h)
			}
			if h.Score != float64(h.Changes*h.Complexity) {
				t.Errorf("score: %+v", h)
			}
		}
		return hs[0].Repo + "/" + hs[0].Path, len(hs), w
	}
	// 90 days: a.go 3×10=30 over b.go 5×4=20, in both repos.
	if p, n, w := top(90, nil); p != "api/a.go" || n != 4 || w != 90 {
		t.Errorf("90d: %s %d %d", p, n, w)
	}
	// 30 days: only b.go changed.
	if p, n, w := top(30, nil); p != "api/b.go" || n != 2 || w != 30 {
		t.Errorf("30d: %s %d %d", p, n, w)
	}
	// 12 months, one repo.
	if p, n, w := top(365, map[string]bool{"web": true}); p != "web/a.go" || n != 2 || w != 365 {
		t.Errorf("365d: %s %d %d", p, n, w)
	}
	// An analysis from before the other periods existed says what it has.
	old := repo("old", true)
	old.Git.Churn30, old.Git.Churn365 = nil, nil
	if _, w := HotspotsFor([]model.RepoResult{old}, 365, nil); w != 90 {
		t.Errorf("old analysis claims %d days", w)
	}
	// A repo without git in the selection: no hotspots, and it says so.
	if _, n, _ := top(90, map[string]bool{"demo": true}); n != 0 {
		t.Errorf("hotspots without git")
	}
}

// With GitHub and coverage: states are ok/partial, the handed figure wins
// and the flag follows it.
func TestSourcesWithExternalData(t *testing.T) {
	cov := 82.5
	a, b := repo("api", true), repo("web", true)
	a.Code.Coverage, a.Code.CoverageSource = &cov, model.CoverageFromRepo+" · coverage/lcov.info"
	repos := []model.RepoResult{a, b}
	ch := BuildCodeHealth(repos)
	if ch.Repos[0].CoverageSource == "" || ch.Repos[0].Coverage == nil {
		t.Fatalf("%+v", ch.Repos[0])
	}
	raw := DeliveryRaw{Available: true, FetchedAt: time.Date(2026, 6, 30, 10, 0, 0, 0, time.UTC), Errors: map[string]string{"web": "403"}}
	st := map[string]Source{}
	for _, s := range BuildSources(repos, ch.Repos, raw, nil) {
		st[s.Key] = s
	}
	if st["github"].State != StatePartial || st["github"].With != 1 || st["coverage"].State != StatePartial || st["coverage"].With != 1 || st["git"].State != StateOK {
		t.Errorf("%+v", st)
	}
	// Filtered to the repo that failed: nothing was read for it.
	for _, s := range BuildSources(repos, ch.Repos[:1], raw, map[string]bool{"api": true}) {
		if s.Key == "github" && s.State != StateOK {
			t.Errorf("api alone: %+v", s)
		}
	}
	rows := ApplyCoverage(ch.Repos, ch.Thresholds, map[string]CoverageOverride{"api": {Pct: 12, Source: model.CoverageFromUpload}, "web": {Pct: 90, Source: model.CoverageFromUpload}})
	if *rows[0].Coverage != 12 || !strings.Contains(strings.Join(rows[0].Flags, ","), "coverage") || *rows[1].Coverage != 90 || strings.Contains(strings.Join(rows[1].Flags, ","), "coverage") {
		t.Errorf("%+v", rows)
	}
	if *ch.Repos[0].Coverage != 82.5 || ch.Repos[1].Coverage != nil {
		t.Error("ApplyCoverage changed its input")
	}
	// Connected, nothing to compute: each card says what is missing.
	d := ComputeDelivery(DeliveryRaw{Available: true}, time.Now(), 30, nil)
	for _, c := range d.DORA {
		if c.State != StateNoData || !strings.Contains(c.Why, "GitHub está conectado") {
			t.Errorf("%s: %+v", c.Key, c)
		}
	}
}

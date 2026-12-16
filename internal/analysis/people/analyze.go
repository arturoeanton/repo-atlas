package people

import (
	"context"
	"math"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/arturoeanton/repo-atlas/internal/analysis/gitlog"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// Defaults for Options.
const (
	DefaultMaxFiles = 150
	DefaultBudget   = 90 * time.Second
	// halfLifeDays: an edit from 6 months ago counts half as much as today's.
	halfLifeDays = 180.0
	maxAreas     = 120
	maxAreaDepth = 3
	maxExperts   = 3
	minShare     = 0.08
	weeks        = 52
	// maxNoteBlames caps the single-line blames run for notes outside the
	// blamed files.
	maxNoteBlames = 60
)

// Input is one checked-out repo plus what the pipeline already knows.
type Input struct {
	Repo       string
	Dir        string
	Files      []model.FileInfo
	Sources    map[string][]byte
	Entries    []model.Entry
	Outbounds  []model.Outbound
	Functions  []model.Function
	CodeOwners []model.OwnerRule
}

// Options tune the analysis.
type Options struct {
	Now        time.Time
	MaxCommits int
	// MaxFiles is how many of the most important files are blamed.
	MaxFiles int
	// Budget bounds the time spent blaming a repo.
	Budget time.Duration
}

// Analyze computes the people context of one repo. It never fails: without
// history it returns Available false and a reason.
func Analyze(ctx context.Context, in Input, o Options) Repo {
	if o.Now.IsZero() {
		o.Now = time.Now()
	}
	if o.MaxCommits <= 0 {
		o.MaxCommits = 500
	}
	if o.MaxFiles <= 0 {
		o.MaxFiles = DefaultMaxFiles
	}
	if o.Budget <= 0 {
		o.Budget = DefaultBudget
	}
	out := Repo{Repo: in.Repo, Window: Window{Limit: o.MaxCommits}}
	empty(&out)
	if in.Dir == "" || !gitlog.IsRepoRoot(ctx, in.Dir) {
		out.Reason = "Este repo no tiene historial git disponible (p. ej. se analizó una copia sin .git)."
		return out
	}
	ids := newIdentities()
	commits, err := readHistory(ctx, in.Dir, o.MaxCommits, ids)
	if err != nil || len(commits) == 0 {
		out.Reason = "No se pudo leer el historial git de este repo."
		return out
	}
	shallow, boundary := isShallow(ctx, in.Dir)
	for i := range commits {
		if boundary[commits[i].sha] {
			// A grafted commit "adds" every file: its file list says nothing.
			commits[i].files = nil
		}
	}
	out.Available = true
	out.Window.Commits = len(commits)
	out.Window.Shallow = shallow
	out.Window.Until = commits[0].when.Format(time.DateOnly)
	out.Window.Since = commits[len(commits)-1].when.Format(time.DateOnly)
	limited := shallow || len(commits) >= o.MaxCommits
	since := commits[len(commits)-1].when
	inWindow := map[string]bool{}
	for _, c := range commits {
		inWindow[c.sha] = true
	}
	pre := func(sha string, when time.Time, isBoundary bool) bool {
		if isBoundary || boundary[sha] {
			return true
		}
		return limited && !inWindow[sha] && when.Before(since)
	}

	a := &analyzer{in: in, o: o, ids: ids, commits: commits, pre: pre, shallow: shallow}
	a.blameTop(ctx)
	a.collectNotes(ctx)
	a.finish(&out)
	return out
}

func empty(r *Repo) {
	r.Weekly, r.Calendar, r.Contributors, r.Areas, r.Files, r.Notes = []Week{}, []Day{}, []Person{}, []Area{}, []File{}, []Note{}
}

type analyzer struct {
	in      Input
	o       Options
	ids     *identities
	commits []commit
	pre     func(string, time.Time, bool) bool
	shallow bool

	blames    map[string][]blameLine // path -> lines
	budgetHit bool
	rawNotes  []rawNote
	noteBlame []*blameLine
}

// isTest mirrors the inventory flag (plus common names) for ranking/notes.
func (a *analyzer) testSet() map[string]bool {
	m := map[string]bool{}
	for _, f := range a.in.Files {
		if f.Test {
			m[f.Path] = true
		}
	}
	return m
}

// rank orders the analyzed files by importance: entry points and outbound
// calls, recent activity, functions and size. Tests and huge files go last.
func (a *analyzer) rank() []string {
	tests := a.testSet()
	score := map[string]float64{}
	lines := map[string]int{}
	for _, f := range a.in.Files {
		if f.Lang == "" || f.Lines == 0 {
			continue
		}
		lines[f.Path] = f.Lines
		score[f.Path] = math.Log2(1+float64(f.Lines)) / 2
	}
	for _, e := range a.in.Entries {
		if _, ok := score[e.Evidence.Path]; ok {
			score[e.Evidence.Path] += 3
		}
	}
	for _, ob := range a.in.Outbounds {
		if _, ok := score[ob.Evidence.Path]; ok {
			score[ob.Evidence.Path] += 1.5
		}
	}
	for _, fn := range a.in.Functions {
		if _, ok := score[fn.Path]; ok {
			score[fn.Path] += 0.2
		}
	}
	touches := map[string]int{}
	for _, c := range a.commits {
		for _, f := range c.files {
			touches[f]++
		}
	}
	for p := range score {
		score[p] += 1.5 * math.Log2(1+float64(touches[p]))
		if tests[p] {
			score[p] *= 0.3
		}
		if lines[p] > 15000 {
			score[p] = 0.01 // blame of huge files is slow and says little
		}
	}
	paths := make([]string, 0, len(score))
	for p := range score {
		if _, ok := a.in.Sources[p]; ok {
			paths = append(paths, p)
		}
	}
	sort.Slice(paths, func(i, j int) bool {
		if score[paths[i]] != score[paths[j]] {
			return score[paths[i]] > score[paths[j]]
		}
		return paths[i] < paths[j]
	})
	return paths
}

// blameTop blames the most important files within the time budget.
func (a *analyzer) blameTop(ctx context.Context) {
	a.blames = map[string][]blameLine{}
	paths := a.rank()
	if len(paths) > a.o.MaxFiles {
		paths = paths[:a.o.MaxFiles]
	}
	bctx, cancel := context.WithTimeout(ctx, a.o.Budget)
	defer cancel()
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for _, p := range paths {
		if bctx.Err() != nil {
			mu.Lock()
			a.budgetHit = true
			mu.Unlock()
			break
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(p string) {
			defer wg.Done()
			defer func() { <-sem }()
			fctx, fcancel := context.WithTimeout(bctx, 20*time.Second)
			defer fcancel()
			// identities is not concurrent-safe: parse under the lock.
			out, err := blameRaw(fctx, a.in.Dir, p, a.shallow, 0, 0)
			if err != nil {
				if bctx.Err() != nil {
					mu.Lock()
					a.budgetHit = true
					mu.Unlock()
				}
				return
			}
			mu.Lock()
			defer mu.Unlock()
			lines, _, err := parsePorcelain(out, a.ids, a.pre)
			if err == nil && len(lines) > 0 {
				a.blames[p] = lines
			}
		}(p)
	}
	wg.Wait()
}

// ageWeight is the recency weight of an edit.
func (a *analyzer) ageWeight(t time.Time) float64 {
	days := a.o.Now.Sub(t).Hours() / 24
	if days < 0 {
		days = 0
	}
	return math.Pow(0.5, days/halfLifeDays)
}

// areasOf returns the directories (up to maxAreaDepth) that contain p.
func areasOf(p string) []string {
	dir := path.Dir(p)
	if dir == "." || dir == "/" {
		return nil
	}
	segs := strings.Split(dir, "/")
	if len(segs) > maxAreaDepth {
		segs = segs[:maxAreaDepth]
	}
	out := make([]string, 0, len(segs))
	for i := range segs {
		out = append(out, strings.Join(segs[:i+1], "/"))
	}
	return out
}

type knowledge struct {
	hist      map[string]float64 // root key -> recency-weighted commits
	lines     map[string]int     // root key -> current lines (blame)
	preLines  int
	allLines  int
	lastTouch map[string]time.Time
	commits   map[string]bool // shas touching the path
	recent    []commit
	files     map[string]bool
}

func newKnowledge() *knowledge {
	return &knowledge{hist: map[string]float64{}, lines: map[string]int{}, lastTouch: map[string]time.Time{}, commits: map[string]bool{}, files: map[string]bool{}}
}

func (k *knowledge) experts(bots func(string) bool, id func(string) string) ([]Expert, float64) {
	type cand struct {
		key   string
		score float64
		lines *float64
	}
	var sumH float64
	for key, h := range k.hist {
		if !bots(key) {
			sumH += h
		}
	}
	attributed := k.allLines - k.preLines
	keys := map[string]bool{}
	for key := range k.hist {
		keys[key] = true
	}
	for key := range k.lines {
		keys[key] = true
	}
	var cs []cand
	var total float64
	for key := range keys {
		if bots(key) {
			continue
		}
		var h, b float64
		if sumH > 0 {
			h = k.hist[key] / sumH
		}
		var lp *float64
		if attributed > 0 {
			b = float64(k.lines[key]) / float64(attributed)
			v := round2(float64(k.lines[key]) / float64(k.allLines))
			lp = &v
		}
		s := h
		switch {
		case attributed > 0 && sumH > 0:
			s = 0.55*b + 0.45*h
		case attributed > 0:
			s = b
		}
		if s <= 0 {
			continue
		}
		total += s
		cs = append(cs, cand{key, s, lp})
	}
	sort.Slice(cs, func(i, j int) bool {
		if cs[i].score != cs[j].score {
			return cs[i].score > cs[j].score
		}
		return cs[i].key < cs[j].key
	})
	var out []Expert
	for _, c := range cs {
		share := c.score / total
		if len(out) >= maxExperts || (share < minShare && len(out) > 0) {
			break
		}
		e := Expert{ID: id(c.key), Share: round2(share), Lines: c.lines}
		if t, ok := k.lastTouch[c.key]; ok {
			e.LastTouch = t.Format(time.DateOnly)
		}
		out = append(out, e)
	}
	pre := 0.0
	if k.allLines > 0 {
		pre = round2(float64(k.preLines) / float64(k.allLines))
	}
	if out == nil {
		out = []Expert{}
	}
	return out, pre
}

func round2(f float64) float64 { return math.Round(f*100) / 100 }

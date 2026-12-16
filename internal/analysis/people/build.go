package people

import (
	"context"
	"math"
	"sort"
	"strings"
	"time"
)

// Days and weeks are the author's own calendar days (the commit's timezone),
// as git log and GitHub's contribution graph show them: a commit made at
// 22:10 -03:00 on Dec 1 belongs to Dec 1, not to Dec 2 in UTC.
func monday(t time.Time) time.Time {
	d := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	wd := (int(d.Weekday()) + 6) % 7 // Monday = 0
	return d.AddDate(0, 0, -wd)
}

func day(t time.Time) string { return t.Format(time.DateOnly) }

// finish turns the history and blames into the stored Repo.
func (a *analyzer) finish(out *Repo) {
	root := a.ids.root
	id := func(key string) string { return PersonID(root(key)) }
	bot := func(key string) bool { return a.ids.isBot(root(key)) }

	// Activity series: 52 weeks ending this week (or at the last commit when
	// the repo has been quiet for longer than that).
	end := monday(a.o.Now)
	if last := monday(a.commits[0].when); last.Before(end.AddDate(0, 0, -7*(weeks-1))) {
		end = last
	}
	start := end.AddDate(0, 0, -7*(weeks-1))
	out.Weekly = make([]Week, weeks)
	weekAuthors := make([]map[string]bool, weeks)
	for i := range out.Weekly {
		out.Weekly[i] = Week{Week: day(start.AddDate(0, 0, 7*i))}
		weekAuthors[i] = map[string]bool{}
	}
	days := map[string]int{}
	weekIdx := func(t time.Time) int {
		d := monday(t).Sub(start).Hours() / 24 / 7
		i := int(math.Round(d))
		if i < 0 || i >= weeks {
			return -1
		}
		return i
	}

	lang := map[string]string{}
	for _, f := range a.in.Files {
		lang[f.Path] = f.Lang
	}

	type personAcc struct {
		commits     int
		first, last time.Time
		recent      []CommitRef
		weekly      []int
		langs       map[string]int
	}
	people := map[string]*personAcc{}
	fileK := map[string]*knowledge{}
	areaK := map[string]*knowledge{}
	getK := func(m map[string]*knowledge, k string) *knowledge {
		x := m[k]
		if x == nil {
			x = newKnowledge()
			m[k] = x
		}
		return x
	}
	ref := func(c commit) CommitRef {
		return CommitRef{SHA: c.sha, Subject: c.subject, Author: id(c.key), Date: day(c.when)}
	}

	for _, c := range a.commits { // newest first
		r := root(c.key)
		p := people[r]
		if p == nil {
			p = &personAcc{weekly: make([]int, weeks), langs: map[string]int{}, last: c.when}
			people[r] = p
		}
		p.commits++
		p.first = c.when
		if len(p.recent) < 5 {
			p.recent = append(p.recent, ref(c))
		}
		if i := weekIdx(c.when); i >= 0 {
			out.Weekly[i].Commits++
			weekAuthors[i][r] = true
			p.weekly[i]++
			days[day(c.when)]++
		}
		w := a.ageWeight(c.when)
		touched := map[string]bool{}
		for _, f := range c.files {
			if l := lang[f]; l != "" {
				p.langs[l]++
			}
			fk := getK(fileK, f)
			fk.hist[r] += w
			if _, ok := fk.lastTouch[r]; !ok {
				fk.lastTouch[r] = c.when
			}
			if !fk.commits[c.sha] {
				fk.commits[c.sha] = true
				if len(fk.recent) < 3 {
					fk.recent = append(fk.recent, c)
				}
			}
			for _, ar := range areasOf(f) {
				ak := getK(areaK, ar)
				ak.files[f] = true
				if touched[ar] {
					continue
				}
				touched[ar] = true
				ak.hist[r] += w
				if _, ok := ak.lastTouch[r]; !ok {
					ak.lastTouch[r] = c.when
				}
				ak.commits[c.sha] = true
				if len(ak.recent) < 3 {
					ak.recent = append(ak.recent, c)
				}
			}
		}
	}
	for i := range out.Weekly {
		out.Weekly[i].Authors = len(weekAuthors[i])
	}
	for d, n := range days {
		out.Calendar = append(out.Calendar, Day{Date: d, Commits: n})
	}
	sort.Slice(out.Calendar, func(i, j int) bool { return out.Calendar[i].Date < out.Calendar[j].Date })

	// Blame: current lines per person, per file and per area.
	blamed := make([]string, 0, len(a.blames))
	for p := range a.blames {
		blamed = append(blamed, p)
	}
	sort.Strings(blamed)
	commitIdx := map[string]int32{}
	for _, p := range blamed {
		lines := a.blames[p]
		fk := getK(fileK, p)
		fb := FileBlame{Path: p}
		for i, l := range lines {
			r := root(l.key)
			fk.allLines++
			ars := areasOf(p)
			if l.preWindow {
				fk.preLines++
			} else {
				if people[r] == nil {
					people[r] = &personAcc{weekly: make([]int, weeks), langs: map[string]int{}, first: l.when, last: l.when}
				}
				fk.lines[r]++
				if t, ok := fk.lastTouch[r]; !ok || l.when.After(t) {
					fk.lastTouch[r] = l.when
				}
			}
			for _, ar := range ars {
				ak := getK(areaK, ar)
				ak.files[p] = true
				ak.allLines++
				if l.preWindow {
					ak.preLines++
				} else {
					ak.lines[r]++
					if t, ok := ak.lastTouch[r]; !ok || l.when.After(t) {
						ak.lastTouch[r] = l.when
					}
				}
			}
			ci := int32(-1)
			if !l.preWindow {
				x, ok := commitIdx[l.sha]
				if !ok {
					x = int32(len(out.BlameCommits))
					commitIdx[l.sha] = x
					out.BlameCommits = append(out.BlameCommits, CommitRef{SHA: l.sha, Subject: l.subject, Author: id(l.key), Date: day(l.when)})
				}
				ci = x
			}
			n := int32(i + 1)
			if k := len(fb.Ranges); k > 0 && fb.Ranges[k-1][2] == ci && fb.Ranges[k-1][1] == n-1 {
				fb.Ranges[k-1][1] = n
			} else {
				fb.Ranges = append(fb.Ranges, [3]int32{n, n, ci})
			}
		}
		out.Blame = append(out.Blame, fb)
	}
	out.BlamedFiles = len(blamed)
	out.BudgetHit = a.budgetHit

	// Areas: the most active directories (and their parents).
	analyzedIn := map[string]int{}
	for _, f := range a.in.Files {
		for _, ar := range areasOf(f.Path) {
			analyzedIn[ar]++
		}
	}
	type areaScore struct {
		path  string
		score float64
	}
	var scored []areaScore
	for p, k := range areaK {
		s := float64(len(k.commits)) + float64(k.allLines)/200
		scored = append(scored, areaScore{p, s})
	}
	sort.Slice(scored, func(i, j int) bool {
		if scored[i].score != scored[j].score {
			return scored[i].score > scored[j].score
		}
		return scored[i].path < scored[j].path
	})
	keep := map[string]bool{}
	for _, s := range scored {
		if len(keep) >= maxAreas {
			break
		}
		keep[s.path] = true
		for _, anc := range areasOf(s.path + "/x") {
			keep[anc] = true
		}
	}
	personAreas := map[string][]AreaShare{}
	for p := range keep {
		k := areaK[p]
		if k == nil {
			continue
		}
		ex, pre := k.experts(bot, id)
		ar := Area{Path: p, Files: max(analyzedIn[p], len(k.files)), Commits: len(k.commits), Experts: ex, PreWindow: pre,
			DeclaredOwners: declaredOwners(a.in.CodeOwners, p, true), Recent: []CommitRef{}}
		for _, c := range k.recent {
			ar.Recent = append(ar.Recent, ref(c))
		}
		if len(k.recent) > 0 {
			ar.LastTouch = day(k.recent[0].when)
		}
		for _, e := range ex {
			personAreas[e.ID] = append(personAreas[e.ID], AreaShare{Path: p, Share: e.Share})
		}
		out.Areas = append(out.Areas, ar)
	}
	sort.Slice(out.Areas, func(i, j int) bool { return out.Areas[i].Path < out.Areas[j].Path })

	// Files: every blamed file plus the most touched ones.
	var filePaths []string
	for p, k := range fileK {
		if a.blames[p] != nil || len(k.commits) > 0 {
			if _, ok := a.in.Sources[p]; ok {
				filePaths = append(filePaths, p)
			}
		}
	}
	sort.Slice(filePaths, func(i, j int) bool {
		bi, bj := a.blames[filePaths[i]] != nil, a.blames[filePaths[j]] != nil
		if bi != bj {
			return bi
		}
		ci, cj := len(fileK[filePaths[i]].commits), len(fileK[filePaths[j]].commits)
		if ci != cj {
			return ci > cj
		}
		return filePaths[i] < filePaths[j]
	})
	if len(filePaths) > 400 {
		filePaths = filePaths[:400]
	}
	sort.Strings(filePaths)
	for _, p := range filePaths {
		k := fileK[p]
		ex, pre := k.experts(bot, id)
		f := File{Path: p, Blamed: a.blames[p] != nil, Commits: len(k.commits), Experts: ex, PreWindow: pre, DeclaredOwners: declaredOwners(a.in.CodeOwners, p, false)}
		if len(k.recent) > 0 {
			r := ref(k.recent[0])
			f.Last = &r
		}
		out.Files = append(out.Files, f)
	}

	a.notes(out, id, func(l blameLine) {
		if r := root(l.key); people[r] == nil {
			people[r] = &personAcc{weekly: make([]int, weeks), langs: map[string]int{}, first: l.when, last: l.when}
		}
	})

	// People, most recently active first (not by volume).
	for r, p := range people {
		pid := PersonID(r)
		ps := Person{ID: pid, Name: a.ids.displayName(r), Login: a.ids.login(r), Commits: p.commits,
			FirstActive: day(p.first), LastActive: day(p.last), Recent: p.recent, Weekly: p.weekly, Bot: a.ids.isBot(r),
			Areas: topAreas(personAreas[pid]), Languages: topLangs(p.langs)}
		if nid := a.ids.numericID(r); nid > 0 {
			ps.AvatarURL = avatarURL(nid)
		}
		out.Contributors = append(out.Contributors, ps)
	}
	sort.Slice(out.Contributors, func(i, j int) bool {
		x, y := out.Contributors[i], out.Contributors[j]
		if x.LastActive != y.LastActive {
			return x.LastActive > y.LastActive
		}
		return x.Name < y.Name
	})
}

func avatarURL(id int64) string {
	return "https://avatars.githubusercontent.com/u/" + itoa64(id) + "?s=80&v=4"
}

func itoa64(n int64) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

// topAreas keeps the most specific areas a person knows (deeper areas win
// ties with their parents).
func topAreas(xs []AreaShare) []AreaShare {
	sort.Slice(xs, func(i, j int) bool {
		si := xs[i].Share * (1 + 0.15*float64(strings.Count(xs[i].Path, "/")))
		sj := xs[j].Share * (1 + 0.15*float64(strings.Count(xs[j].Path, "/")))
		if si != sj {
			return si > sj
		}
		return xs[i].Path < xs[j].Path
	})
	if len(xs) > 6 {
		xs = xs[:6]
	}
	if xs == nil {
		xs = []AreaShare{}
	}
	return xs
}

func topLangs(m map[string]int) []string {
	out := make([]string, 0, len(m))
	for l := range m {
		out = append(out, l)
	}
	sort.Slice(out, func(i, j int) bool {
		if m[out[i]] != m[out[j]] {
			return m[out[i]] > m[out[j]]
		}
		return out[i] < out[j]
	})
	if len(out) > 4 {
		out = out[:4]
	}
	return out
}

// collectNotes finds intent comments and blames their lines (before the
// identities are frozen in finish).
func (a *analyzer) collectNotes(ctx context.Context) {
	tests := a.testSet()
	a.rawNotes = scanNotes(a.in.Sources, func(p string) bool { return tests[p] })
	a.noteBlame = make([]*blameLine, len(a.rawNotes))
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	extra := 0
	for i, n := range a.rawNotes {
		if lines := a.blames[n.path]; lines != nil && n.line-1 < len(lines) {
			a.noteBlame[i] = &lines[n.line-1]
			continue
		}
		if extra >= maxNoteBlames || ctx.Err() != nil {
			continue
		}
		extra++
		if b, err := blameRaw(ctx, a.in.Dir, n.path, a.shallow, n.line, n.line); err == nil {
			if ls, _, err := parsePorcelain(b, a.ids, a.pre); err == nil && len(ls) == 1 {
				a.noteBlame[i] = &ls[0]
			}
		}
	}
}

// notes attaches the author (from blame) to each intent comment.
func (a *analyzer) notes(out *Repo, id func(string) string, ensure func(blameLine)) {
	for i, n := range a.rawNotes {
		note := Note{Repo: a.in.Repo, Path: n.path, Line: n.line, Kind: n.kind, Text: n.text, Area: areaOfFile(n.path)}
		if bl := a.noteBlame[i]; bl != nil {
			if bl.preWindow {
				note.PreWindow = true
			} else {
				ensure(*bl)
				note.Author = id(bl.key)
				age := int(a.o.Now.Sub(bl.when).Hours() / 24)
				if age < 0 {
					age = 0
				}
				note.AgeDays = &age
			}
		}
		out.Notes = append(out.Notes, note)
	}
}

// areaOfFile is the deepest area of a file ("" for the repo root).
func areaOfFile(p string) string {
	ars := areasOf(p)
	if len(ars) == 0 {
		return ""
	}
	return ars[len(ars)-1]
}

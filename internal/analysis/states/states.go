// Package states is stage 7: it finds state enums (*Status, *State, *Phase)
// and the transitions the code performs on them, i.e. an assignment of a
// state guarded by a comparison with another state in the same function.
package states

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/symbols"
)

var (
	nameRe   = regexp.MustCompile(`(Status|State|Phase|Stage)$`)
	assignRe = regexp.MustCompile(`(?:[^=!<>]=|\bset\w*\(|\bwith\w*\()\s*$`)
	guardRe  = regexp.MustCompile(`(?:==|!=|===|!==|\bis|\bis not|\bcase|equals\(|\bin\s*\(?)\s*$`)
)

type occ struct {
	member string
	path   string
	line   int
	col    int
	assign bool
	guard  bool
	funcID string
}

// Run detects state machines in one repo: declared enums, then the ones
// kept as text in the database (SQL).
func Run(repo string, facts model.Facts, src map[string][]byte) []model.StateMachine {
	return append(enums(repo, facts, src), SQL(repo, facts, src)...)
}

func enums(repo string, facts model.Facts, src map[string][]byte) []model.StateMachine {
	var out []model.StateMachine
	funcsByFile := map[string][]model.Function{}
	for _, f := range facts.Functions {
		funcsByFile[f.Path] = append(funcsByFile[f.Path], f)
	}
	goValues := map[string]string{}
	for _, c := range facts.Consts {
		if c.Kind == "string" && c.Func == "" {
			goValues[c.Name] = c.Value
		}
	}
	paths := make([]string, 0, len(src))
	for p := range src {
		if symbols.LangKeyForPath(p) != "" {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	// States written as strings in the tests ("confirmed"): a test that
	// checks the stored value covers the state as much as one that names
	// the constant.
	testLits := map[string]bool{}
	for _, p := range paths {
		if symbols.IsTestPath(p) {
			for _, l := range testLitRe.FindAllStringSubmatch(string(src[p]), -1) {
				testLits[l[1]+l[2]+l[3]] = true
			}
		}
	}
	for _, en := range facts.Enums {
		if !nameRe.MatchString(en.Name) || len(en.Members) < 2 {
			continue
		}
		isGo := strings.HasSuffix(en.Path, ".go")
		alts := make([]string, len(en.Members))
		for i, m := range en.Members {
			alts[i] = regexp.QuoteMeta(m)
		}
		var re *regexp.Regexp
		if isGo {
			re = regexp.MustCompile(`\b(?:\w+\.)?(` + strings.Join(alts, "|") + `)\b`)
		} else {
			re = regexp.MustCompile(`\b(?:` + regexp.QuoteMeta(en.Name) + `\.(` + strings.Join(alts, "|") + `)\b|case\s+(` + strings.Join(alts, "|") + `)\s*[:\-=])`)
		}
		display := func(m string) string {
			if isGo {
				if v, ok := goValues[m]; ok && v != "" {
					return v
				}
			}
			return m
		}
		var occs []occ
		tested := map[string]bool{}
		testFile := ""
		initial := ""
		for _, p := range paths {
			lines := strings.Split(string(src[p]), "\n")
			isTest := symbols.IsTestPath(p)
			for li, ln := range lines {
				for _, m := range re.FindAllStringSubmatchIndex(ln, -1) {
					member := ""
					for g := 2; g+1 < len(m); g += 2 {
						if m[g] >= 0 {
							member = ln[m[g]:m[g+1]]
							break
						}
					}
					if member == "" {
						continue
					}
					if isTest {
						tested[member] = true
						if testFile == "" {
							testFile = p
						}
						continue
					}
					if isGo && p == en.Path && li+1 >= en.Line && li+1 <= en.Line+len(en.Members)+2 {
						continue // declaration
					}
					prefix := ln[:m[0]]
					o := occ{member: member, path: p, line: li + 1, col: m[0]}
					o.assign = assignRe.MatchString(prefix)
					o.guard = !o.assign && (guardRe.MatchString(prefix) || strings.Contains(ln[m[0]:min(len(ln), m[1]+2)], "case "))
					if strings.HasPrefix(strings.TrimSpace(ln[m[0]:]), "case") {
						o.guard = true
					}
					o.funcID = enclosing(funcsByFile[p], li+1)
					if o.funcID == "" {
						if o.assign && initial == "" {
							initial = member
						}
						continue
					}
					occs = append(occs, o)
				}
			}
		}
		if initial == "" {
			initial = en.Members[0]
		}
		sm := model.StateMachine{
			ID: fmt.Sprintf("%s:sm:%s", repo, en.Name), Name: en.Name, Entity: nameRe.ReplaceAllString(en.Name, ""), Repo: repo,
			Evidence: model.Evidence{Repo: repo, Path: en.Path, Line: en.Line},
		}
		if sm.Entity == "" {
			sm.Entity = en.Name
		}
		funcName := map[string]string{}
		for _, f := range facts.Functions {
			funcName[f.ID] = f.Name
		}
		seen := map[string]bool{}
		byFunc := map[string][]occ{}
		var order []string
		for _, o := range occs {
			if _, ok := byFunc[o.funcID]; !ok {
				order = append(order, o.funcID)
			}
			byFunc[o.funcID] = append(byFunc[o.funcID], o)
		}
		for _, fid := range order {
			var guard *occ
			for i := range byFunc[fid] {
				o := byFunc[fid][i]
				if o.guard {
					guard = &byFunc[fid][i]
					continue
				}
				if !o.assign {
					continue
				}
				t := model.Transition{To: display(o.member), Trigger: funcName[fid], Evidence: model.Evidence{Repo: repo, Path: o.path, Line: o.line, Snippet: strings.TrimSpace(lineAt(src[o.path], o.line))}}
				if guard != nil {
					t.From, t.Guarded, t.Confidence = display(guard.member), true, model.ConfHigh
				} else {
					// No comparison before the write: it happens from any state
					// (not from the initial one, which would be a guess).
					t.From, t.Confidence = AnyState, model.ConfMedium
				}
				if t.From == t.To {
					continue
				}
				k := t.From + ">" + t.To + ">" + t.Trigger
				if seen[k] {
					continue
				}
				seen[k] = true
				sm.Transitions = append(sm.Transitions, t)
			}
		}
		if len(sm.Transitions) == 0 {
			continue
		}
		sm.Source = "enum"
		var names []string
		testedD := map[string]bool{}
		for _, m := range en.Members {
			names = append(names, display(m))
			testedD[display(m)] = tested[m] || testLits[display(m)]
		}
		finish(&sm, repo, names, map[string]bool{display(initial): true}, testedD, testFile)
		out = append(out, sm)
	}
	return out
}

// finish computes the dominant pattern, the states (initial, final, tested)
// and the alerts of a machine whose transitions are set.
func finish(sm *model.StateMachine, repo string, names []string, initial, tested map[string]bool, testFile string) {
	// Dominant pattern: the file with most transitions.
	count := map[string]int{}
	for _, t := range sm.Transitions {
		count[t.Evidence.Path]++
	}
	dom := ""
	for p, n := range count {
		if n > count[dom] || (n == count[dom] && p < dom) {
			dom = p
		}
	}
	sm.DominantFile = dom
	domPairs := map[string]bool{}
	for _, t := range sm.Transitions {
		if t.Evidence.Path == dom {
			domPairs[t.From+">"+t.To] = true
		}
	}
	outgoing := map[string]bool{}
	incoming := map[string]bool{}
	for i := range sm.Transitions {
		t := &sm.Transitions[i]
		t.Dominant = t.Evidence.Path == dom || domPairs[t.From+">"+t.To]
		outgoing[t.From] = true
		incoming[t.To] = true
		if !t.Dominant {
			from := t.From
			if from == AnyState {
				from = "cualquier estado"
			}
			sm.Alerts = append(sm.Alerts, model.Finding{
				ID: fmt.Sprintf("%s:alert:%s:%s:%d", repo, sm.Name, t.Evidence.Path, t.Evidence.Line), Repo: repo, Rule: "state-off-pattern", Severity: model.SevMedium,
				Title:    fmt.Sprintf("Transición %s → %s en %s() no encaja con el patrón dominante (%s).", from, t.To, t.Trigger, filepath.Base(dom)),
				Evidence: t.Evidence,
			})
		}
	}
	sm.States = sm.States[:0]
	var untested []string
	for _, d := range names {
		st := model.State{Name: d, Initial: initial[d], Tested: tested[d]}
		st.Final = !outgoing[d] && incoming[d]
		sm.States = append(sm.States, st)
		if !st.Tested && (incoming[d] || st.Initial) {
			untested = append(untested, d)
		}
	}
	// One alert per machine, pointing at the machine: «sin pruebas» is a
	// gap in the tests, one problem however many states it leaves out.
	if len(untested) > 0 {
		title := fmt.Sprintf("El estado %s no tiene pruebas que lo cubran.", untested[0])
		if len(untested) > 1 {
			title = fmt.Sprintf("%d estados sin pruebas que los cubran: %s.", len(untested), strings.Join(untested, ", "))
		}
		sm.Alerts = append(sm.Alerts, model.Finding{
			ID: fmt.Sprintf("%s:alert:%s:untested", repo, sm.Name), Repo: repo, Rule: "state-untested", Severity: model.SevLow,
			Title: title, Evidence: sm.Evidence,
		})
	}
	_ = testFile
}

func enclosing(fs []model.Function, line int) string {
	best := ""
	size := 1 << 30
	for _, f := range fs {
		if f.Start <= line && line <= f.End && f.End-f.Start < size {
			best, size = f.ID, f.End-f.Start
		}
	}
	return best
}

func lineAt(src []byte, n int) string {
	lines := strings.Split(string(src), "\n")
	if n < 1 || n > len(lines) {
		return ""
	}
	return lines[n-1]
}

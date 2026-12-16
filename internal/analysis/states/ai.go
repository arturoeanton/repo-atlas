package states

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// AI completion of the «Estados» view. The model reads only the files where
// the code writes a state the detector could not turn into a machine (state
// literals assigned in code, SET col = $1); every transition it proposes is
// checked here against the stored sources before it is shown.

// AIRef is a code location cited by the model.
type AIRef struct {
	Repo string `json:"repo"`
	Path string `json:"path"`
	Line int    `json:"line"`
}

// AITransition is one proposed transition.
type AITransition struct {
	From     string `json:"from"` // "*" when the code does not check the previous state
	To       string `json:"to"`
	Evidence AIRef  `json:"evidence"` // the line that writes To
	Guard    *AIRef `json:"guard,omitempty"`
	Note     string `json:"note,omitempty"`
}

// AIMachine is a proposed state machine (or more transitions of a known one).
type AIMachine struct {
	Entity      string         `json:"entity"` // table or type that holds the state
	Field       string         `json:"field"`  // column or field
	Repo        string         `json:"repo"`
	Initial     string         `json:"initial,omitempty"`
	Transitions []AITransition `json:"transitions"`
}

// AIProposal is what the provider returns.
type AIProposal struct {
	Machines []AIMachine `json:"machines"`
}

// AIScope bounds the evidence: repo/path -> shown line range.
type AIScope map[string][2]int

// AIPatch is the verified completion, cached per analysis.
type AIPatch struct {
	Machines    []AIMachine `json:"machines"`
	Rejected    int         `json:"rejected"`
	Provider    string      `json:"provider"`
	Model       string      `json:"model,omitempty"`
	GeneratedAt time.Time   `json:"generated_at"`
}

const maxAIStateLen = 40

// mentions reports whether the line writes or names the state value: as a
// quoted literal, or as an identifier (enum member, constant).
func mentions(line, state string) bool {
	if state == "" || len(state) > maxAIStateLen {
		return false
	}
	for _, q := range []string{`"`, `'`, "`"} {
		if strings.Contains(line, q+state+q) {
			return true
		}
	}
	return regexp.MustCompile(`\b` + regexp.QuoteMeta(state) + `\b`).MatchString(line)
}

func lines(src []byte) []string { return strings.Split(string(src), "\n") }

// VerifyAI keeps the transitions whose evidence is inside what the model was
// shown and whose cited line really writes the target state (and, for a
// guarded one, whose guard line names the origin within the same region).
// Everything else is dropped and counted.
// Consts maps, per repo, a state value to the string constants that hold it
// («ACTIVE» → TenantActive, SubStatusActive), so «t.Status = core.TenantActive»
// verifies a transition to «ACTIVE».
type Consts map[string]map[string][]string

// ConstsOf indexes the package-level string constants of a repo.
func ConstsOf(cs []model.Const) map[string][]string {
	out := map[string][]string{}
	for _, c := range cs {
		if c.Kind == "string" && c.Func == "" && c.Value != "" && len(c.Value) <= maxAIStateLen {
			out[c.Value] = append(out[c.Value], c.Name)
		}
	}
	return out
}

func VerifyAI(p AIProposal, sources map[string]map[string][]byte, scope AIScope, consts Consts) AIPatch {
	var out AIPatch
	// byName: constant name → value, to normalize «to: TenantActive» to «ACTIVE».
	byName := map[string]map[string]string{}
	for repo, vs := range consts {
		byName[repo] = map[string]string{}
		for v, names := range vs {
			for _, n := range names {
				byName[repo][n] = v
			}
		}
	}
	names := func(repo, state string) []string { return consts[repo][state] }
	says := func(repo, line, state string) bool {
		if mentions(line, state) {
			return true
		}
		for _, n := range names(repo, state) {
			if mentions(line, n) {
				return true
			}
		}
		return false
	}
	inScope := func(r AIRef) ([]string, bool) {
		rg, ok := scope[r.Repo+"/"+r.Path]
		if !ok || r.Line < rg[0] || r.Line > rg[1] {
			return nil, false
		}
		src, ok := sources[r.Repo][r.Path]
		if !ok {
			return nil, false
		}
		ls := lines(src)
		return ls, r.Line <= len(ls)
	}
	for _, m := range p.Machines {
		m.Entity, m.Field = strings.TrimSpace(m.Entity), strings.TrimSpace(m.Field)
		if m.Entity == "" || m.Field == "" || len(m.Entity) > 80 || len(m.Field) > 60 {
			out.Rejected += len(m.Transitions)
			continue
		}
		var keep []AITransition
		seen := map[string]bool{}
		for _, t := range m.Transitions {
			t.From, t.To = strings.TrimSpace(t.From), strings.TrimSpace(t.To)
			if t.From == "" {
				t.From = AnyState
			}
			if t.Evidence.Repo == "" {
				t.Evidence.Repo = m.Repo
			}
			// «core.TenantActive» or «TenantActive» → «ACTIVE».
			resolve := func(repo, x string) string {
				if v, ok := byName[repo][x[strings.LastIndexByte(x, '.')+1:]]; ok {
					return v
				}
				return x
			}
			t.To, t.From = resolve(t.Evidence.Repo, t.To), resolve(t.Evidence.Repo, t.From)
			m.Initial = resolve(m.Repo, m.Initial)
			ls, ok := inScope(t.Evidence)
			if !ok || t.From == t.To || !says(t.Evidence.Repo, ls[t.Evidence.Line-1], t.To) {
				out.Rejected++
				continue
			}
			if t.From != AnyState {
				g := t.Guard
				if g == nil {
					out.Rejected++
					continue
				}
				if g.Repo == "" {
					g.Repo = t.Evidence.Repo
				}
				gl, ok := inScope(*g)
				// The guard must be in the same file and close to the write.
				if !ok || g.Path != t.Evidence.Path || g.Line > t.Evidence.Line || t.Evidence.Line-g.Line > 60 || !says(g.Repo, gl[g.Line-1], t.From) {
					out.Rejected++
					continue
				}
			}
			if len(t.Note) > 200 {
				t.Note = t.Note[:200]
			}
			k := t.From + ">" + t.To + ">" + t.Evidence.Path + fmt.Sprint(t.Evidence.Line)
			if seen[k] {
				continue
			}
			seen[k] = true
			keep = append(keep, t)
		}
		if len(keep) == 0 {
			continue
		}
		if m.Repo == "" {
			m.Repo = keep[0].Evidence.Repo
		}
		m.Transitions = keep
		out.Machines = append(out.Machines, m)
	}
	return out
}

func norm(s string) string { return strings.ToLower(strings.Trim(s, `"'`+"` ")) }

// matches reports whether a proposed machine is a known one: same repo and
// the same table/type and column/field (SQL machines are «table.col»).
func matches(sm model.StateMachine, m AIMachine) bool {
	if sm.Repo != m.Repo {
		return false
	}
	name := norm(sm.Name)
	return name == norm(m.Entity)+"."+norm(m.Field) || (norm(sm.Entity) == norm(m.Entity) && (sm.Source == "enum" || strings.HasSuffix(name, "."+norm(m.Field))))
}

// ApplyAI merges a verified patch into the machines of one repo: transitions
// of known machines are added (marked AI), unknown ones become new machines.
func ApplyAI(repo string, machines []model.StateMachine, p *AIPatch, facts model.Facts, provider, mdl string) []model.StateMachine {
	if p == nil {
		return machines
	}
	out := append([]model.StateMachine(nil), machines...)
	funcsByFile := map[string][]model.Function{}
	funcName := map[string]string{}
	for _, f := range facts.Functions {
		funcsByFile[f.Path] = append(funcsByFile[f.Path], f)
		funcName[f.ID] = f.Name
	}
	for _, m := range p.Machines {
		if m.Repo != repo {
			continue
		}
		idx := -1
		for i := range out {
			if matches(out[i], m) {
				idx = i
				break
			}
		}
		if idx < 0 {
			out = append(out, model.StateMachine{
				ID: fmt.Sprintf("%s:sm:ai:%s.%s", repo, norm(m.Entity), norm(m.Field)), Name: m.Entity + "." + m.Field, Entity: m.Entity, Repo: repo,
				Source: "ia", Evidence: model.Evidence{Repo: repo, Path: m.Transitions[0].Evidence.Path, Line: m.Transitions[0].Evidence.Line},
			})
			idx = len(out) - 1
		}
		sm := out[idx]
		sm.Transitions = append([]model.Transition(nil), sm.Transitions...)
		sm.Alerts = nil
		have := map[string]bool{}
		for _, t := range sm.Transitions {
			have[t.From+">"+t.To+">"+t.Evidence.Path+fmt.Sprint(t.Evidence.Line)] = true
		}
		added := 0
		for _, t := range m.Transitions {
			if have[t.From+">"+t.To+">"+t.Evidence.Path+fmt.Sprint(t.Evidence.Line)] {
				continue
			}
			trigger := funcName[enclosing(funcsByFile[t.Evidence.Path], t.Evidence.Line)]
			tr := model.Transition{
				From: t.From, To: t.To, Trigger: trigger, Guarded: t.From != AnyState, Confidence: model.ConfLow, AI: true, Note: t.Note,
				Evidence: model.Evidence{Repo: repo, Path: t.Evidence.Path, Line: t.Evidence.Line},
			}
			if tr.Trigger == "" {
				tr.Trigger = baseName(t.Evidence.Path)
			}
			sm.Transitions = append(sm.Transitions, tr)
			added++
		}
		if added == 0 {
			continue // only repeated what the detector already had
		}
		// States: the known ones in their order, then the new ones.
		var names []string
		initial := map[string]bool{}
		tested := map[string]bool{}
		known := map[string]bool{}
		for _, s := range sm.States {
			names = append(names, s.Name)
			known[s.Name] = true
			if s.Initial {
				initial[s.Name] = true
			}
			tested[s.Name] = s.Tested
		}
		if m.Initial != "" && len(initial) == 0 {
			initial[m.Initial] = true
		}
		var extra []string
		for _, t := range sm.Transitions {
			for _, s := range []string{t.From, t.To} {
				if s != AnyState && !known[s] {
					known[s] = true
					extra = append(extra, s)
				}
			}
		}
		if m.Initial != "" && !known[m.Initial] {
			extra = append(extra, m.Initial)
		}
		sort.Strings(extra)
		names = append(names, extra...)
		finish(&sm, repo, names, initial, tested, "")
		if sm.Source == "ia" {
			// Alerts about tests need the test files the detector saw; an AI
			// machine has none, so «sin pruebas» would be a guess.
			var keep []model.Finding
			for _, a := range sm.Alerts {
				if a.Rule != "state-untested" {
					keep = append(keep, a)
				}
			}
			sm.Alerts = keep
		}
		if sm.AI == nil {
			sm.AI = &model.StatesAI{Provider: provider, Model: mdl}
		} else {
			cp := *sm.AI
			sm.AI = &cp
		}
		sm.AI.Added += added
		out[idx] = sm
	}
	return out
}

func baseName(p string) string {
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		return p[i+1:]
	}
	return p
}

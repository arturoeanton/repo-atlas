package flows

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/graph"
)

// UseCaseStep is a stage of a use case: one participant and what runs there.
type UseCaseStep struct {
	N           int             `json:"n"`
	Title       string          `json:"title"`
	Participant string          `json:"participant"`
	Label       string          `json:"label"`
	Lang        string          `json:"lang,omitempty"`
	Kind        string          `json:"kind"`
	Failures    []model.Finding `json:"failures"`
	FlowSteps   []int           `json:"flow_steps"`
}

// UseCase is an entry of the system seen as a business capability.
type UseCase struct {
	ID       string         `json:"id"`
	Name     string         `json:"name"`
	Kind     string         `json:"kind"`
	Trigger  string         `json:"trigger"`
	Repo     string         `json:"repo"`
	Repos    int            `json:"repos"`
	FlowID   string         `json:"flow_id,omitempty"`
	Tests    *int           `json:"tests"`
	Steps    []UseCaseStep  `json:"steps"`
	Success  []string       `json:"success"`
	Errors   []string       `json:"errors"`
	Evidence model.Evidence `json:"evidence"`
}

// UseCases derives the use-case catalog from entries and flows.
func UseCases(repos []model.RepoResult, topo graph.Topology, fl []Flow) []UseCase {
	ix := buildIndex(repos, topo)
	flowByEntry := map[string]Flow{}
	for _, f := range fl {
		flowByEntry[f.EntryID] = f
	}
	findingsByFunc := map[string][]model.Finding{}
	for _, r := range repos {
		for _, f := range r.Findings {
			if f.FuncID != "" {
				findingsByFunc[f.FuncID] = append(findingsByFunc[f.FuncID], f)
			}
		}
	}
	var out []UseCase
	for _, r := range repos {
		for _, e := range r.Entries {
			if ix.internal[e.ID] {
				continue
			}
			name := e.Handler
			if name == "" {
				name = Trigger(e)
			}
			uc := UseCase{ID: slug(e.Repo + "-" + name), Name: name, Kind: e.Kind, Trigger: Trigger(e), Repo: e.Repo, Repos: 1, Evidence: e.Evidence,
				Success: []string{}, Errors: []string{}, Steps: []UseCaseStep{}}
			if n, ok := r.TestRefs[e.Handler]; ok {
				uc.Tests = &n
			}
			if codes := r.StatusCodes[e.HandlerFunc]; len(codes) > 0 {
				for _, c := range codes {
					s := fmt.Sprintf("%d %s", c, http.StatusText(c))
					if c < 400 {
						uc.Success = append(uc.Success, s)
					} else {
						uc.Errors = append(uc.Errors, s)
					}
				}
			}
			if f, ok := flowByEntry[e.ID]; ok {
				uc.FlowID = f.ID
				uc.Repos = len(f.Repos)
				uc.Steps = stepsOf(f, ix, findingsByFunc)
			} else {
				uc.Steps = []UseCaseStep{{N: 1, Title: name, Participant: graph.RepoNodeID(e.Repo), Label: e.Repo, Kind: "repo", Failures: append([]model.Finding{}, findingsByFunc[e.HandlerFunc]...)}}
			}
			out = append(out, uc)
		}
	}
	return out
}

// stepsOf groups consecutive flow steps by the participant that does the work.
func stepsOf(f Flow, ix *index, findings map[string][]model.Finding) []UseCaseStep {
	var out []UseCaseStep
	funcNames := func(participant string) []string {
		var names []string
		seen := map[string]bool{}
		for _, id := range f.Functions[participant] {
			for _, r := range ix.funcs {
				if fn, ok := r[id]; ok && !seen[strings.ToLower(fn.Name)] && !isAccessor(fn.Name) {
					seen[strings.ToLower(fn.Name)] = true
					names = append(names, fn.Name)
				}
			}
		}
		return names
	}
	seen := map[string]bool{}
	for _, s := range f.Steps {
		if s.Kind == StepReturn {
			continue
		}
		p := s.To
		if len(out) == 0 && s.Kind == StepCall {
			// The originator of the first call is a step too (e.g. the frontend).
			if !seen[s.From] {
				seen[s.From] = true
				out = append(out, mkStep(f, ix, s.From, funcNames(s.From), findings, []int{s.N}))
			}
		}
		if seen[p] {
			out[len(out)-1].FlowSteps = append(out[len(out)-1].FlowSteps, s.N)
			continue
		}
		seen[p] = true
		names := funcNames(p)
		if n := participantOf(f, ix, p); n.Kind == "infra" || n.Kind == "ext" {
			names = []string{s.Label}
		}
		out = append(out, mkStep(f, ix, p, names, findings, []int{s.N}))
	}
	for i := range out {
		out[i].N = i + 1
	}
	return out
}

// participantOf describes a lifeline: from the flow (components, actors,
// external APIs) or, failing that, from the topology.
func participantOf(f Flow, ix *index, id string) Participant {
	for _, p := range f.Participants {
		if p.ID == id {
			return p
		}
	}
	n := ix.nodeByID[id]
	return Participant{ID: id, Label: n.Label, Kind: n.Kind, Lang: n.Lang}
}

func mkStep(f Flow, ix *index, participant string, names []string, findings map[string][]model.Finding, steps []int) UseCaseStep {
	n := participantOf(f, ix, participant)
	title := strings.Join(firstN(names, 3), " → ")
	if title == "" {
		title = n.Label
	}
	st := UseCaseStep{Title: title, Participant: participant, Label: n.Label, Lang: n.Lang, Kind: n.Kind, FlowSteps: steps, Failures: []model.Finding{}}
	for _, id := range f.Functions[participant] {
		st.Failures = append(st.Failures, findings[id]...)
	}
	return st
}

func firstN(xs []string, n int) []string {
	if len(xs) > n {
		return xs[:n]
	}
	return xs
}

func isAccessor(n string) bool {
	// getX/setX, and GetX/SetX as Go and C# write them (the getters
	// protobuf generates, say).
	for _, p := range []string{"get", "set", "Get", "Set", "is", "Is", "has", "Has"} {
		if len(n) > len(p) && strings.HasPrefix(n, p) && n[len(p)] >= 'A' && n[len(p)] <= 'Z' {
			return true
		}
	}
	return false
}

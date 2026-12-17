package flows

import (
	"sort"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/graph"
)

// Uncovered lists what a sequence shows crossing out of a repo (to another
// repo, a database, a broker, an external system) that the topology does not
// draw as a connection of that repo. Both views read the same code: a line
// here is one of them saying something the other does not. A call the
// topology lists as having no destination in the workspace is left out: the
// sequence shows it and the topology, which only draws what it can name,
// keeps it in that list.
func Uncovered(t graph.Topology, fs []Flow) []string {
	nodes := map[string]bool{}
	for _, n := range t.Nodes {
		nodes[n.ID] = true
	}
	linked := map[string]bool{}
	for _, e := range t.Edges {
		linked[e.From+"|"+e.To], linked[e.To+"|"+e.From] = true, true
	}
	// What the topology knows of and could not place: a service of the
	// network that is not among the repos, an address in a variable.
	unplaced := map[string]bool{}
	for _, o := range t.Unmatched {
		unplaced[ExternalID(o.Host)], unplaced[ExternalID(o.BaseRef)] = true, true
	}
	seen := map[string]bool{}
	for _, f := range fs {
		repoOf := map[string]string{}
		for _, p := range f.Participants {
			switch {
			case strings.HasPrefix(p.ID, "repo:"):
				repoOf[p.ID] = strings.TrimPrefix(p.ID, "repo:")
			case p.Repo != "":
				repoOf[p.ID] = p.Repo
			}
		}
		for _, s := range f.Steps {
			if s.Kind != StepCall && s.Kind != StepEvent {
				continue
			}
			from, ok := repoOf[s.From]
			if !ok {
				continue
			}
			to := s.To
			if r, ok := repoOf[to]; ok {
				if r == from {
					continue
				}
				to = graph.RepoNodeID(r)
			} else if strings.HasPrefix(to, "actor:") {
				continue
			} else if strings.HasPrefix(to, "ext:") && !nodes[to] && (unplaced[to] || to == dynamicID || s.Confidence == model.ConfLow) {
				// The last case: an address in a variable, which the sequence
				// marks as unresolved and low confidence.
				continue
			}
			if !linked[graph.RepoNodeID(from)+"|"+to] {
				seen[from+" -> "+to] = true
			}
		}
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

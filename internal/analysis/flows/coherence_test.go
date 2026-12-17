package flows

import (
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/graph"
)

// What a sequence shows leaving a repo is a connection of the topology, or a
// call the topology lists as having no destination.
func TestUncovered(t *testing.T) {
	topo := graph.Topology{
		Nodes: []graph.Node{{ID: "repo:orders"}, {ID: "repo:billing"}, {ID: "infra:postgres"}, {ID: "ext:stripe"}},
		Edges: []graph.Edge{
			{From: "repo:orders", To: "repo:billing"},
			{From: "repo:orders", To: "infra:postgres"},
		},
		Unmatched: []model.Outbound{{Host: "shipping"}, {BaseRef: "API_BASE"}},
	}
	f := Flow{
		Participants: []Participant{
			{ID: "actor:client"},
			{ID: "cmp:orders:OrderService", Repo: "orders"},
			{ID: "repo:billing"},
			{ID: "cmp:billing:Invoices", Repo: "billing"},
		},
		Steps: []Step{
			{From: "actor:client", To: "cmp:orders:OrderService", Kind: StepCall},
			{From: "cmp:orders:OrderService", To: "cmp:orders:OrderService", Kind: StepCall},
			{From: "cmp:orders:OrderService", To: "infra:postgres", Kind: StepCall},
			{From: "cmp:orders:OrderService", To: "cmp:billing:Invoices", Kind: StepCall},
			{From: "cmp:billing:Invoices", To: "cmp:orders:OrderService", Kind: StepReturn},
			{From: "cmp:orders:OrderService", To: "ext:shipping", Kind: StepCall},
			{From: "cmp:orders:OrderService", To: "ext:API_BASE", Kind: StepCall},
			{From: "cmp:orders:OrderService", To: dynamicID, Kind: StepCall},
			{From: "cmp:orders:OrderService", To: "actor:client", Kind: StepError},
		},
	}
	if got := Uncovered(topo, []Flow{f}); len(got) != 0 {
		t.Fatalf("coherente, pero: %v", got)
	}
	f.Steps = append(f.Steps,
		Step{From: "cmp:orders:OrderService", To: "ext:stripe", Kind: StepCall},
		Step{From: "cmp:billing:Invoices", To: "infra:postgres", Kind: StepCall},
		Step{From: "cmp:orders:OrderService", To: "infra:kafka", Kind: StepEvent},
	)
	got := Uncovered(topo, []Flow{f})
	want := []string{"billing -> infra:postgres", "orders -> ext:stripe", "orders -> infra:kafka"}
	if len(got) != len(want) {
		t.Fatalf("got %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v", got)
		}
	}
}

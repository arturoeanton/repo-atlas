package api

import (
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/graph"
)

// The report's map keeps the stores with the users the reader may see, and
// a finding about shared data only when every repo it names is visible.
func TestVisibleTopologyStores(t *testing.T) {
	topo := graph.Topology{
		Nodes: []graph.Node{{ID: "repo:a", Kind: "repo", Repo: "a"}, {ID: "repo:b", Kind: "repo", Repo: "b"}, {ID: "infra:postgres/x", Kind: "infra"}},
		Stores: []graph.Store{
			{ID: "infra:postgres/x", Kind: "postgres", Label: "x", Shared: true, Users: []graph.StoreUser{{Repo: "a", Access: "escribe"}, {Repo: "b", Access: "lee"}}},
			{ID: "infra:redis/b", Kind: "redis", Label: "cache", Users: []graph.StoreUser{{Repo: "b", Access: "usa"}}},
		},
		DataFindings: []model.Finding{{ID: "f", Repo: "a", NodeID: "infra:postgres/x", Title: "Base compartida x: la usan a, b"}},
	}
	all := visibleTopology(topo, func(string) bool { return true })
	if len(all.Stores) != 2 || !all.Stores[0].Shared || len(all.DataFindings) != 1 {
		t.Fatalf("everything visible: %+v", all)
	}
	onlyA := visibleTopology(topo, func(r string) bool { return r == "a" })
	if len(onlyA.Stores) != 1 || len(onlyA.Stores[0].Users) != 1 || onlyA.Stores[0].Shared {
		t.Errorf("stores for a reader of «a»: %+v", onlyA.Stores)
	}
	if len(onlyA.DataFindings) != 0 {
		t.Errorf("a finding names a repo the reader cannot see: %+v", onlyA.DataFindings)
	}
}

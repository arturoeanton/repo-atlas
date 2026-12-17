package graph

import (
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// A gRPC client of a service no repo of the workspace serves is drawn as a
// system outside it; one the workspace serves goes to its repo, and a
// service the repo serves itself adds nothing.
func TestGRPCServiceOutsideTheWorkspace(t *testing.T) {
	ev := func(p string) model.Evidence { return model.Evidence{Path: p, Line: 3} }
	web := model.RepoResult{Repo: model.RepoRef{Name: "web"}, Outbounds: []model.Outbound{
		{ID: "o1", Kind: model.OutGRPC, Service: "acme.order.v1.OrderService", RPC: "PlaceOrder", Evidence: ev("client.py")},
		{ID: "o2", Kind: model.OutGRPC, Service: "OrderService", Evidence: ev("client.py")},
		{ID: "o3", Kind: model.OutGRPC, Service: "Billing", RPC: "Charge", Evidence: ev("client.py")},
		{ID: "o4", Kind: model.OutGRPC, Service: "Self", RPC: "Ping", Evidence: ev("client.py")},
	}, Entries: []model.Entry{{ID: "e0", Repo: "web", Kind: model.EntryGRPC, Service: "Self", RPC: "Ping", Evidence: ev("server.py")}}}
	billing := model.RepoResult{Repo: model.RepoRef{Name: "billing"}, Entries: []model.Entry{{ID: "e1", Repo: "billing", Kind: model.EntryGRPC, Service: "Billing", RPC: "Charge", Evidence: ev("svc.go")}}}
	topo := Build([]model.RepoResult{web, billing})
	var ext []Node
	for _, n := range topo.Nodes {
		if n.Kind == "external" {
			ext = append(ext, n)
		}
	}
	if len(ext) != 1 || ext[0].ID != "ext:grpc:orderservice" || ext[0].Label != "OrderService" || ext[0].Subtitle != "servicio gRPC · sin código analizado en el workspace" {
		t.Fatalf("external nodes: %+v", ext)
	}
	got := map[string]string{}
	for _, e := range topo.Edges {
		got[e.From+" -> "+e.To] = e.Protocol
	}
	if len(got) != 2 || got["repo:web -> ext:grpc:orderservice"] != "gRPC" || got["repo:web -> repo:billing"] != "gRPC" {
		t.Errorf("edges: %v", got)
	}
	for _, e := range topo.Edges {
		if e.To == "ext:grpc:orderservice" && (len(e.Routes) != 1 || e.Routes[0] != "OrderService/PlaceOrder") {
			t.Errorf("routes of the external edge: %v", e.Routes)
		}
	}
}

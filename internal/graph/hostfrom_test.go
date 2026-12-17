package graph

import (
	"strings"
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// An address that is the fallback of a variable is not certain: the edge is
// of medium confidence and says where the address comes from.
func TestEdgeFromDefaultAddress(t *testing.T) {
	build := func(from string) Edge {
		web := model.RepoResult{Repo: model.RepoRef{Name: "web"}, Outbounds: []model.Outbound{{ID: "o1", Repo: "web", Kind: model.OutHTTP,
			Method: "GET", Host: "orders", Route: "/orders", RouteKey: "/orders", Resolved: true, HostFrom: from,
			Evidence: model.Evidence{Repo: "web", Path: "app/clients.py", Line: 9}}}}
		orders := model.RepoResult{Repo: model.RepoRef{Name: "orders"}, Entries: []model.Entry{{ID: "e1", Repo: "orders", Kind: model.EntryHTTP,
			Method: "GET", Route: "/orders", Evidence: model.Evidence{Repo: "orders", Path: "main.go", Line: 3}}}}
		for _, e := range Build([]model.RepoResult{web, orders}).Edges {
			if e.From == "repo:web" && e.To == "repo:orders" {
				return e
			}
		}
		t.Fatal("sin arista web -> orders")
		return Edge{}
	}
	if e := build(""); e.Confidence != model.ConfHigh || len(e.Notes) != 0 {
		t.Errorf("dirección configurada: %+v", e)
	}
	e := build("valor por defecto de ORDERS_URL")
	if e.Confidence != model.ConfMedium || strings.Join(e.Notes, "|") != "dirección tomada del valor por defecto de ORDERS_URL" {
		t.Errorf("dirección por defecto: %s %v", e.Confidence, e.Notes)
	}
}

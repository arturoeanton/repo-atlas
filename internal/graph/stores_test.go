package graph

import (
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

func repoWithDB(name, database string) model.RepoResult {
	r := model.RepoResult{Repo: model.RepoRef{Name: name}}
	if database != "" {
		r.Config.Infra = []model.InfraRef{{Kind: "postgres", Database: database}}
	}
	r.Outbounds = []model.Outbound{{ID: name + ":1", Kind: model.OutDB, DB: "postgres", Resolved: true, Evidence: model.Evidence{Path: "a.go", Line: 1}}}
	return r
}

// Each service has its own database; only a database name both declare makes
// them share a node. A name every compose file uses («postgres») names none.
func TestStoreNodes(t *testing.T) {
	topo := Build([]model.RepoResult{repoWithDB("a", "billing"), repoWithDB("b", "billing"), repoWithDB("c", ""), repoWithDB("d", "postgres")})
	to := map[string]string{}
	for _, e := range topo.Edges {
		to[e.From] = e.To
	}
	if to["repo:a"] != "infra:postgres/billing" || to["repo:b"] != to["repo:a"] {
		t.Errorf("a and b share «billing»: %v", to)
	}
	if to["repo:c"] != "infra:postgres/@c" || to["repo:d"] != "infra:postgres/@d" {
		t.Errorf("c and d have their own: %v", to)
	}
	if InfraKind(to["repo:a"]) != "postgres" || InfraKind("infra:kafka") != "kafka" {
		t.Error("InfraKind")
	}
}

func TestExternal(t *testing.T) {
	cases := []struct {
		o      model.Outbound
		id     string
		wantOK bool
	}{
		{model.Outbound{Host: "api.mercadopago.com"}, "ext:mercadopago", true},
		{model.Outbound{Host: "dolarapi.com"}, "ext:dolarapi.com", true},
		{model.Outbound{System: "smtp"}, "ext:smtp", true},
		{model.Outbound{Host: "localhost"}, "", false},
		{model.Outbound{Host: "10.0.0.4"}, "", false},
		{model.Outbound{Host: "billing"}, "", false},
		{model.Outbound{Host: "billing.svc.cluster.local"}, "", false},
	}
	for _, c := range cases {
		id, _, ok := External(c.o)
		if ok != c.wantOK || id != c.id {
			t.Errorf("%+v: got %q %v", c.o, id, ok)
		}
	}
}

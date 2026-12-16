package api

import (
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/graph"
	"github.com/arturoeanton/repo-atlas/internal/store"
)

func clientWorkspace(id int64) *Loaded {
	l := loaded(id, "catalog", "Org.DataGateway", "billing")
	c := &l.Result.Repos[0]
	c.Clients = []model.ExternalClient{{Type: "IRepositoryClient", Methods: []string{"QueryAsync"}, Calls: 3,
		Evidence: []model.Evidence{{Repo: "catalog", Path: "Controllers/A.cs", Line: 7}}}}
	c.Config.Env = map[string]string{"DataGateway:BaseUri": "http://localhost:3003"}
	c.Config.EnvSource = map[string]string{"DataGateway:BaseUri": "appsettings.json"}
	graph.SuggestTargets(l.Result.Repos)
	l.Result.Topology = graph.Build(l.Result.Repos)
	return l
}

func declared(t graph.Topology) []graph.Edge {
	var out []graph.Edge
	for _, e := range t.Edges {
		if e.Confidence == model.ConfDeclared {
			out = append(out, e)
		}
	}
	return out
}

// A client from a package is not an edge until a person declares where it
// goes; the declared edge says so, and a link to a hidden repo is ignored.
func TestDeclaredClientLinks(t *testing.T) {
	all := map[string]bool{"catalog": true, "Org.DataGateway": true, "billing": true}
	l := clientWorkspace(900)
	if len(declared(l.Result.Topology)) != 0 {
		t.Fatal("sin confirmar no debe haber arista")
	}
	cl := l.Result.Topology.Clients
	if len(cl) != 1 || cl[0].Suggest == nil || cl[0].Suggest.Repo != "Org.DataGateway" || cl[0].Suggest.Key != "DataGateway:BaseUri" {
		t.Fatalf("sugerencia: %+v", cl)
	}

	link := []store.WorkspaceLink{{FromRepo: "catalog", ClientType: "IRepositoryClient", ToRepo: "Org.DataGateway", By: "ana"}}
	v := restrictLinked(l, all, link)
	es := declared(v.Result.Topology)
	if len(es) != 1 || es[0].From != "repo:catalog" || es[0].To != "repo:Org.DataGateway" || es[0].Label != "IRepositoryClient" || len(es[0].Evidence) == 0 {
		t.Fatalf("arista declarada: %+v", es)
	}
	if c := v.Result.Topology.Clients[0]; c.Target != "Org.DataGateway" || c.TargetBy != "ana" || c.Suggest != nil {
		t.Fatalf("cliente: %+v", c)
	}
	if l.Result.Repos[0].Clients[0].Target != "" {
		t.Fatal("la vista modificó el resultado guardado")
	}

	// The gateway hidden: no edge, and no suggestion naming it.
	v = restrictLinked(l, map[string]bool{"catalog": true, "billing": true}, link)
	if len(declared(v.Result.Topology)) != 0 || v.Result.Topology.Clients[0].Suggest != nil {
		t.Fatalf("filtra un repo oculto: %+v", v.Result.Topology.Clients)
	}
	// A link to a client the analysis no longer has is ignored.
	if v := restrictLinked(l, all, []store.WorkspaceLink{{FromRepo: "catalog", ClientType: "Gone", ToRepo: "billing"}}); v != l {
		t.Fatal("un vínculo obsoleto no debe reconstruir la vista")
	}
}

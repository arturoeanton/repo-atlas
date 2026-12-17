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

// What a person corrects in one repo is applied to the others that use the
// same client: marked as learned, replaced by a declaration of their own,
// and never when people disagree or the lesson's repos are hidden.
func TestLearnedClientLinks(t *testing.T) {
	all := map[string]bool{"catalog": true, "Org.DataGateway": true, "billing": true}
	l := clientWorkspace(901)
	b := &l.Result.Repos[2]
	b.Clients = []model.ExternalClient{{Type: "IRepositoryClient", Methods: []string{"QueryAsync"}, Calls: 4,
		Evidence: []model.Evidence{{Repo: "billing", Path: "Services/B.cs", Line: 9}}}}
	client := func(v *Loaded, repo string) graph.Client {
		t.Helper()
		for _, c := range v.Result.Topology.Clients {
			if c.Repo == repo {
				return c
			}
		}
		t.Fatalf("sin cliente de %s", repo)
		return graph.Client{}
	}
	edge := func(v *Loaded, from, to string) bool {
		for _, e := range declared(v.Result.Topology) {
			if e.From == "repo:"+from && e.To == "repo:"+to {
				return true
			}
		}
		return false
	}
	ana := store.WorkspaceLink{FromRepo: "catalog", ClientType: "IRepositoryClient", ToRepo: "Org.DataGateway", By: "ana"}

	v := restrictLinked(l, all, []store.WorkspaceLink{ana})
	if c := client(v, "billing"); c.Target != "Org.DataGateway" || c.LearnedFrom != "catalog" || c.TargetBy != "ana" {
		t.Fatalf("billing no aprendió de la corrección: %+v", c)
	}
	if !edge(v, "billing", "Org.DataGateway") {
		t.Fatal("la conexión aprendida no se dibuja")
	}
	if c := client(v, "catalog"); c.LearnedFrom != "" || c.TargetBy != "ana" {
		t.Fatalf("la declarada quedó como aprendida: %+v", c)
	}
	if l.Result.Repos[2].Clients[0].Target != "" {
		t.Fatal("la vista modificó el resultado guardado")
	}

	// billing has a declaration of its own, and it differs: nothing is learned.
	own := store.WorkspaceLink{FromRepo: "billing", ClientType: "IRepositoryClient", ToRepo: "catalog", By: "luis"}
	v = restrictLinked(l, all, []store.WorkspaceLink{ana, own})
	if c := client(v, "billing"); c.Target != "catalog" || c.LearnedFrom != "" || c.TargetBy != "luis" {
		t.Fatalf("la declaración propia no manda: %+v", c)
	}

	// The repo the lesson comes from is hidden: this user learns nothing from it.
	v = restrictLinked(l, map[string]bool{"Org.DataGateway": true, "billing": true}, []store.WorkspaceLink{ana})
	if c := client(v, "billing"); c.Target != "" || c.LearnedFrom != "" {
		t.Fatalf("aprendió de un repo que no ve: %+v", c)
	}
	// The target is hidden: no edge to it.
	v = restrictLinked(l, map[string]bool{"catalog": true, "billing": true}, []store.WorkspaceLink{ana})
	if c := client(v, "billing"); c.Target != "" {
		t.Fatalf("aprendió un destino que no ve: %+v", c)
	}
}

// The entry a person names for a client's calls reaches the view, is
// learned by the other repos that use the client, and only an entry the
// target repo has can be declared.
func TestDeclaredClientEntry(t *testing.T) {
	all := map[string]bool{"catalog": true, "Org.DataGateway": true, "billing": true}
	l := clientWorkspace(902)
	l.Result.Repos[1].Entries = []model.Entry{{ID: "e1", Repo: "Org.DataGateway", Kind: model.EntryHTTP, Method: "POST", Route: "/data/{name}", HandlerFunc: "main.go#run:3"}}
	l.Result.Repos[2].Clients = []model.ExternalClient{{Type: "IRepositoryClient", Methods: []string{"QueryAsync"}, Calls: 4,
		Evidence: []model.Evidence{{Repo: "billing", Path: "Services/B.cs", Line: 9}}}}
	if !hasEntry(l.Result.Repos, "Org.DataGateway", "POST /data/{name}") || hasEntry(l.Result.Repos, "Org.DataGateway", "GET /x") || hasEntry(l.Result.Repos, "billing", "POST /data/{name}") {
		t.Fatal("hasEntry")
	}
	link := store.WorkspaceLink{FromRepo: "catalog", ClientType: "IRepositoryClient", ToRepo: "Org.DataGateway", ToEntry: "POST /data/{name}", By: "ana"}
	v := restrictLinked(l, all, []store.WorkspaceLink{link})
	got := map[string]graph.Client{}
	for _, c := range v.Result.Topology.Clients {
		got[c.Repo] = c
	}
	if c := got["catalog"]; c.Target != "Org.DataGateway" || c.TargetEntry != "POST /data/{name}" || c.LearnedFrom != "" {
		t.Errorf("catalog: %+v", c)
	}
	if c := got["billing"]; c.Target != "Org.DataGateway" || c.TargetEntry != "POST /data/{name}" || c.LearnedFrom != "catalog" {
		t.Errorf("billing no aprendió la entrada: %+v", c)
	}
	if l.Result.Repos[0].Clients[0].TargetEntry != "" {
		t.Fatal("la vista modificó el resultado guardado")
	}
}

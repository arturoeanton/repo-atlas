package c4

import (
	"strings"
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/flows"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/graph"
)

func ev(p string) model.Evidence { return model.Evidence{Path: p, Line: 1} }

func fixture() Model {
	catalog := model.RepoResult{
		Repo:    model.RepoRef{Name: "catalog"},
		Entries: []model.Entry{{Kind: model.EntryHTTP, Evidence: ev("Api/C.cs")}},
		Units: []model.Deployable{
			{Name: "Api", Dir: "Api", Kind: model.UnitService, Entries: map[string]int{"http": 9}, Evidence: ev("Api/Api.csproj")},
			{Name: "Worker", Dir: "Worker", Kind: model.UnitWorker, Entries: map[string]int{"job": 2}, Evidence: ev("Worker/Worker.csproj")},
			{Name: "tool", Dir: "tools/x", Kind: model.UnitCLI},
		},
	}
	gw := model.RepoResult{Repo: model.RepoRef{Name: "gateway"}, Entries: []model.Entry{{Kind: model.EntryHTTP, Evidence: ev("main.go")}}}
	node := func(id, kind, label, repo, infra string) graph.Node {
		return graph.Node{ID: id, Kind: kind, Label: label, Repo: repo, InfraKind: infra}
	}
	edge := func(from, to, kind, proto, label, file string) graph.Edge {
		return graph.Edge{From: from, To: to, Kind: kind, Protocol: proto, Label: label, Evidence: []model.Evidence{ev(file)}}
	}
	topo := graph.Topology{
		Nodes: []graph.Node{node("repo:catalog", "repo", "catalog", "catalog", ""), node("repo:gateway", "repo", "gateway", "gateway", ""),
			node("infra:postgres/shop", "infra", "PostgreSQL", "", "postgres"), node("infra:servicebus", "infra", "Azure Service Bus", "", "servicebus"),
			node("ext:temporal", "external", "Temporal", "", "")},
		Edges: []graph.Edge{
			edge("repo:catalog", "repo:gateway", graph.EdgeSync, "HTTP", "POST /query", "Api/Client.cs"),
			edge("repo:gateway", "infra:postgres/shop", graph.EdgeSync, "SQL", "SQL · items", "store.go"),
			edge("repo:catalog", "infra:servicebus", graph.EdgeAsync, "Azure Service Bus", "publica", "Api/Bus.cs"),
			edge("infra:servicebus", "repo:catalog", graph.EdgeAsync, "Azure Service Bus", "rates", "Worker/Consumer.cs"),
			edge("repo:catalog", "ext:temporal", graph.EdgeSync, "API", "API", "Worker/Run.cs"),
			edge("repo:catalog", "repo:gateway", graph.EdgeDep, "", "importa", "Api/x.cs"),
		},
	}
	p := func(id, label, layer, file string) flows.Participant {
		e := ev(file)
		return flows.Participant{ID: id, Label: label, Kind: "component", Repo: "catalog", Layer: layer, Evidence: &e}
	}
	fl := []flows.Flow{{Repo: "catalog",
		Participants: []flows.Participant{p("cmp:catalog:ItemsController", "ItemsController", "Controlador", "Api/Controllers/Items.cs"),
			p("cmp:catalog:ItemService", "ItemService", "Servicio", "Api/Services/ItemService.cs"), p("cmp:catalog:RatesJob", "RatesJob", "Componente", "Worker/Jobs/Rates.cs")},
		Steps: []flows.Step{
			{From: "actor:client", To: "cmp:catalog:ItemsController", Kind: flows.StepCall, Label: "GET /items"},
			{From: "cmp:catalog:ItemsController", To: "cmp:catalog:ItemService", Kind: flows.StepCall, Label: "ItemService.List()"},
			{From: "cmp:catalog:ItemService", To: "repo:gateway", Kind: flows.StepCall, Label: "POST /query"},
			{From: "cmp:catalog:ItemService", To: "cmp:catalog:ItemsController", Kind: flows.StepReturn, Label: "items"},
			{From: "cmp:catalog:RatesJob", To: "ext:temporal", Kind: flows.StepCall, Label: "ExecuteActivityAsync()"},
		}}}
	return Build("Shop", []model.RepoResult{catalog, gw}, topo, fl)
}

func TestBuild(t *testing.T) {
	m := fixture()
	var ids []string
	for _, e := range m.Elements {
		ids = append(ids, e.Kind+" "+e.ID)
	}
	want := "person person:user|container c:catalog/Api|container c:catalog/Worker|container c:gateway|store infra:postgres/shop|queue infra:servicebus|external ext:temporal"
	if got := strings.Join(ids, "|"); got != want {
		t.Errorf("elements:\n got %s\nwant %s", got, want)
	}
	var rels []string
	for _, r := range m.Rels {
		rels = append(rels, r.From+" -> "+r.To+" ["+r.Label+"]")
	}
	// Each relation leaves from the unit whose code makes it; the worker is
	// who consumes; the code dependency is not a runtime relation.
	for _, w := range []string{
		"c:catalog/Api -> c:gateway [POST /query]", "c:gateway -> infra:postgres/shop [SQL · items]", "c:catalog/Api -> infra:servicebus [publica]",
		"c:catalog/Worker -> infra:servicebus [consume rates]", "c:catalog/Worker -> ext:temporal [API]", "person:user -> c:catalog/Api [usa]",
	} {
		if !contains(rels, w) {
			t.Errorf("missing relation %q in\n%s", w, strings.Join(rels, "\n"))
		}
	}
	if len(m.Rels) != 6 {
		t.Errorf("%d relations: %v", len(m.Rels), rels)
	}
	if n := len(m.Components["c:catalog/Api"]); n != 2 {
		t.Errorf("Api has %d components", n)
	}
	if n := len(m.Components["c:catalog/Worker"]); n != 1 {
		t.Errorf("Worker has %d components", n)
	}
	v := m.ComponentsOf("c:catalog/Api")
	if len(v.Rels) != 2 || len(v.Elements) != 3 { // two components and the gateway they reach
		t.Errorf("components view: %d elements, %d rels", len(v.Elements), len(v.Rels))
	}
	ctx := m.Context()
	if len(ctx.Elements) != 3 || len(ctx.Rels) != 2 {
		t.Errorf("context: %+v", ctx)
	}
}

func TestExports(t *testing.T) {
	m := fixture()
	dsl := m.Structurizr()
	for _, w := range []string{
		`workspace "Shop"`, `person_user = person "Usuario"`, `c_catalog_Api = container "Api"`, `tags "Database"`,
		`cmp_catalog_ItemService = component "ItemService"`, `sys_Shop.c_catalog_Api -> sys_Shop.c_gateway "POST /query" "HTTP"`,
		`sys_Shop.c_catalog_Worker -> ext_temporal "API" "API"`, `systemContext sys_Shop`, `component sys_Shop.c_catalog_Api`,
	} {
		if !strings.Contains(dsl, w) {
			t.Errorf("Structurizr DSL lacks %q:\n%s", w, dsl)
		}
	}
	if strings.Count(dsl, "{") != strings.Count(dsl, "}") {
		t.Error("unbalanced braces in the DSL")
	}
	mm := m.Mermaid(LevelContainers, "")
	for _, w := range []string{"C4Container", `ContainerDb(infra_postgres_shop, "shop", "PostgreSQL"`, `ContainerQueue(infra_servicebus`, `System_Ext(ext_temporal`,
		`Rel(c_catalog_Api, c_gateway, "POST /query", "HTTP")`} {
		if !strings.Contains(mm, w) {
			t.Errorf("Mermaid lacks %q:\n%s", w, mm)
		}
	}
	if c := m.Mermaid(LevelContext, ""); !strings.Contains(c, "C4Context") || !strings.Contains(c, `System(system, "Shop"`) {
		t.Errorf("context:\n%s", c)
	}
	if c := m.Mermaid(LevelComponents, "c:catalog/Api"); !strings.Contains(c, "Container_Boundary(c_catalog_Api") || !strings.Contains(c, `Component(cmp_catalog_ItemsController`) {
		t.Errorf("components:\n%s", c)
	}
	g := m.ContainersView().Graph()
	if len(g.Nodes) != 7 || len(g.Edges) != 6 {
		t.Errorf("graph: %d nodes, %d edges", len(g.Nodes), len(g.Edges))
	}
}

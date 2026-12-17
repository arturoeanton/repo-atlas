package c4

import (
	"fmt"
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
		Facts: model.Facts{Functions: []model.Function{
			{ID: "f1", Name: "List", Class: "ItemService", Path: "Api/Services/ItemService.cs", Start: 8},
			{ID: "f2", Name: "Find", Class: "PriceRepository", Path: "Api/Data/PriceRepository.cs", Start: 12},
			{ID: "f3", Name: "Save", Class: "PriceRepository", Path: "Api/Data/PriceRepository.cs", Start: 30},
			{ID: "f4", Name: "Total", Class: "Price", Path: "Api/Domain/Price.cs", Start: 4},
			{ID: "f5", Name: "Fake", Class: "FakeRepository", Path: "Api.Tests/FakeRepository.cs", Start: 4, Test: true},
		}},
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
	// Two components a flow crosses and one of the code no flow reaches:
	// it is shown and says so. A domain type and a test double are not
	// components.
	var api []string
	for _, c := range m.Components["c:catalog/Api"] {
		api = append(api, fmt.Sprintf("%s %v %s", c.Name, c.Unreached, c.Desc))
	}
	if got, want := strings.Join(api, "|"), "ItemService false ItemService.cs|ItemsController false Items.cs|PriceRepository true PriceRepository.cs · "+UnreachedNote; got != want {
		t.Errorf("Api components:\n got %s\nwant %s", got, want)
	}
	if n := len(m.Components["c:catalog/Worker"]); n != 1 {
		t.Errorf("Worker has %d components", n)
	}
	v := m.ComponentsOf("c:catalog/Api")
	if len(v.Rels) != 2 || len(v.Elements) != 4 { // three components and the gateway they reach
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

// A repo of several programs is read outbound by outbound: each store,
// broker and call belongs to the program whose code makes it, shared code
// goes to every program made of it, and the names the deployment files
// give the programs resolve the hosts they call.
func TestCodeRelations(t *testing.T) {
	out := func(id, kind, file string, f func(*model.Outbound)) model.Outbound {
		o := model.Outbound{ID: id, Repo: "shop", Kind: kind, Evidence: ev(file)}
		f(&o)
		return o
	}
	shop := model.RepoResult{
		Repo: model.RepoRef{Name: "shop"},
		Units: []model.Deployable{
			{Name: "Orders", Dir: "src/Orders", Kind: model.UnitService, Lang: "csharp", Entries: map[string]int{"http": 3}, Code: []string{"src/Shared"}, Evidence: ev("src/Orders/Orders.csproj")},
			{Name: "Catalog", Dir: "src/Catalog", Kind: model.UnitService, Lang: "csharp", Entries: map[string]int{"http": 5}, Code: []string{"src/Shared"}, Evidence: ev("src/Catalog/Catalog.csproj")},
			{Name: "Web", Dir: "src/Web", Kind: model.UnitService, Lang: "csharp", UI: true, Entries: map[string]int{"http": 1}, Evidence: ev("src/Web/Web.csproj")},
		},
		Config: model.Config{Services: []model.DeclaredService{{Name: "catalog-api", Dir: "src/Catalog"}, {Name: "orders-api", Dir: "src/Orders"}}},
		Entries: []model.Entry{
			{ID: "e1", Repo: "shop", Kind: model.EntryConsumer, Broker: "rabbitmq", Topic: "StockConfirmed", Evidence: ev("src/Orders/Program.cs")},
		},
		Outbounds: []model.Outbound{
			out("o1", model.OutDB, "src/Orders/Repo.cs", func(o *model.Outbound) { o.DB, o.Store, o.Tables = "postgres", "ordersdb", []string{"Orders"} }),
			out("o2", model.OutDB, "src/Catalog/Repo.cs", func(o *model.Outbound) { o.DB, o.Store, o.Tables = "postgres", "catalogdb", []string{"Items"} }),
			out("o3", model.OutDB, "src/Shared/Outbox.cs", func(o *model.Outbound) { o.DB, o.Tables = "postgres", []string{"Outbox"} }),
			out("o4", model.OutProduce, "src/Orders/Start.cs", func(o *model.Outbound) { o.Broker, o.Topic = "rabbitmq", "OrderStarted" }),
			out("o5", model.OutHTTP, "src/Web/CatalogClient.cs", func(o *model.Outbound) { o.Method, o.Host, o.Route = "GET", "catalog-api", "/api/items" }),
		},
	}
	topo := graph.Build([]model.RepoResult{shop})
	m := Build("Shop", []model.RepoResult{shop}, topo, nil)
	var rels []string
	for _, r := range m.Rels {
		rels = append(rels, r.From+" -> "+r.To+" ["+r.Label+"]")
	}
	want := []string{
		"c:shop/Orders -> infra:postgres/ordersdb [SQL · Orders, Outbox]", // the shared outbox runs against each program's own database
		"c:shop/Catalog -> infra:postgres/catalogdb [SQL · Items, Outbox]",
		"c:shop/Orders -> infra:rabbitmq [publica OrderStarted; consume StockConfirmed]",
		"c:shop/Web -> c:shop/Catalog [GET /api/items]",
		"person:user -> c:shop/Web [usa]",
	}
	for _, w := range want {
		if !contains(rels, w) {
			t.Errorf("missing %q in\n%s", w, strings.Join(rels, "\n"))
		}
	}
	if len(rels) != len(want) {
		t.Errorf("%d relations:\n%s", len(rels), strings.Join(rels, "\n"))
	}
	for _, e := range m.Elements {
		if strings.Contains(e.ID, "/@") {
			t.Errorf("the repo-level store %s is drawn though no program reaches it", e.ID)
		}
	}
}

// A flow that crosses repos is told repo by repo; its steps still belong to
// the component whose code makes each call, and a file that only wires the
// routes of its classes is not a component.
func TestComponentsOfCrossRepoFlow(t *testing.T) {
	gw := model.RepoResult{Repo: model.RepoRef{Name: "gateway"}, Entries: []model.Entry{{Kind: model.EntryHTTP, Evidence: ev("routes/invoices.go")}},
		Facts: model.Facts{Functions: []model.Function{
			{ID: "g1", Name: "Create", Class: "Handler", Path: "routes/invoices.go", Start: 20, End: 40},
			{ID: "g2", Name: "Register", Path: "routes/invoices.go", Start: 5, End: 12},
			{ID: "g3", Name: "Verify", Class: "AuthMiddleware", Path: "middleware/auth.go", Start: 8, End: 30},
		}}}
	core := model.RepoResult{Repo: model.RepoRef{Name: "core"}, Entries: []model.Entry{{Kind: model.EntryGRPC, Evidence: ev("svc.go")}}}
	topo := graph.Topology{
		Nodes: []graph.Node{{ID: "repo:gateway", Kind: "repo", Label: "gateway", Repo: "gateway"}, {ID: "repo:core", Kind: "repo", Label: "core", Repo: "core"}},
		Edges: []graph.Edge{{From: "repo:gateway", To: "repo:core", Kind: graph.EdgeSync, Protocol: "gRPC", Label: "gRPC", Evidence: []model.Evidence{ev("routes/invoices.go")}}},
	}
	fl := []flows.Flow{{Repo: "gateway", Steps: []flows.Step{
		{From: "actor:client", To: "repo:gateway", Kind: flows.StepCall, Label: "POST /invoices", Evidence: model.Evidence{Repo: "gateway", Path: "routes/invoices.go", Line: 7}},
		{From: "repo:gateway", To: "repo:core", Kind: flows.StepCall, Label: "CreateInvoice · gRPC", Evidence: model.Evidence{Repo: "gateway", Path: "routes/invoices.go", Line: 31}},
		{From: "repo:core", To: "repo:gateway", Kind: flows.StepReturn, Label: "Invoice"},
	}}}
	m := Build("Shop", []model.RepoResult{gw, core}, topo, fl)
	var comps, rels []string
	for _, c := range m.Components["c:gateway"] {
		comps = append(comps, fmt.Sprintf("%s %v", c.Name, c.Unreached))
	}
	for _, r := range m.CompRels["c:gateway"] {
		rels = append(rels, r.From+" -> "+r.To+" ["+r.Label+"]")
	}
	if got, want := strings.Join(comps, "|"), "AuthMiddleware true|Handler false"; got != want {
		t.Errorf("components: %s, want %s", got, want)
	}
	if got, want := strings.Join(rels, "|"), "cmp:gateway:Handler -> c:core [CreateInvoice · gRPC]"; got != want {
		t.Errorf("relations: %s, want %s", got, want)
	}
}

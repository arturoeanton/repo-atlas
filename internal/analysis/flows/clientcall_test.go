package flows

import (
	"fmt"
	"strings"
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/graph"
)

// A call made through the client of another service's package is a step
// towards the repo that client reaches; while nothing says which repo that
// is, it is not drawn.
func TestCallThroughAPackageClient(t *testing.T) {
	catalog, src := repoOf(t, "catalog", map[string]string{
		"Api/ProductsController.cs": `using Microsoft.AspNetCore.Mvc;
using Acme.Contracts.Transport;

[ApiController]
[Route("products")]
public class ProductsController : ControllerBase
{
    private readonly ProductService _service;
    public ProductsController(ProductService service) { _service = service; }

    [HttpGet("{id}")]
    public async Task<IActionResult> Get(string id)
    {
        return Ok(await _service.Find(id));
    }
}
`,
		"Api/ProductService.cs": `using Acme.Contracts.Transport;

public class ProductService
{
    private readonly IRepositoryClient _repo;
    public ProductService(IRepositoryClient repo) { _repo = repo; }

    public async Task<object> Find(string id)
    {
        var req = new RepositoryRequest("products", id);
        var first = await _repo.QueryAsync(req);
        return await _repo.QueryAsync(req);
    }
}
`,
	})
	gateway, gsrc := repoOf(t, "datagateway", map[string]string{"main.go": "package main\n\nfunc main() {}\n"})
	for _, c := range catalog.Facts.Calls {
		if c.Name == "QueryAsync" {
			catalog.ClientCalls = append(catalog.ClientCalls, model.ClientCall{Type: "IRepositoryClient", Method: c.Name, FromFunc: c.Func, Evidence: model.Evidence{Repo: "catalog", Path: c.Path, Line: c.Line}})
		}
	}
	if len(catalog.ClientCalls) != 2 {
		t.Fatalf("calls through the client: %d, want 2", len(catalog.ClientCalls))
	}
	client := model.ExternalClient{Type: "IRepositoryClient", Methods: []string{"QueryAsync"}, Calls: 2, Evidence: []model.Evidence{catalog.ClientCalls[0].Evidence}}
	sources := map[string]map[string][]byte{"catalog": src, "datagateway": gsrc}
	flow := func(target string) Flow {
		c := client
		c.Target = target
		if target != "" {
			c.TargetBy = "ana"
		}
		catalog.Clients = []model.ExternalClient{c}
		repos := []model.RepoResult{catalog, gateway}
		return flowFor(t, BuildWithSources(repos, graph.Build(repos), sources), "GET /products/{id}")
	}

	f := flow("datagateway")
	// Service by service: the flow crosses repos.
	got := strings.Join(steps(f), "\n")
	if n := strings.Count(got, `call repo:catalog -> repo:datagateway "IRepositoryClient.QueryAsync() · products"`); n != 1 {
		t.Errorf("the call to the gateway is drawn %d times, want once:\n%s", n, got)
	}
	if !strings.HasPrefix(got, `call actor:client -> repo:catalog "GET /products/{id}"`) {
		t.Errorf("a flow that crosses repos does not start at its client:\n%s", got)
	}
	if !strings.Contains(got, `return repo:datagateway -> repo:catalog "respuesta"`) {
		t.Errorf("no answer from the gateway:\n%s", got)
	}
	if !f.CrossRepo || !strings.Contains(strings.Join(f.Repos, ","), "datagateway") {
		t.Errorf("the flow does not cross to the gateway: cross=%v repos=%v", f.CrossRepo, f.Repos)
	}
	// Class by class and method by method: the detail of the same flow.
	if f.Detail == nil {
		t.Fatal("a flow that crosses repos lost its detail by class")
	}
	var detail []string
	for _, s := range f.Detail.Steps {
		detail = append(detail, fmt.Sprintf("%d %s %s#%s -> %s#%s %q", s.N, s.Kind, s.From, s.FromFn, s.To, s.ToFn, s.Label))
	}
	want := []string{
		`1 call actor:client# -> cmp:catalog:ProductsController#Get "GET /products/{id}"`,
		`2 call cmp:catalog:ProductsController#Get -> cmp:catalog:ProductService#Find "ProductService.Find()"`,
		`3 call cmp:catalog:ProductService#Find -> repo:datagateway# "IRepositoryClient.QueryAsync() · products"`,
		`4 return repo:datagateway# -> cmp:catalog:ProductService#Find "respuesta"`,
	}
	if strings.Join(detail, "\n") != strings.Join(want, "\n") {
		t.Errorf("detail:\n%s\nwant:\n%s", strings.Join(detail, "\n"), strings.Join(want, "\n"))
	}
	ids := map[string]bool{}
	for _, p := range f.Detail.Participants {
		ids[p.ID] = p.Label != ""
	}
	for _, id := range []string{"actor:client", "cmp:catalog:ProductsController", "cmp:catalog:ProductService", "repo:datagateway"} {
		if !ids[id] {
			t.Errorf("detail without the participant %s (or without label): %v", id, ids)
		}
	}

	if got := strings.Join(steps(flow("")), "\n"); strings.Contains(got, "datagateway") {
		t.Errorf("a client without a declared target was drawn:\n%s", got)
	}
}

// A call that stays inside a class is not an arrow between classes, and it
// is what the method-by-method reading shows.
func TestCallsInsideAClassAreKeptForMethods(t *testing.T) {
	fl := build(t, "orders", map[string]string{
		"main.go": `package main

import (
	"database/sql"
	"net/http"
)

type Handler struct{ db *sql.DB }

func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	if r.Method == "" {
		http.Error(w, "no", http.StatusBadRequest)
		return
	}
	h.store(r.FormValue("id"))
}

func (h *Handler) store(id string) {
	h.db.Exec("INSERT INTO orders (id) VALUES ($1)", id)
}

func main() {
	h := &Handler{}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /orders", h.Create)
	http.ListenAndServe(":8080", mux)
}
`,
	})
	f := flowFor(t, fl, "POST /orders")
	for _, s := range f.Steps {
		if s.From == s.To {
			t.Errorf("class to class has an arrow inside a class: %+v", s)
		}
	}
	if f.Detail == nil {
		t.Fatalf("no detail for the methods: %v", steps(f))
	}
	var got []string
	for _, s := range f.Detail.Steps {
		got = append(got, fmt.Sprintf("%s %s#%s -> %s#%s", s.Kind, s.From, s.FromFn, s.To, s.ToFn))
	}
	want := []string{
		"call actor:client# -> cmp:orders:Handler#Create",
		"call cmp:orders:Handler#Create -> cmp:orders:Handler#store",
		"call cmp:orders:Handler#store -> infra:postgres/@orders#",
		"error cmp:orders:Handler#Create -> actor:client#",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("detail:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// When a person says which entry of the target receives the calls of a
// client, the flow goes on inside that repo, down to its database; the
// error endings of the first service go back to its own client.
func TestClientCallEntersTheDeclaredEntry(t *testing.T) {
	catalog, src := repoOf(t, "catalog", map[string]string{
		"Api/ProductsController.cs": `using Microsoft.AspNetCore.Mvc;
using Acme.Contracts.Transport;

[ApiController]
[Route("products")]
public class ProductsController : ControllerBase
{
    private readonly IRepositoryClient _repo;
    public ProductsController(IRepositoryClient repo) { _repo = repo; }

    [HttpGet("{id}")]
    public async Task<IActionResult> Get(string id)
    {
        if (id == "") return BadRequest();
        var query = Queries.Build("catalog", "get_product", id);
        return Ok(await _repo.QueryAsync(query));
    }
}
`,
	})
	gateway, gsrc := repoOf(t, "datagateway", map[string]string{
		"main.go": `package main

import (
	"database/sql"
	"net/http"
)

var db *sql.DB

func runQuery(w http.ResponseWriter, r *http.Request) {
	db.Query("SELECT id, name FROM products WHERE id = $1", r.PathValue("id"))
}

func main() {
	http.HandleFunc("POST /data/{name}", runQuery)
	http.ListenAndServe(":8080", nil)
}
`,
	})
	for _, c := range catalog.Facts.Calls {
		if c.Name == "QueryAsync" {
			catalog.ClientCalls = append(catalog.ClientCalls, model.ClientCall{Type: "IRepositoryClient", Method: c.Name, FromFunc: c.Func, Evidence: model.Evidence{Repo: "catalog", Path: c.Path, Line: c.Line}})
		}
	}
	if len(catalog.ClientCalls) != 1 {
		t.Fatalf("calls through the client: %d, want 1", len(catalog.ClientCalls))
	}
	sources := map[string]map[string][]byte{"catalog": src, "datagateway": gsrc}
	flow := func(entry string) string {
		catalog.Clients = []model.ExternalClient{{Type: "IRepositoryClient", Methods: []string{"QueryAsync"}, Calls: 1, Target: "datagateway", TargetBy: "ana", TargetEntry: entry,
			Evidence: []model.Evidence{catalog.ClientCalls[0].Evidence}}}
		repos := []model.RepoResult{catalog, gateway}
		return strings.Join(steps(flowFor(t, BuildWithSources(repos, graph.Build(repos), sources), "GET /products/{id}")), "\n")
	}
	got := flow("POST /data/{name}")
	for _, want := range []string{
		`call actor:client -> repo:catalog "GET /products/{id}"`,
		`call repo:catalog -> repo:datagateway "IRepositoryClient.QueryAsync() · catalog / get_product"`,
		`call repo:datagateway -> infra:postgres`,
		`return repo:datagateway -> repo:catalog "respuesta"`,
		`error repo:catalog -> actor:client "400 Bad Request`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in:\n%s", want, got)
		}
	}
	// Without the entry, or with one the repo does not have, it stops at
	// the service.
	for _, entry := range []string{"", "POST /nothing"} {
		if got := flow(entry); strings.Contains(got, "repo:datagateway -> infra:") || !strings.Contains(got, `call repo:catalog -> repo:datagateway`) {
			t.Errorf("entry %q:\n%s", entry, got)
		}
	}
}

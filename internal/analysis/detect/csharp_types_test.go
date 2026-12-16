package detect

import (
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/csindex"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

const siigoController = `using Siigo.Library.Contracts.Persistence.Transport;
[ApiController]
[Route("api/cost-centers")]
public class CostCentersController : ControllerBase {
    private readonly IRepositoryClient _repo;
    [HttpGet]
    public async Task<IActionResult> List(CancellationToken ct) {
        var req = RepositoryClientExtensions.BuildQuery("catalog", "buscar_centros_costos", null);
        var rows = await _repo.QueryAsync(req, ct);
        return Ok(rows);
    }
}`

func withIndex(t *testing.T, doc string) func(*Input) {
	t.Helper()
	ix, err := csindex.Parse([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	return func(in *Input) {
		in.CS = ix
		in.Config.Dependencies = []model.Dependency{{Name: "Siigo.Library.Contracts", Manifest: "x.csproj"}}
	}
}

// «_repo.QueryAsync» on a client from a NuGet package is not SQL to a
// database: it is recorded as an external client, whatever the field is named.
func TestRoslynExternalClientIsNotDB(t *testing.T) {
	files := map[string]string{"Controllers/CostCentersController.cs": siigoController}
	// Without the index the old syntactic rule fires (the bug).
	before := runSrc(t, files)
	db := 0
	for _, o := range before.Outbounds {
		if o.Kind == model.OutDB {
			db++
		}
	}
	if db == 0 {
		t.Skip("la regla sintáctica ya no marca _repo como base de datos")
	}
	r := runSrcWith(t, files, withIndex(t, `{"version":1,"files":1,"calls":[
		{"path":"Controllers/CostCentersController.cs","line":9,"name":"QueryAsync","recv":"IRepositoryClient","recv_kind":"external",
		 "usings":["Siigo.Library.Contracts.Persistence.Transport"]},
		{"path":"Controllers/CostCentersController.cs","line":9,"name":"QueryAsync","recv":"IRepositoryClient","recv_kind":"external"}]}`))
	for _, o := range r.Outbounds {
		if o.Kind == model.OutDB {
			t.Errorf("arista a base de datos inventada: %+v", o)
		}
	}
	// One call is below the noise threshold (2): add a second call site.
	files["Controllers/Other.cs"] = siigoController
	r = runSrcWith(t, files, withIndex(t, `{"version":1,"files":2,"calls":[
		{"path":"Controllers/CostCentersController.cs","line":9,"name":"QueryAsync","recv":"IRepositoryClient","recv_kind":"external","usings":["Siigo.Library.Contracts.Persistence.Transport"]},
		{"path":"Controllers/Other.cs","line":9,"name":"QueryAsync","recv":"IRepositoryClient","recv_kind":"external","usings":["Siigo.Library.Contracts.Persistence.Transport"]}]}`))
	if len(r.Clients) != 1 {
		t.Fatalf("clientes: %+v", r.Clients)
	}
	c := r.Clients[0]
	if c.Type != "IRepositoryClient" || c.Calls != 2 || c.Namespace != "Siigo.Library.Contracts.Persistence.Transport" || c.Package != "Siigo.Library.Contracts" || len(c.Evidence) != 2 {
		t.Fatalf("cliente: %+v", c)
	}
}

// The same call on a real driver type (Dapper over NpgsqlConnection) stays a
// database access, even with a field name the heuristics do not know.
func TestRoslynDriverIsDB(t *testing.T) {
	files := map[string]string{"Data/Orders.cs": `public class Orders {
    private readonly NpgsqlConnection _cn;
    public Task<IEnumerable<Order>> List() => _cn.QueryAsync<Order>("SELECT id FROM orders");
}`}
	r := runSrcWith(t, files, withIndex(t, `{"version":1,"files":1,"calls":[
		{"path":"Data/Orders.cs","line":3,"name":"QueryAsync","recv":"NpgsqlConnection","recv_kind":"external"}]}`))
	var got []model.Outbound
	for _, o := range r.Outbounds {
		if o.Kind == model.OutDB {
			got = append(got, o)
		}
	}
	if len(got) != 1 || len(got[0].Tables) != 1 || got[0].Tables[0] != "orders" || len(r.Clients) != 0 {
		t.Fatalf("db=%+v clients=%+v", got, r.Clients)
	}
}

// A repo type deriving from EF Core's DbContext (an unresolved base) is the
// database too.
func TestRoslynDbContextBase(t *testing.T) {
	v, _ := csClassify(csindex.Call{Name: "ToListAsync", Recv: "IQueryable", RecvKind: "framework", Root: "AppDb", RootKind: "repo", RootBases: []string{"DbContext"}})
	if v != csDriver {
		t.Fatalf("veredicto %v", v)
	}
	if v, _ := csClassify(csindex.Call{Name: "QueryAsync", Recv: "Store", RecvKind: "repo"}); v != csOwnCode {
		t.Fatalf("tipo propio: %v", v)
	}
}

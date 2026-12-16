package detect

import "testing"

// A .NET service whose «_db.QueryAsync(sql)» is its own client of a data
// gateway: the call is HTTP to the gateway, not SQL to a database. The SQL
// text is kept apart (DBVia) for the data model.
func TestDataGatewayClientIsNotDB(t *testing.T) {
	r := runSrc(t, map[string]string{
		"src/Clients/DataGatewayClient.cs": `public class DataGatewayClient : IDataGateway {
    private readonly HttpClient _http;
    public DataGatewayClient(HttpClient http) { _http = http; }
    public async Task<List<T>> QueryAsync<T>(string sql, object args) {
        var res = await _http.PostAsJsonAsync("query", new { sql, args });
        return await res.Content.ReadFromJsonAsync<List<T>>();
    }
    public async Task ExecuteAsync(string sql, object args) {
        await _http.PostAsJsonAsync("exec", new { sql, args });
    }
}`,
		"src/Controllers/OrdersController.cs": `[ApiController]
[Route("api/orders")]
public class OrdersController : ControllerBase {
    private readonly IDataGateway _db;
    [HttpGet("{customerId}")]
    public async Task<IActionResult> List(int customerId) {
        var rows = await _db.QueryAsync<Order>("SELECT id, total FROM orders WHERE customer_id = @customerId", new { customerId });
        return Ok(rows);
    }
}`,
	})
	for _, o := range r.Outbounds {
		if o.Kind == "db" {
			t.Errorf("unexpected db outbound %+v", o)
		}
	}
	routes := map[string]bool{}
	for _, o := range r.Outbounds {
		if o.Kind == "http" {
			routes[o.Method+" "+o.Route] = true
		}
	}
	for _, w := range []string{"POST /query", "POST /exec"} {
		if !routes[w] {
			t.Errorf("missing %s in %v", w, routes)
		}
	}
	if len(r.DBVia) != 1 || r.DBVia[0].Via != "DataGatewayClient.QueryAsync" || len(r.DBVia[0].Tables) != 1 || r.DBVia[0].Tables[0] != "orders" {
		t.Errorf("DBVia = %+v", r.DBVia)
	}
}

// Real Dapper over a connection stays SQL to the database.
func TestDapperStaysDB(t *testing.T) {
	r := runSrc(t, map[string]string{
		"src/Repo.cs": `using Dapper;
public class OrderRepo {
    private readonly IDbConnection _db;
    public Task<IEnumerable<Order>> List(int c) => _db.QueryAsync<Order>("SELECT id FROM orders WHERE customer_id = @c", new { c });
}`,
	})
	n := 0
	for _, o := range r.Outbounds {
		if o.Kind == "db" {
			n++
		}
	}
	if n != 1 || len(r.DBVia) != 0 {
		t.Errorf("db outbounds = %d, via = %+v", n, r.DBVia)
	}
}

package detect

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// A Cosmos DB client, by its resolved type: the database and the container
// the code names, and each item operation as a read or a write.
func TestCSharpCosmosContainer(t *testing.T) {
	files := map[string]string{"src/Orders/OrderStore.cs": `using Microsoft.Azure.Cosmos;
namespace Orders;
public class OrderStore
{
    private const string Db = "shopdb";
    private readonly Container _container;
    public OrderStore(CosmosClient client)
    {
        _container = client.GetContainer(Db, "orders");
    }
    public async Task Save(Order order)
    {
        await _container.UpsertItemAsync(order, new PartitionKey(order.Id));
    }
    public async Task<Order> Get(string id)
    {
        var r = await _container.ReadItemAsync<Order>(id, new PartitionKey(id));
        return r.Resource;
    }
    public Task Remove(string id) => _container.DeleteItemAsync<Order>(id, new PartitionKey(id));
}
`}
	call := func(line int, name, recv string) string {
		return fmt.Sprintf(`{"path":"src/Orders/OrderStore.cs","line":%d,"name":%q,"recv":%q,"recv_full":"Microsoft.Azure.Cosmos.%s","recv_kind":"external","usings":["Microsoft.Azure.Cosmos"]}`, line, name, recv, recv)
	}
	r := runSrcWith(t, files, withIndex(t, `{"version":1,"files":1,"calls":[`+strings.Join([]string{
		call(9, "GetContainer", "CosmosClient"), call(13, "UpsertItemAsync", "Container"),
		call(17, "ReadItemAsync", "Container"), call(20, "DeleteItemAsync", "Container"),
	}, ",")+`]}`))
	var got []string
	for _, o := range r.Outbounds {
		if o.Kind == model.OutDB {
			got = append(got, fmt.Sprintf("%s %s %s store=%s tables=%s @%d", o.DB, o.Method, o.Access, o.Store, strings.Join(o.Tables, ","), o.Evidence.Line))
		}
	}
	sort.Strings(got)
	want := []string{
		"cosmosdb DeleteItemAsync write store=shopdb tables=orders @20",
		"cosmosdb GetContainer read store=shopdb tables=orders @9",
		"cosmosdb ReadItemAsync read store=shopdb tables=orders @17",
		"cosmosdb UpsertItemAsync write store=shopdb tables=orders @13",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// A file that names two containers does not guess which one an
	// operation is on.
	files["src/Orders/OrderStore.cs"] = strings.Replace(files["src/Orders/OrderStore.cs"], `    public async Task Save(`, `    public Container Audit(CosmosClient c) => c.GetContainer(Db, "audit");
    public async Task Save(`, 1)
	r = runSrcWith(t, files, withIndex(t, `{"version":1,"files":1,"calls":[`+strings.Join([]string{
		call(9, "GetContainer", "CosmosClient"), call(11, "GetContainer", "CosmosClient"), call(14, "UpsertItemAsync", "Container"),
	}, ",")+`]}`))
	seen := false
	for _, o := range r.Outbounds {
		seen = seen || o.Method == "UpsertItemAsync"
		if o.Method == "UpsertItemAsync" && len(o.Tables) != 0 {
			t.Errorf("contenedor adivinado entre dos: %+v", o)
		}
	}
	if !seen {
		t.Error("la operación sobre el contenedor no está")
	}
}

package detect

import (
	"sort"
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// A request built by hand in .NET: the message created with its method and
// address, directly or through a helper of the class that adds the headers.
func TestCSharpHttpRequestMessage(t *testing.T) {
	res := runSrc(t, map[string]string{"Clients/InventoryClient.cs": `using System.Net.Http;

public class InventoryClient
{
    private readonly HttpClient _httpClient;
    public InventoryClient(HttpClient httpClient) { _httpClient = httpClient; }

    public async Task<Category> GetById(string id, CancellationToken ct)
    {
        using var request = CreateRequest(HttpMethod.Get, $"api/inventory/categories/{id}");
        return await SendAsync<Category>(request, ct);
    }

    public async Task<Category> Create(CreateCategory body, CancellationToken ct)
    {
        using var httpRequest = CreateRequest(HttpMethod.Post, "api/inventory/categories");
        return await SendAsync<Category>(httpRequest, ct);
    }

    public async Task Ping(CancellationToken ct)
    {
        var msg = new HttpRequestMessage(HttpMethod.Delete, "https://inventory.acme.io/api/sessions");
        await _httpClient.SendAsync(msg, ct);
    }

    private HttpRequestMessage CreateRequest(HttpMethod method, string path)
    {
        var request = new HttpRequestMessage(method, path);
        request.Headers.TryAddWithoutValidation("X-Company-Id", "1");
        return request;
    }

    private async Task<T> SendAsync<T>(HttpRequestMessage request, CancellationToken ct)
    {
        using var response = await _httpClient.SendAsync(request, ct);
        return default;
    }
}
`})
	var got []string
	for _, o := range res.Outbounds {
		if o.Kind == model.OutHTTP {
			got = append(got, o.Method+" "+o.Host+" "+o.Route)
		}
	}
	sort.Strings(got)
	wantSet(t, got,
		"DELETE inventory.acme.io /api/sessions",
		"GET  /api/inventory/categories/{id}",
		"POST  /api/inventory/categories",
	)
}

// Where a typed client goes is what the program binds its options to: the
// setting when the files only give a developer's address, the default of the
// options class when it names a real host.
func TestCSharpClientAddressFromOptions(t *testing.T) {
	res := runSrc(t, map[string]string{
		"Api/Program.cs": `var builder = WebApplication.CreateBuilder(args);
builder.Services.AddOptions<InventoryApiOptions>()
    .BindConfiguration(InventoryApiOptions.SectionName)
    .ValidateOnStart();
builder.Services.AddHttpClient<IInventoryClient, InventoryClient>((sp, client) =>
{
    var opts = sp.GetRequiredService<IOptions<InventoryApiOptions>>().Value;
    client.BaseAddress = new Uri(opts.BaseUrl.TrimEnd('/') + "/");
});
`,
		"Api/InventoryApiOptions.cs": `public sealed class InventoryApiOptions
{
    public const string SectionName = "InventoryApi";
    public string BaseUrl { get; set; } = string.Empty;
}
`,
		"Api/RatesOptions.cs": `public sealed class RatesOptions
{
    public string BaseUrl { get; set; } = "https://rates.acme.io/service/v1";
}
`,
		"Api/InventoryClient.cs": `public class InventoryClient : IInventoryClient
{
    private readonly HttpClient _httpClient;
    public InventoryClient(HttpClient httpClient) { _httpClient = httpClient; }

    public async Task<Item> Get(string id)
    {
        return await _httpClient.GetFromJsonAsync<Item>($"api/inventory/items/{id}");
    }
}
`,
		"Api/RatesProvider.cs": `public class RatesProvider
{
    private readonly HttpClient _httpClient;
    private readonly IOptions<RatesOptions> _options;
    public RatesProvider(HttpClient httpClient, IOptions<RatesOptions> options) { _httpClient = httpClient; _options = options; }

    public async Task<string> Get(string day)
    {
        var url = $"{_options.Value.BaseUrl}/series/{day}";
        return await _httpClient.GetStringAsync(url);
    }
}
`,
		"Api/OrdersClient.cs": `public class OrdersClient
{
    private readonly HttpClient _httpClient;
    private readonly IOptions<OrdersOptions> _options;
    public OrdersClient(HttpClient httpClient, IOptions<OrdersOptions> options)
    {
        _httpClient = httpClient;
        _options = options;
        _httpClient.BaseAddress = new Uri(_options.Value.BaseUrl);
    }

    public async Task Send(Order o)
    {
        await _httpClient.PostAsJsonAsync("/api/orders", o);
    }
}
`,
		"Api/Startup.cs": `public static class Startup
{
    public static void Add(IServiceCollection services, IConfiguration cfg)
    {
        services.Configure<OrdersOptions>(cfg.GetSection("OrdersApi"));
    }
}
`,
	}, model.Config{Env: map[string]string{"InventoryApi:BaseUrl": "http://localhost:3013"}})
	var got []string
	for _, o := range res.Outbounds {
		if o.Kind == model.OutHTTP {
			got = append(got, o.Method+" ["+o.Host+"|"+o.BaseRef+"] "+o.Route)
		}
	}
	sort.Strings(got)
	wantSet(t, got,
		"GET [rates.acme.io|] /service/v1/series/{day}",
		"GET [|InventoryApi:BaseUrl] /api/inventory/items/{id}",
		"POST [|OrdersApi:BaseUrl] /api/orders",
	)
}

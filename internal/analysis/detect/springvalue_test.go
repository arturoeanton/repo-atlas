package detect

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

func springOuts(res Result) string {
	var out []string
	for _, o := range res.Outbounds {
		if o.Kind == model.OutHTTP {
			out = append(out, fmt.Sprintf("%s host=%q route=%q base=%q", o.Method, o.Host, o.Route, o.BaseRef))
		}
	}
	sort.Strings(out)
	return strings.Join(out, " | ")
}

// The base of a Spring call is the @Value injected into the name it is
// built from: the variable of the address and the written route.
func TestSpringValueIsTheBaseOfTheCall(t *testing.T) {
	const head = "package acme;\n\nimport org.springframework.beans.factory.annotation.Value;\nimport org.springframework.http.HttpMethod;\nimport org.springframework.web.client.RestTemplate;\n\n"
	for name, c := range map[string]struct{ src, want string }{
		"constructor parameter kept in a field": {head + `public class Ledger {
    private final RestTemplate restTemplate = new RestTemplate();
    private String balancesApiUri;

    public Ledger(@Value("http://${BALANCES_API_ADDR}/balances") String balancesApiUri) {
        this.balancesApiUri = balancesApiUri;
    }

    int balance(String acct) {
        String uri = balancesApiUri + "/" + acct;
        return restTemplate.exchange(uri, HttpMethod.GET, null, Integer.class).getBody();
    }
}
`, `GET host="" route="/balances/{acct}" base="BALANCES_API_ADDR"`},
		"field with a default": {head + `public class Ledger {
    private final RestTemplate restTemplate = new RestTemplate();
    @Value("${orders.url:http://localhost:9000}")
    private String ordersUrl;

    String order(String id) {
        return restTemplate.getForObject(ordersUrl + "/orders/" + id, String.class);
    }
}
`, `GET host="" route="/orders/{id}" base="orders.url"`},
		"a literal address": {head + `public class Ledger {
    private final RestTemplate restTemplate = new RestTemplate();
    @Value("http://pricing:8080/v1")
    private String pricing;

    String price(String sku) {
        return restTemplate.getForObject(pricing + "/prices/" + sku, String.class);
    }
}
`, `GET host="pricing" route="/v1/prices/{sku}" base=""`},
		"a name nothing is injected into": {head + `public class Ledger {
    private final RestTemplate restTemplate = new RestTemplate();
    @Value("${retries}")
    private int retries;
    private String base;

    String get(String id) {
        return restTemplate.getForObject(base + "/items/" + id, String.class);
    }
}
`, `GET host="" route="/items/{id}" base="base"`},
	} {
		if got := springOuts(runSrc(t, map[string]string{"src/main/java/acme/Ledger.java": c.src})); got != c.want {
			t.Errorf("%s:\n got %s\nwant %s", name, got, c.want)
		}
	}
}

func TestSpringValues(t *testing.T) {
	got := springValues([]byte("class A(@Value(\"\\${PAY_ADDR}\") private val payAddr: String) {\n  @field:Value(\"http://\\${STOCK_HOST}/stock\")\n  lateinit var stock: String\n}\n"))
	if got["payAddr"] != "${PAY_ADDR}" || got["stock"] != "http://${STOCK_HOST}/stock" {
		t.Errorf("kotlin: %v", got)
	}
}

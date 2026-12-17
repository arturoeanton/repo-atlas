package detect

import (
	"sort"
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// The HTTP calls of a Flutter app: package:http with Uri.parse and
// Uri.https, a Dio instance, an address kept in a variable, and a base read
// at build time. A field of an object is not the constant of the same name.
func TestDartHTTPCalls(t *testing.T) {
	res := runSrc(t, map[string]string{"lib/api.dart": `import 'package:http/http.dart' as http;
import 'package:dio/dio.dart';

const apiBase = String.fromEnvironment('API_BASE');
const id = 'id';

class Config {
  static const billing = 'https://billing.acme.io';
}

class OrdersApi {
  final Dio _dio;
  final http.Client client;
  OrdersApi(this._dio, this.client);

  Future<void> one(Order order) async {
    await http.get(Uri.parse('https://api.acme.io/v1/orders/${order.id}'));
  }

  Future<void> two(String userId) async {
    Uri uri = Uri.parse('$apiBase/users/$userId');
    await client.get(uri);
  }

  Future<void> three(Credentials credentials, Order order) async {
    final url = '${credentials.url}/orders/${order.id}';
    await _dio.put(url, data: order);
    await _dio.post(credentials.url + '/orders');
  }

  Future<void> four() async {
    await http.delete(Uri.https('api.acme.io', '/v1/sessions'));
    await _dio.get(Config.billing + '/invoices');
    prefs.get('theme');
    cache.delete('/tmp/x');
  }
}
`})
	var got []string
	for _, o := range res.Outbounds {
		if o.Kind == model.OutHTTP {
			got = append(got, o.Method+" "+o.Host+" "+o.Route+" "+o.BaseRef)
		}
	}
	sort.Strings(got)
	wantSet(t, got,
		"GET api.acme.io /v1/orders/{id} ",
		"GET  /users/{userId} API_BASE",
		"PUT  /orders/{id} credentials.url",
		"POST  /orders credentials.url",
		"DELETE api.acme.io /v1/sessions ",
		"GET billing.acme.io /invoices ",
	)
}

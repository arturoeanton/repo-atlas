package detect

import (
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// A host that is only the fallback of a variable says so; one a
// configuration sets does not, and a loopback fallback names nobody.
func TestHostFromEnvDefault(t *testing.T) {
	files := map[string]string{"app/clients.py": `import os
import requests

ORDERS_URL = os.getenv("ORDERS_URL", "http://orders:8080")
BILLING_URL = os.getenv("BILLING_URL", "http://billing:9000")
LOCAL_URL = os.environ.get("LOCAL_URL", "http://localhost:7000")


def orders():
    return requests.get(ORDERS_URL + "/orders")


def billing():
    return requests.get(BILLING_URL + "/invoices")


def local():
    return requests.get(LOCAL_URL + "/ping")
`}
	r := runSrc(t, files, model.Config{Env: map[string]string{"BILLING_URL": "http://billing-prod:9000"}})
	got := map[string]string{}
	for _, o := range r.Outbounds {
		if o.Kind == model.OutHTTP {
			got[o.Route] = o.Host + "|" + o.HostFrom
		}
	}
	want := map[string]string{
		"/orders":   "orders|valor por defecto de ORDERS_URL",
		"/invoices": "billing-prod|",
		"/ping":     "|",
	}
	for route, w := range want {
		if got[route] != w {
			t.Errorf("%s: %q, want %q (todo: %v)", route, got[route], w, got)
		}
	}
}

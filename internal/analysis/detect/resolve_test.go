package detect

import "testing"

func TestNormalizeRoute(t *testing.T) {
	cases := map[string]string{
		"/v1/invoices/{id}/void":      "/v1/invoices/{}/void",
		"/v1/invoices/:id/void":       "/v1/invoices/{}/void",
		"/v1/invoices/${id}/void":     "/v1/invoices/{}/void",
		"/v1/portfolio?customer=${x}": "/v1/portfolio",
		"v1/payments/":                "/v1/payments",
	}
	for in, want := range cases {
		if got := NormalizeRoute(in); got != want {
			t.Errorf("NormalizeRoute(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSplitURL(t *testing.T) {
	h, p, b := SplitURL("http://api-gateway:8080/v1/invoices")
	if h != "api-gateway" || p != "/v1/invoices" || b != "" {
		t.Fatalf("got %q %q %q", h, p, b)
	}
	h, p, b = SplitURL("${API_BASE}/v1/invoices")
	if h != "" || p != "/v1/invoices" || b != "API_BASE" {
		t.Fatalf("got %q %q %q", h, p, b)
	}
}

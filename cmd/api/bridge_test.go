package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBridgeGuardRefusesBrowsers(t *testing.T) {
	h := bridgeGuard(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) }))
	req := func(host, ctype, origin string) int {
		r := httptest.NewRequest(http.MethodPost, "http://"+host+"/run", strings.NewReader(`{"prompt":"hola"}`))
		if ctype != "" {
			r.Header.Set("Content-Type", ctype)
		}
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	for _, c := range []struct {
		host, ctype, origin string
		want                int
	}{
		{"127.0.0.1:8765", "application/json", "", 200},
		{"host.docker.internal:8765", "application/json", "", 200},
		{"127.0.0.1:8765", "text/plain", "", http.StatusUnsupportedMediaType}, // simple CORS request
		{"127.0.0.1:8765", "application/json", "https://evil.example", http.StatusForbidden},
		{"evil.example:8765", "application/json", "", http.StatusForbidden}, // DNS rebinding
	} {
		if got := req(c.host, c.ctype, c.origin); got != c.want {
			t.Errorf("%+v: %d", c, got)
		}
	}
	t.Setenv("AGY_BRIDGE_TOKEN", "t0k")
	h = bridgeGuard(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	if got := req("127.0.0.1:8765", "application/json", ""); got != http.StatusUnauthorized {
		t.Errorf("sin token: %d", got)
	}
}

package httpadapter

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPatternRouting(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /test/items/{id}", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(r.PathValue("id")))
	})
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/test/items/42", nil))
	if rec.Body.String() != "42" {
		t.Fatalf("got %q", rec.Body.String())
	}
}

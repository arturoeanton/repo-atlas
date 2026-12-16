package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
)

func TestChiParamExtraction(t *testing.T) {
	r := chi.NewRouter()
	r.Get("/test/echo/{word}", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(chi.URLParam(r, "word")))
	})

	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/test/echo/hello", nil))
	if rec.Body.String() != "hello" {
		t.Fatalf("got %q", rec.Body.String())
	}
}

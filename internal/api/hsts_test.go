package api

import (
	"net/http/httptest"
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/app"
)

// HSTS only when the deployment is served over https (it would break a local
// http setup for a year otherwise).
func TestHSTSOnlyOverHTTPS(t *testing.T) {
	for _, c := range []struct {
		web  string
		want bool
	}{{"https://atlas.example", true}, {"http://localhost:5173", false}} {
		s := &Server{Cfg: app.Config{WebURL: c.web, APIURL: c.web}}
		res, err := s.App().Test(httptest.NewRequest("GET", "/api/no-existe", nil))
		if err != nil {
			t.Fatal(err)
		}
		if got := res.Header.Get("Strict-Transport-Security") != ""; got != c.want {
			t.Errorf("%s: HSTS=%v, quiero %v", c.web, got, c.want)
		}
	}
}

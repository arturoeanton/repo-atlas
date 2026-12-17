package api_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

// The owner corrects the C4 model by hand: a name, a relation the code does
// not show. Both are drawn as made by hand, reach the exports, and never
// show a repo the reader may not see.
func TestC4Edits(t *testing.T) {
	c := setup(t)
	tn := tenantWithGateway(t, c)
	ws := "/api/workspaces/" + tn.ws
	put := func(body string) int {
		code, _ := tn.c.do(http.MethodPut, ws+"/c4/edits", body)
		return code
	}
	get := func() string {
		code, out := tn.c.do(http.MethodGet, ws+"/c4", "")
		if code != 200 {
			t.Fatalf("GET c4: %d %.200s", code, out)
		}
		return string(out)
	}
	if out := get(); !strings.Contains(out, `"can_edit":true`) || !strings.Contains(out, `"edits":[]`) {
		t.Fatalf("modelo sin correcciones: %.300s", out)
	}

	// what is refused
	for body, want := range map[string]int{
		`{"kind":"name","target":"c:nope","text":"X"}`:                                         400,
		`{"kind":"name","target":"c:invoices-core","text":""}`:                                 400,
		`{"kind":"name","target":"c:invoices-core","text":"` + strings.Repeat("x", 121) + `"}`: 400,
		`{"kind":"rel","target":"c:invoices-core","to":"c:invoices-core","text":"x"}`:          400,
		`{"kind":"rel","target":"c:invoices-core","to":"c:nope","text":"x"}`:                   400,
		`{"kind":"other","target":"c:invoices-core","text":"x"}`:                               400,
		`not json`: 400,
	} {
		if code := put(body); code != want {
			t.Errorf("PUT %.60s: %d, want %d", body, code, want)
		}
	}
	// nobody edits the demo workspace
	if code, b := c.do(http.MethodPost, "/api/auth/dev", ""); code != 200 {
		t.Fatalf("dev login: %d %s", code, b)
	}
	if code, _ := c.do(http.MethodPut, "/api/workspaces/acme/c4/edits", `{"kind":"name","target":"c:invoices-core","text":"X"}`); code != 403 {
		t.Errorf("demo: %d, want 403", code)
	}

	if code := put(`{"kind":"name","target":"c:invoices-core","text":"Facturación"}`); code != 200 {
		t.Fatalf("renombrar: %d", code)
	}
	if code := put(`{"kind":"rel","target":"c:billing-service","to":"c:invoices-core","text":"concilia pagos"}`); code != 200 {
		t.Fatalf("relación: %d", code)
	}
	if code := put(`{"kind":"rel","target":"c:billing-service","to":"c:api-gateway","text":"avisa al gateway"}`); code != 200 {
		t.Fatalf("relación al gateway: %d", code)
	}
	out := get()
	for _, want := range []string{`"label":"Facturación"`, "en el código: invoices-core", "renombrado por " + tn.user.Login,
		"concilia pagos (declarada)", `"confidence":"declarada"`, "declarada por " + tn.user.Login, "avisa al gateway"} {
		if !strings.Contains(out, want) {
			t.Errorf("el modelo no trae %q", want)
		}
	}
	if code, mm := tn.c.do(http.MethodGet, "/api/export/c4?workspace="+tn.ws+"&format=mermaid&level=containers", ""); code != 200 ||
		!strings.Contains(string(mm), "Facturación") || !strings.Contains(string(mm), "concilia pagos (declarada)") {
		t.Errorf("la exportación no trae las correcciones: %d", code)
	}
	if code, dsl := tn.c.do(http.MethodGet, "/api/export/c4?workspace="+tn.ws+"&format=structurizr", ""); code != 200 || !strings.Contains(string(dsl), "concilia pagos (declarada)") {
		t.Errorf("Structurizr no trae la relación declarada: %d", code)
	}

	// a repo the reader may no longer see takes its declared relation with it
	if err := c.srv.Store.RevokeReposExcept(context.Background(), tn.user.ID, nil); err != nil {
		t.Fatal(err)
	}
	if out := get(); strings.Contains(out, "gateway") || !strings.Contains(out, "concilia pagos") {
		t.Errorf("después de revocar: nombra al gateway %v, conserva la otra %v", strings.Contains(out, "gateway"), strings.Contains(out, "concilia pagos"))
	}

	// and it is undone
	if code := put(`{"kind":"name","target":"c:invoices-core","remove":true}`); code != 200 {
		t.Fatalf("quitar nombre: %d", code)
	}
	if code := put(`{"kind":"rel","target":"c:billing-service","to":"c:invoices-core","remove":true}`); code != 200 {
		t.Fatalf("quitar relación: %d", code)
	}
	if out := get(); strings.Contains(out, "Facturación") || strings.Contains(out, "concilia") {
		t.Errorf("las correcciones siguen después de quitarlas")
	}
}

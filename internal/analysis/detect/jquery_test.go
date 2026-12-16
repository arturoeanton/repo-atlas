package detect

import "testing"

// jQuery calls run in the browser: they reach the server, they are not its routes.
func TestJQueryIsClientNotRoute(t *testing.T) {
	r := runSrc(t, map[string]string{
		"static/js/app_product.js": `$(function () {
    $.get("/api/catalog", (data) => { render(data) })
    $.post("/api/product", out, (data) => {
        print_products()
    })
    jQuery.getJSON("/api/template", function (t) { use(t) })
})
`,
		"server.js": `const app = require('express')()
app.get('/api/catalog', (req, res) => res.json([]))
`,
	})
	if len(r.Entries) != 1 || r.Entries[0].Route != "/api/catalog" || r.Entries[0].Evidence.Path != "server.js" {
		t.Fatalf("entries = %+v", r.Entries)
	}
	got := map[string]bool{}
	for _, o := range r.Outbounds {
		if o.Kind == "http" {
			got[o.Method+" "+o.Route] = true
		}
	}
	for _, w := range []string{"GET /api/catalog", "POST /api/product", "GET /api/template"} {
		if !got[w] {
			t.Errorf("missing outbound %s in %v", w, got)
		}
	}
}

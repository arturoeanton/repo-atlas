package summary

import (
	"strings"
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/datamodel"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/graph"
)

func ev(p string, line int) model.Evidence { return model.Evidence{Repo: "shop", Path: p, Line: line} }

// shop is a small Flask service without README: routes in app.py, SQLAlchemy
// models, a SQLite URI, a minified vendored library and tests.
func shop() Input {
	src := map[string][]byte{
		"app.py":                  []byte("from flask import Flask\napp = Flask(__name__)\n\n@app.route('/api/orders')\ndef orders():\n    return []\n\nif __name__ == '__main__':\n    app.run(debug=True)\n"),
		"models.py":               []byte("class Order(db.Model):\n    __tablename__ = 'orders'\n\nclass Customer(db.Model):\n    pass\n"),
		"config.py":               []byte("SQLALCHEMY_DATABASE_URI = \"sqlite:///shop.db\"\n"),
		"requirements.txt":        []byte("Flask==2.0\nclick==8.0\nFlask-SQLAlchemy==3.0\n"),
		"static/js/jquery.min.js": []byte(strings.Repeat("x", 5000)),
		"tests/test_app.py":       []byte("def test_orders():\n    pass\n"),
		"LICENSE":                 []byte("MIT License\n\nCopyright (c) 2026\n"),
		"Dockerfile":              []byte("FROM python:3.12\nEXPOSE 5000\nCMD [\"python\", \"app.py\"]\n"),
	}
	r := model.RepoResult{
		Repo:      model.RepoRef{Name: "shop", FullName: "acme/shop"},
		CommitSHA: "abc",
		Type:      model.RepoType{Kind: model.KindService, Reason: "expone rutas"},
		Inventory: model.Inventory{Manifests: []string{"requirements.txt"}, Dockerfiles: []string{"Dockerfile"}, Frameworks: []string{"Flask"}},
		Files: []model.FileInfo{
			{Path: "app.py", Lang: "Python", Lines: 8}, {Path: "models.py", Lang: "Python", Lines: 5}, {Path: "config.py", Lang: "Python", Lines: 1},
			{Path: "static/js/jquery.min.js", Lang: "JavaScript", Lines: 900}, {Path: "tests/test_app.py", Lang: "Python", Lines: 2, Test: true},
		},
		Config: model.Config{Dependencies: []model.Dependency{
			{Name: "Flask", Manifest: "requirements.txt", Evidence: ev("requirements.txt", 1)},
			{Name: "click", Manifest: "requirements.txt", Evidence: ev("requirements.txt", 2)},
			{Name: "Flask-SQLAlchemy", Manifest: "requirements.txt", Evidence: ev("requirements.txt", 3)},
		}},
		Facts: model.Facts{
			Imports: []model.Import{{Path: "app.py", Line: 1, Module: "flask"}},
			Classes: []model.Class{{Name: "Order", Path: "models.py", Line: 1}, {Name: "Customer", Path: "models.py", Line: 4}},
		},
		Entries: []model.Entry{
			{Kind: model.EntryHTTP, Method: "GET", Route: "/api/orders", Handler: "orders", Evidence: ev("app.py", 4)},
			{Kind: model.EntryHTTP, Method: "POST", Route: "/api/orders", Handler: "create", Evidence: ev("app.py", 4)},
			{Kind: model.EntryHTTP, Method: "GET", Route: "/api/orders/{id}", Handler: "order", Evidence: ev("app.py", 4)},
			{Kind: model.EntryHTTP, Method: "GET", Route: "/healthz", Handler: "health", Evidence: ev("app.py", 4)},
		},
	}
	tables := []datamodel.Table{{ID: "sqlite:orders", Name: "orders", DB: "infra:sqlite", DefinedIn: []string{"shop"}, Evidence: []model.Evidence{ev("models.py", 2)}}}
	return Input{Repo: r, Sources: src, Tables: tables, DBs: []datamodel.Database{{ID: "infra:sqlite", Kind: "sqlite", Repos: []string{"shop"}}}}
}

func TestBuildFlaskServiceWithoutReadme(t *testing.T) {
	c := Build(shop())
	if c.Kind != KindBackend || c.KindLabel != "Servicio backend" || c.KindEvidence == nil {
		t.Fatalf("kind = %s %q %v", c.Kind, c.KindLabel, c.KindEvidence)
	}
	if c.Readme != nil {
		t.Errorf("no README expected, got %+v", c.Readme)
	}
	if c.License == nil || c.License.Label != "MIT" {
		t.Errorf("license = %+v", c.License)
	}
	// Vendored/minified code is not the repo's own: LOC and languages ignore it.
	if c.Stats.LOC != 16 || c.Stats.Vendored != 1 || !c.Stats.HasTests || c.Stats.TestFiles != 1 {
		t.Errorf("stats = %+v", c.Stats)
	}
	if mainLang(c.Languages) != "Python" {
		t.Errorf("main language = %v", c.Languages)
	}
	// click is pinned in requirements.txt but never imported: not a CLI.
	var fw []string
	for _, f := range c.Frameworks {
		fw = append(fw, f.Label)
		if f.Evidence.Path == "" || f.Evidence.Line == 0 {
			t.Errorf("framework %s without evidence", f.Label)
		}
	}
	if got := strings.Join(fw, ","); got != "Flask,SQLAlchemy" {
		t.Errorf("frameworks = %s", got)
	}
	// Routes grouped by resource; health is ops and goes last.
	if c.Exposes.HTTP != 4 || len(c.Exposes.Resources) != 2 || c.Exposes.Resources[0].Name != "/orders" || c.Exposes.Resources[0].Count != 3 || !c.Exposes.Resources[1].Ops {
		t.Errorf("exposes = %+v", c.Exposes)
	}
	// SQLite from the data model (with the table evidence) and the URI.
	if len(c.DependsOn) != 1 || c.DependsOn[0].Name != "SQLite" || c.DependsOn[0].Evidence.Path != "models.py" {
		t.Errorf("depends = %+v", c.DependsOn)
	}
	var run []string
	for _, f := range c.Run {
		run = append(run, f.Category+":"+f.Evidence.Path)
	}
	if got := strings.Join(run, ","); got != "runtime:app.py,deploy:Dockerfile" {
		t.Errorf("run = %s", got)
	}
	if len(c.StartReading) < 2 || c.StartReading[0].Path != "app.py" || c.StartReading[1].Path != "models.py" {
		t.Errorf("start reading = %+v", c.StartReading)
	}
	if len(c.Vocabulary) == 0 || c.Vocabulary[0].Term != "orders" {
		t.Errorf("vocabulary = %+v", c.Vocabulary)
	}
}

func TestDeterministicTextIsCitedSpanish(t *testing.T) {
	c := Build(shop())
	h := c.Text.Headline
	if !strings.HasPrefix(h.Text, "shop es un servicio backend en Python (Flask) que expone 4 rutas HTTP sobre `/orders`") || !h.Verified {
		t.Errorf("headline = %q", h.Text)
	}
	all := append(append(append([]Sentence{h}, c.Text.WhatItDoes...), c.Text.HowItWorks...), c.Text.Capabilities...)
	for _, s := range all {
		if len(s.Citations) == 0 || !s.Verified {
			t.Errorf("sentence without citation: %q", s.Text)
		}
		for _, x := range s.Citations {
			if _, ok := shop().Sources[x.Path]; !ok {
				t.Errorf("citation to a missing file: %+v in %q", x, s.Text)
			}
		}
	}
	if len(c.Text.WhatItDoes) < 2 || len(c.Text.WhatItDoes) > 4 {
		t.Errorf("what_it_does = %d sentences", len(c.Text.WhatItDoes))
	}
	if c.Text.Tech != "Python · Flask · SQLAlchemy · SQLite" {
		t.Errorf("tech = %q", c.Text.Tech)
	}
	words := 0
	for _, s := range all {
		words += len(strings.Fields(CiteRe.ReplaceAllString(s.Text, "")))
	}
	if words > 220 {
		t.Errorf("deterministic summary has %d words (more than half a page)", words)
	}
}

func TestReadmeParagraphSkipsBadgesAndCode(t *testing.T) {
	in := shop()
	in.Sources["README.md"] = []byte("# Shop\n\n[![CI](https://x/badge.svg)](https://x)\n<p align=\"center\"><img src=\"logo.png\"></p>\n\n```sh\nmake run\n```\n\nShop is a **small** [Flask](https://flask.palletsprojects.com) service that sells things online.\nIt keeps orders in SQLite.\n\n## Install\n")
	c := Build(in)
	if c.Readme == nil || c.Readme.Title != "Shop" || !c.Readme.Useful {
		t.Fatalf("readme = %+v", c.Readme)
	}
	if c.Readme.Paragraph != "Shop is a small Flask service that sells things online. It keeps orders in SQLite." || c.Readme.Evidence.Line != 10 {
		t.Errorf("paragraph = %q @ %d", c.Readme.Paragraph, c.Readme.Evidence.Line)
	}
	if !strings.Contains(c.Text.WhatItDoes[0].Text, "«Shop is a small Flask service that sells things online» [shop/README.md:10]") {
		t.Errorf("README sentence = %q", c.Text.WhatItDoes[0].Text)
	}
	ex := ReadmeExcerpt(string(in.Sources["README.md"]), 3)
	if ex != "1| # Shop\n10| Shop is a **small** [Flask](https://flask.palletsprojects.com) service that sells things online.\n11| It keeps orders in SQLite." {
		t.Errorf("excerpt = %q", ex)
	}
}

func TestKinds(t *testing.T) {
	worker := shop()
	worker.Repo.Entries = []model.Entry{{Kind: model.EntryConsumer, Topic: "orders.created", Broker: "kafka", Evidence: ev("app.py", 2)}}
	if c := Build(worker); c.Kind != KindWorker || !hasDep(c, "broker", "Kafka") {
		t.Errorf("worker: %s %+v", c.Kind, c.DependsOn)
	}
	cli := shop()
	cli.Repo.Entries = nil
	cli.Sources["cli.py"] = []byte("import click\n\n@click.command(name=\"import\")\ndef run():\n    pass\n")
	cli.Repo.Files = append(cli.Repo.Files, model.FileInfo{Path: "cli.py", Lang: "Python", Lines: 4})
	if c := Build(cli); c.Kind != KindCLI || len(c.Exposes.Commands) != 1 || c.Exposes.Commands[0].Label != "import" {
		t.Errorf("cli: %s %+v", c.Kind, c.Exposes.Commands)
	}
	infra := Input{Repo: model.RepoResult{Repo: model.RepoRef{Name: "deploy"}, Inventory: model.Inventory{Helm: []string{"charts/app/Chart.yaml"}}},
		Sources: map[string][]byte{"charts/app/Chart.yaml": []byte("apiVersion: v2\nname: app\n")}}
	if c := Build(infra); c.Kind != KindInfra || len(c.Run) != 1 || c.Run[0].Label != "Chart de Helm `app`" || c.Run[0].Evidence.Line != 2 {
		t.Errorf("infra: %s %+v", c.Kind, c.Run)
	}
}

func TestDependsOnOtherReposAndExternalAPIs(t *testing.T) {
	in := shop()
	in.Topology = graph.Topology{
		Nodes: []graph.Node{{ID: "repo:shop", Kind: "repo", Label: "shop"}, {ID: "repo:billing", Kind: "repo", Label: "billing"}},
		Edges: []graph.Edge{{From: "repo:shop", To: "repo:billing", Evidence: []model.Evidence{ev("app.py", 5)}}},
		Unmatched: []model.Outbound{
			{Repo: "shop", Kind: model.OutHTTP, Host: "api.stripe.com", Evidence: ev("app.py", 6)},
			{Repo: "shop", Kind: model.OutHTTP, Host: "${BASE}", Evidence: ev("app.py", 7)},
		},
	}
	c := Build(in)
	if !hasDep(c, "repo", "billing") || !hasDep(c, "external", "api.stripe.com") || len(c.DependsOn) != 3 {
		t.Errorf("depends = %+v", c.DependsOn)
	}
}

func hasDep(c Card, kind, name string) bool {
	for _, d := range c.DependsOn {
		if d.Kind == kind && d.Name == name {
			return true
		}
	}
	return false
}

func TestResourceOf(t *testing.T) {
	for in, want := range map[string]string{
		"/api/v1/invoices/{id}":      "invoices",
		"/scim/v2/Users":             "Users",
		"/tenants/{}/scim/v2/Groups": "tenants",
		"/scim/v2/.search":           "/",
		"/":                          "/",
		"/v2/:tenant/orders":         "orders",
		"/healthz":                   "healthz",
	} {
		if got := resourceOf(in); got != want {
			t.Errorf("resourceOf(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestVendored(t *testing.T) {
	for p, want := range map[string]bool{
		"static/js/jquery.min.js": true, "static/libs/spectrum/spectrum.js": true, "api/user.pb.go": true,
		"static/js/app.js": false, "internal/lib/user.go": false, "web/bootstrap-treeview.js": true,
	} {
		if got := Vendored(p, nil); got != want {
			t.Errorf("Vendored(%q) = %v", p, got)
		}
	}
}

func TestMarkdown(t *testing.T) {
	c := Build(shop())
	md := Markdown(c, nil, "Resumen determinista (sin IA)")
	for _, want := range []string{"## shop · Servicio backend", "**Cómo funciona**", "**Tecnología:** Python · Flask", "1. `app.py` — Punto de entrada", "tests: sí · Resumen determinista (sin IA)"} {
		if !strings.Contains(md, want) {
			t.Errorf("markdown lacks %q:\n%s", want, md)
		}
	}
	u := c.Text
	u.Headline = Sentence{Text: "shop vende cosas."}
	if md := Markdown(c, &u, ""); !strings.Contains(md, "**shop vende cosas. _(no verificado)_**") {
		t.Errorf("unverified headline not flagged:\n%s", md)
	}
}

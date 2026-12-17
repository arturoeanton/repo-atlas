package report

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/arturoeanton/repo-atlas/internal/analysis/datamodel"
	"github.com/arturoeanton/repo-atlas/internal/analysis/flows"
	"github.com/arturoeanton/repo-atlas/internal/analysis/importance"
	"github.com/arturoeanton/repo-atlas/internal/analysis/inspect"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/people"
	"github.com/arturoeanton/repo-atlas/internal/graph"
	"github.com/arturoeanton/repo-atlas/internal/metrics"
)

const secretValue = "AKIA2DEMOFAKE7Q4X9ZB"

type fakeDiagrams struct{}

func (fakeDiagrams) Topology(graph.Topology) Diagram {
	return Diagram{SVG: `<svg xmlns="http://www.w3.org/2000/svg"><text>topo</text></svg>`, Mermaid: "flowchart LR\n    a --> b"}
}
func (fakeDiagrams) Sequence(f flows.Flow) Diagram {
	return Diagram{SVG: `<svg xmlns="http://www.w3.org/2000/svg"><text>seq</text></svg>`, Mermaid: "sequenceDiagram\n    a->>b: 1. " + f.Trigger}
}
func (fakeDiagrams) States(model.StateMachine) Diagram {
	return Diagram{SVG: `<svg xmlns="http://www.w3.org/2000/svg"></svg>`, Mermaid: "stateDiagram-v2\n    [*] --> DRAFT"}
}
func (fakeDiagrams) ER(datamodel.DataModel) Diagram {
	return Diagram{SVG: `<svg xmlns="http://www.w3.org/2000/svg"></svg>`, Mermaid: "erDiagram\n    invoices"}
}

var at = time.Date(2026, 12, 16, 10, 30, 0, 0, time.UTC)

func ev(repo, path string, line int) model.Evidence {
	return model.Evidence{Repo: repo, Path: path, Line: line}
}

func fullInput() Input {
	score := 72
	qscore := 90
	bus := 1
	avg := 4.2
	share := 60
	repo := model.RepoResult{
		Repo:      model.RepoRef{Name: "api", FullName: "acme/api"},
		CommitSHA: "content-0123456789abcdef",
		Type:      model.RepoType{Kind: model.KindService},
		Inventory: model.Inventory{Languages: []model.LangStat{{Name: "Go", Lines: 900, Pct: 90}, {Name: "SQL", Lines: 100, Pct: 10}}, TotalLines: 1000,
			CodeOwners: []model.OwnerRule{{Pattern: "*", Owners: []string{"@acme/core"}}}},
		Entries: []model.Entry{
			{Kind: model.EntryHTTP, Method: "POST", Route: "/v1/invoices", Handler: "CreateInvoice", Evidence: ev("api", "internal/http/routes.go", 12)},
			{Kind: model.EntryConsumer, Broker: "kafka", Topic: "invoice.paid", Handler: "OnPaid", Evidence: ev("api", "internal/events/consumer.go", 30)},
		},
		Files: []model.FileInfo{{Path: "main.go"}, {Path: "main_test.go", Test: true}},
		StateMachines: []model.StateMachine{{ID: "sm:api:InvoiceStatus", Name: "InvoiceStatus", Entity: "Invoice", Repo: "api", Evidence: ev("api", "internal/invoice.go", 5),
			States:      []model.State{{Name: "DRAFT", Initial: true, Tested: true}, {Name: "PAID", Final: true}},
			Transitions: []model.Transition{{From: "DRAFT", To: "PAID", Trigger: "Pay", Dominant: true, Confidence: "alta", Evidence: ev("api", "internal/invoice.go", 40)}},
			Alerts:      []model.Finding{{Title: "Transición fuera del archivo dominante", Severity: "medio", Evidence: ev("api", "internal/admin.go", 9)}}}},
	}
	f := flows.Flow{ID: "f1", Name: "Emitir factura", Trigger: "POST /v1/invoices", Kind: "http", Repos: []string{"api"}, Critical: true, Confidence: "alta",
		Participants: []flows.Participant{{ID: "client", Label: "Cliente"}, {ID: "repo:api", Label: "api"}},
		Steps:        []flows.Step{{N: 1, From: "client", To: "repo:api", Label: "POST /v1/invoices", Kind: flows.StepCall, Confidence: "alta", Evidence: ev("api", "internal/http/routes.go", 12)}}}
	return Input{
		Workspace: "acme", Name: "Acme", GeneratedAt: at, AnalyzedAt: at, Version: "test-1",
		Repos: []model.RepoResult{repo},
		Topology: graph.Topology{
			Nodes: []graph.Node{{ID: "repo:api", Kind: "repo", Label: "api", Repo: "api"}, {ID: "infra:postgres", Kind: "infra", Label: "PostgreSQL"}},
			Edges: []graph.Edge{{From: "repo:api", To: "infra:postgres", Kind: graph.EdgeSync, Protocol: "sql", Label: "invoices", Confidence: "alta", Evidence: []model.Evidence{ev("api", "internal/db/q.go", 42)}}},
		},
		Flows:    []flows.Flow{f},
		UseCases: []flows.UseCase{{ID: "uc1", Name: "Emitir factura", Trigger: "POST /v1/invoices", Repo: "api", FlowID: "f1", Evidence: ev("api", "internal/http/routes.go", 12)}},
		Theory:   importance.Theory{CriticalChain: []flows.Participant{{Label: "Cliente"}, {Label: "api"}}, CriticalShare: &share},
		Code: metrics.CodeHealth{Repos: []metrics.RepoHealth{{Repo: "api", Lang: "Go", LOC: 1000, AvgComplexity: &avg, BusFactor: &bus, Health: 81}},
			Hotspots: []metrics.Hotspot{{Repo: "api", Path: "internal/db/q.go", File: "q.go", Changes: 12, Complexity: 20, Score: 9.5}}},
		DataModel: datamodel.DataModel{
			Databases: []datamodel.Database{{ID: "infra:postgres", Kind: "postgres", Label: "PostgreSQL", Repos: []string{"api"}, Tables: 1}},
			Tables: []datamodel.Table{{ID: "postgres:invoices", Name: "invoices", DB: "infra:postgres", Sources: []string{"ddl"}, DefinedIn: []string{"api"},
				Columns:  []datamodel.Column{{Name: "id", Type: "uuid", PK: true}, {Name: "payer_email", Type: "text", Sensitive: "pii", AI: true}},
				Evidence: []model.Evidence{ev("api", "db/001.sql", 1)}}},
			Queries:   []datamodel.Query{{Repo: "api", TableIDs: []string{"postgres:invoices"}, Op: "SELECT", SQL: "SELECT * FROM invoices WHERE token = '" + secretValue + "'", Evidence: ev("api", "internal/db/q.go", 42)}},
			Sensitive: []datamodel.Sensitive{{Rule: "pii-column", Severity: "medio", Title: "Email del pagador", TableID: "postgres:invoices", Column: "payer_email", Evidence: ev("api", "db/001.sql", 4)}},
			AI:        &datamodel.AISummary{Provider: "agy", Pct: 20, Columns: 1},
		},
		Security: inspect.Inspection{Kind: inspect.KindSecurity, AnalyzedRepos: []string{"api"},
			Summary:    inspect.Summary{Total: 2, Alto: 2, Score: &score, ByCategory: []inspect.CategoryCount{{ID: "secrets", Label: "Secretos", Count: 1}}},
			Categories: []inspect.Category{{ID: "secrets", Label: "Secretos"}, {ID: "injection", Label: "Inyección"}},
			Findings: []inspect.Finding{
				{ID: "s1", Rule: "hardcoded-secret", Category: "secrets", Severity: "alto", Confidence: "alta", Title: "Clave de AWS en el código", Repo: "api",
					Evidence: model.Evidence{Repo: "api", Path: "config/app.json", Line: 3, Snippet: `"key": "` + secretValue + `"`}},
				{ID: "s2", Rule: "sql-injection", Category: "injection", Severity: "alto", Confidence: "media", Title: "SQL concatenado", Repo: "api", CWE: "CWE-89",
					Description: "La entrada llega a la consulta.", FixHint: "Usar parámetros.",
					Evidence: model.Evidence{Repo: "api", Path: "internal/db/q.go", Line: 42, Snippet: `aws_key := "` + secretValue + `"; q := "SELECT " + name`}},
			},
			AttackSurface: inspect.AttackSurface{
				PublicEntries:   []inspect.PublicEntry{{Repo: "api", Trigger: "POST /v1/invoices", Auth: "jwt", Evidence: ev("api", "internal/http/routes.go", 12)}},
				Unauthenticated: []inspect.SurfaceItem{{Repo: "api", Trigger: "POST /admin/reindex", Evidence: ev("api", "internal/http/admin.go", 7)}},
				Secrets:         []inspect.SecretRef{{Repo: "api", Kind: "aws-key", Evidence: model.Evidence{Repo: "api", Path: "config/app.json", Line: 3, Snippet: secretValue}}},
			}},
		Quality:      inspect.Inspection{Kind: inspect.KindQuality, AnalyzedRepos: []string{"api"}, Summary: inspect.Summary{Score: &qscore}},
		RuleSentence: "acme reúne 1 repositorio.",
		AISentence:   "Acme factura y cobra.", AIProvider: "agy",
		FlowNames: map[string]string{"f1": "Emisión de factura"},
		Diagrams:  fakeDiagrams{},
		People: people.Workspace{Repos: []people.Repo{{Repo: "api", Available: true, Window: people.Window{Commits: 40, Limit: 500, Since: "2026-01-05"},
			Contributors: []people.Person{{ID: "p1", Name: "Ana Pérez"}},
			Areas:        []people.Area{{Path: "internal", Experts: []people.Expert{{ID: "p1", Share: 1}}}}}}},
	}
}

func TestBuildEmptyWorkspace(t *testing.T) {
	r := Build(context.Background(), Input{Workspace: "vacio", GeneratedAt: at})
	if len(r.Sections) != 13 {
		t.Fatalf("secciones: %d, quiero 13", len(r.Sections))
	}
	for _, s := range r.Sections {
		if s.ID == "apendice" {
			if s.Empty != "" {
				t.Fatal("el apéndice siempre tiene contenido")
			}
			continue
		}
		if s.Empty == "" || len(s.Blocks) != 0 {
			t.Fatalf("%s: sin datos debería quedar vacía con una línea, tiene %d bloques", s.ID, len(s.Blocks))
		}
		if !strings.Contains(strings.ToLower(s.Empty), NoData) {
			t.Fatalf("%s: falta «sin datos suficientes»: %q", s.ID, s.Empty)
		}
	}
	md := Markdown(r)
	if !strings.Contains(md, "## 2. Topología") || !strings.Contains(md, "**Analizado:** —") {
		t.Fatalf("markdown vacío mal formado:\n%s", md)
	}
}

func TestBuildFullWorkspace(t *testing.T) {
	r := Build(context.Background(), fullInput())
	for _, s := range r.Sections {
		if s.Empty != "" && s.ID != "monorepo" {
			t.Fatalf("%s vacía con datos: %s", s.ID, s.Empty)
		}
	}
	md := Markdown(r)
	for _, want := range []string{
		"# Informe de análisis · Acme",
		"## 1. Resumen ejecutivo", "## 5. Máquinas de estado", "## 8. Seguridad", "## 13. Apéndice",
		"(#8-seguridad)",
		"```mermaid\nflowchart LR", "```mermaid\nsequenceDiagram", "stateDiagram-v2", "erDiagram",
		"`api/internal/http/routes.go:12`", "`api/internal/db/q.go:42`",
		"Emisión de factura · _crítico IA_",
		"`payer_email` · _IA_",
		"**IA · agy:** Acme factura y cobra.",
		"`aws-key`", "`api/config/app.json:3`",
		"| `POST` | `/v1/invoices` |",
		"ningún repositorio del workspace es un monorepo",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("el markdown no contiene %q", want)
		}
	}
	if !strings.Contains(md, "`0123456` · _sin git_") || strings.Contains(md, "content-") {
		t.Error("el commit corto debe quitar el prefijo content- y marcar «sin git»")
	}
	page := HTML(r)
	for _, want := range []string{`id="seguridad"`, `<svg`, `href="#datos"`, "@page", `class="cover"`, `Content-Security-Policy`, `Hallazgos por severidad`, `Lenguajes por repositorio`, `Hotspots`} {
		if !strings.Contains(page, want) {
			t.Errorf("el HTML no contiene %q", want)
		}
	}
	for name, out := range map[string]string{"markdown": md, "html": page} {
		if strings.Contains(out, secretValue) {
			t.Errorf("%s filtra el valor de un secreto", name)
		}
		if strings.Contains(out, "http://") && name == "markdown" {
			t.Errorf("%s contiene una URL externa", name)
		}
	}
	// The SQL text never goes into the report (it can embed literals).
	if strings.Contains(md, "WHERE token") {
		t.Error("el texto SQL de las consultas no debe incluirse")
	}
}

func TestDeterministic(t *testing.T) {
	a := HTML(Build(context.Background(), fullInput()))
	b := HTML(Build(context.Background(), fullInput()))
	if a != b {
		t.Fatal("el HTML no es determinista")
	}
}

func TestMissingValuesAreDashes(t *testing.T) {
	in := fullInput()
	in.Code.Repos[0].AvgComplexity = nil
	in.Code.Repos[0].Coverage = nil
	md := Markdown(Build(context.Background(), in))
	if !strings.Contains(md, "| api | Go | 1000 | — | — | — | 1 |") {
		t.Fatalf("las métricas faltantes deben ser «—»:\n%s", section(md, "## 10. Métricas"))
	}
	// Without git history, churn/commits/authors are dashes.
	if !strings.Contains(md, "| api | 2 | 1 | 50 % | — | — | — | @acme/core |") {
		t.Fatalf("tests/churn/dueños:\n%s", section(md, "## 10. Métricas"))
	}
}

func TestInspectionWithoutData(t *testing.T) {
	in := fullInput()
	in.Quality = inspect.Inspection{}
	r := Build(context.Background(), in)
	for _, s := range r.Sections {
		if s.ID == "calidad" && !strings.Contains(s.Empty, "Sin datos suficientes") {
			t.Fatalf("calidad sin inspección: %q", s.Empty)
		}
	}
}

func TestShortSHAAndCite(t *testing.T) {
	if s, git := ShortSHA("content-abcdef0123"); s != "abcdef0" || git {
		t.Fatalf("ShortSHA content: %s %v", s, git)
	}
	if s, git := ShortSHA("9f8e7d6c5b4a"); s != "9f8e7d6" || !git {
		t.Fatalf("ShortSHA git: %s %v", s, git)
	}
	if c := Cite(model.Evidence{}); c != Dash {
		t.Fatalf("cita vacía: %q", c)
	}
	if c := Cite(ev("r", "a/b.go", 3)); c != "r/a/b.go:3" {
		t.Fatalf("cita: %q", c)
	}
}

func TestSanitizeSVG(t *testing.T) {
	for _, bad := range []string{`<svg><script>alert(1)</script></svg>`, `<div>x</div>`, `<svg><image href="http://x/y.png"/></svg>`, `<svg><foreignObject/></svg>`} {
		if sanitizeSVG(bad) != "" {
			t.Errorf("SVG aceptado: %s", bad)
		}
	}
	if sanitizeSVG(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`) == "" {
		t.Error("SVG válido rechazado")
	}
}

func TestMarkdownEscapesTables(t *testing.T) {
	var b strings.Builder
	mdTable(&b, &Table{Head: []string{"A"}, Rows: [][]Cell{{{Text: "x|y\nz <b>"}}}})
	if !strings.Contains(b.String(), `x\|y z &lt;b&gt;`) {
		t.Fatalf("celda sin escapar: %s", b.String())
	}
	if a := ghAnchor("8. Seguridad"); a != "8-seguridad" {
		t.Fatalf("ancla: %s", a)
	}
	if a := ghAnchor("12. Apéndice: método y límites"); a != "12-apéndice-método-y-límites" {
		t.Fatalf("ancla: %s", a)
	}
}

func section(md, head string) string {
	i := strings.Index(md, head)
	if i < 0 {
		return ""
	}
	return md[i:min(len(md), i+2500)]
}

// The topology chapter says what each repo deploys, where the data is and
// what the code shows about data shared between programs.
func TestProgramsStoresAndSharedData(t *testing.T) {
	in := fullInput()
	ev := func(repo, p string) model.Evidence { return model.Evidence{Repo: repo, Path: p, Line: 7} }
	in.Repos = append(in.Repos, model.RepoResult{Repo: model.RepoRef{Name: "shop"}, Units: []model.Deployable{
		{Name: "Orders.API", Dir: "src/Orders", Kind: model.UnitService, Runs: "proyecto web de .NET", Entries: map[string]int{model.EntryHTTP: 3, model.EntryConsumer: 1}, Uses: []string{"postgres", "rabbitmq"}, Evidence: ev("", "src/Orders/Orders.csproj")},
		{Name: "WebApp", Dir: "src/Web", Kind: model.UnitService, UI: true, Runs: "proyecto web de .NET", Entries: map[string]int{model.EntryHTTP: 1}, Evidence: ev("", "src/Web/Web.csproj")},
	}})
	in.Topology.Stores = []graph.Store{{ID: "infra:postgres/orders", Kind: "postgres", Label: "orders", Shared: true, Users: []graph.StoreUser{
		{Repo: "shop", Access: "lee y escribe", Writes: []string{"Orders"}, Reads: []string{"Orders", "Buyers"}, Evidence: ev("shop", "src/Orders/Repo.cs")},
		{Repo: "billing", Access: "lee", Reads: []string{"Orders"}, Evidence: ev("billing", "app/db.py")},
	}}}
	in.Topology.DataFindings = []model.Finding{{ID: "f1", Repo: "billing", Rule: graph.RuleSharedTable, Severity: model.SevMedium,
		Title: "Tabla compartida Orders: la escribe shop y la lee billing", Evidence: ev("billing", "app/db.py")}}
	md := Markdown(Build(context.Background(), in))
	for _, want := range []string{
		"Programas que se despliegan", "Orders.API", "3 HTTP, 1 Consumidor", "servicio con interfaz", "shop/src/Orders/Orders.csproj:7",
		"Dónde están los datos", "orders (compartido)", "Orders, Buyers", "billing/app/db.py:7",
		"Datos compartidos", "Tabla compartida Orders: la escribe shop y la lee billing",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("the report lacks %q", want)
		}
	}
	// One program per repo and no stores: nothing to add.
	plain := Markdown(Build(context.Background(), fullInput()))
	if strings.Contains(plain, "Programas que se despliegan") || strings.Contains(plain, "Datos compartidos") {
		t.Error("empty sections were written")
	}
}

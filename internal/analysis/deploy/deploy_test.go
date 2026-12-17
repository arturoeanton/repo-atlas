package deploy

import (
	"fmt"
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

func describe(us []model.Deployable) []string {
	var out []string
	for _, u := range us {
		out = append(out, fmt.Sprintf("%s|%s|%s|%v|%v", u.Name, u.Dir, u.Kind, u.Entries, u.Uses))
	}
	return out
}

func check(t *testing.T, got []model.Deployable, want ...string) {
	t.Helper()
	g := describe(got)
	if len(g) != len(want) {
		t.Fatalf("got %d units:\n%v", len(g), g)
	}
	for i := range want {
		if g[i] != want[i] {
			t.Errorf("unit %d:\n got %s\nwant %s", i, g[i], want[i])
		}
	}
}

func ev(p string) model.Evidence { return model.Evidence{Path: p, Line: 1} }

// An API project, a worker project that references a shared library, a test
// project and a web app with its own Dockerfile.
func TestDotnetProjectsAndWebApp(t *testing.T) {
	files := map[string]string{
		"Api/Api.csproj":       `<Project Sdk="Microsoft.NET.Sdk.Web"></Project>`,
		"Worker/Worker.csproj": `<Project Sdk="Microsoft.NET.Sdk.Web"><ItemGroup><ProjectReference Include="..\Shared\Shared.csproj" /></ItemGroup></Project>`,
		"Shared/Shared.csproj": `<Project Sdk="Microsoft.NET.Sdk"></Project>`,
		"Tests/Tests.csproj":   `<Project Sdk="Microsoft.NET.Sdk"><PropertyGroup><OutputType>Exe</OutputType></PropertyGroup><ItemGroup><PackageReference Include="xunit" /></ItemGroup></Project>`,
		"App/package.json":     `{"dependencies":{"react":"^19.0.0"}}`,
	}
	got := Units(Input{
		Repo: "catalog",
		Inv: model.Inventory{Manifests: []string{"Api/Api.csproj", "Worker/Worker.csproj", "Shared/Shared.csproj", "Tests/Tests.csproj", "App/package.json"},
			Dockerfiles: []string{"App/Dockerfile", "Api/Dockerfile"}},
		Entries: []model.Entry{
			{Kind: model.EntryHTTP, Evidence: ev("Api/Controllers/A.cs")}, {Kind: model.EntryHTTP, Evidence: ev("Api/Controllers/B.cs")},
			{Kind: model.EntryHTTP, Evidence: ev("Worker/Health.cs")}, {Kind: model.EntryJob, Evidence: ev("Worker/Jobs/J.cs")},
			{Kind: model.EntryJob, Evidence: ev("Shared/Jobs/K.cs")},
		},
		Outbounds: []model.Outbound{
			{Kind: model.OutDB, DB: "postgres", Evidence: ev("Api/Data/Repo.cs")},
			{Kind: model.OutHTTP, System: "temporal", Evidence: ev("Worker/Run.cs")},
			{Kind: model.OutProduce, Broker: "servicebus", Evidence: ev("Shared/Bus.cs")},
		},
		Read: func(p string) []byte { return []byte(files[p]) },
	})
	check(t, got,
		"Api|Api|service|map[http:2]|[postgres]",
		"App|App|web|map[]|[]",
		"Worker|Worker|worker|map[http:1 job:2]|[servicebus temporal]",
	)
}

// Two Go programs: what each is made of is what its main imports.
func TestGoMains(t *testing.T) {
	files := map[string]string{
		"go.mod":             "module example.com/shop\n",
		"cmd/api/main.go":    "package main\nfunc main() {}\n",
		"cmd/worker/main.go": "package main\nfunc main() {}\n",
		"examples/x/main.go": "package main\nfunc main() {}\n",
		"internal/lib/x.go":  "package lib\nfunc main() {}\n",
	}
	fn := func(p string) model.Function { return model.Function{Name: "main", Path: p, Start: 2} }
	imp := func(p, m string) model.Import { return model.Import{Path: p, Module: m} }
	got := Units(Input{
		Repo: "shop",
		Facts: model.Facts{
			Functions: []model.Function{fn("cmd/api/main.go"), fn("cmd/worker/main.go"), fn("examples/x/main.go"), fn("internal/lib/x.go")},
			Imports: []model.Import{
				imp("cmd/api/main.go", "example.com/shop/internal/http"), imp("internal/http/h.go", "example.com/shop/internal/store"),
				imp("cmd/worker/main.go", "example.com/shop/internal/jobs"), imp("internal/jobs/j.go", "example.com/shop/internal/store"),
				imp("cmd/api/main.go", "github.com/gin-gonic/gin"),
			},
		},
		Entries:   []model.Entry{{Kind: model.EntryHTTP, Evidence: ev("internal/http/h.go")}, {Kind: model.EntryConsumer, Broker: "kafka", Evidence: ev("internal/jobs/j.go")}},
		Outbounds: []model.Outbound{{Kind: model.OutDB, DB: "postgres", Evidence: ev("internal/store/s.go")}},
		Read:      func(p string) []byte { return []byte(files[p]) },
	})
	check(t, got,
		"api|cmd/api|service|map[http:1]|[postgres]",
		"worker|cmd/worker|worker|map[consumer:1]|[kafka postgres]",
	)
}

// A build file that says it builds a program to run is a deployable, with
// no Dockerfile: Spring Boot, a start script, Django.
func TestProgramsDeclaredByTheirManifest(t *testing.T) {
	files := map[string]string{
		"ledger/pom.xml":           `<project><build><plugins><plugin><artifactId>spring-boot-maven-plugin</artifactId></plugin></plugins></build></project>`,
		"lib/pom.xml":              `<project><artifactId>shared-lib</artifactId></project>`,
		"api/package.json":         `{"scripts":{"start":"node dist/server.js"},"dependencies":{"express":"^5"}}`,
		"docs/package.json":        `{"scripts":{"start":"docusaurus start"}}`,
		"tools/package.json":       `{"scripts":{"build":"tsc"}}`,
		"admin/requirements.txt":   "django\n",
		"admin/manage.py":          "import django\n",
		"scripts/requirements.txt": "requests\n",
	}
	got := Units(Input{
		Repo: "bank",
		Inv: model.Inventory{Manifests: []string{"ledger/pom.xml", "lib/pom.xml", "api/package.json", "docs/package.json", "tools/package.json",
			"admin/requirements.txt", "scripts/requirements.txt"}},
		Entries: []model.Entry{
			{Kind: model.EntryHTTP, Evidence: ev("ledger/src/main/java/com/acme/samples/LedgerController.java")},
			{Kind: model.EntryHTTP, Evidence: ev("api/src/routes.ts")},
		},
		Read: func(p string) []byte { return []byte(files[p]) },
	})
	check(t, got,
		"admin|admin|app|map[]|[]",
		"api|api|service|map[http:1]|[]",
		"ledger|ledger|service|map[http:1]|[]",
	)
}

package monorepo

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// fixture builds an Input from in-memory files. Files ending in a known
// manifest name are listed as manifests; code files get a FileInfo.
func fixture(files map[string]string, imports ...model.Import) Input {
	in := Input{Repo: "r", Sources: map[string][]byte{}}
	var paths []string
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		in.Sources[p] = []byte(files[p])
		base := filepath.Base(p)
		ext := filepath.Ext(p)
		switch {
		case base == "package.json", base == "go.mod", base == "go.work", base == "pnpm-workspace.yaml", base == "pom.xml",
			base == "turbo.json", base == "nx.json", base == "lerna.json", strings.HasPrefix(base, "settings.gradle"),
			strings.HasPrefix(base, "build.gradle"), ext == ".sln", ext == ".csproj":
			in.Inv.Manifests = append(in.Inv.Manifests, p)
		}
		lang := map[string]string{".ts": "TypeScript", ".tsx": "TypeScript", ".go": "Go", ".java": "Java", ".kt": "Kotlin", ".cs": "C#"}[ext]
		if lang != "" {
			in.Files = append(in.Files, model.FileInfo{Path: p, Lang: lang, Lines: 1})
		}
	}
	in.Facts.Imports = imports
	return in
}

func imp(file, mod string) model.Import { return model.Import{Path: file, Line: 1, Module: mod} }

func ids(mr *model.Monorepo) []string {
	var out []string
	for _, p := range mr.Packages {
		out = append(out, p.ID+"="+p.Name)
	}
	return out
}

func edges(mr *model.Monorepo) []string {
	var out []string
	for _, e := range mr.Edges {
		s := e.From + "->" + e.To
		if e.Declared {
			s += " D"
		}
		if e.Imported {
			s += " I"
		}
		if e.Violation {
			s += " V"
		}
		out = append(out, s)
	}
	return out
}

func pkg(mr *model.Monorepo, id string) model.Package {
	for _, p := range mr.Packages {
		if p.ID == id {
			return p
		}
	}
	return model.Package{}
}

func eq(t *testing.T, what string, got, want []string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("%s:\n got  %q\n want %q", what, got, want)
	}
}

func mustRun(t *testing.T, in Input) *model.Monorepo {
	t.Helper()
	mr := Run(in)
	if mr == nil {
		t.Fatal("not detected as monorepo")
	}
	return mr
}

func TestGlobMatch(t *testing.T) {
	cases := []struct {
		g, p string
		ok   bool
	}{
		{"packages/*", "packages/a", true},
		{"packages/*", "packages/a/b", false},
		{"packages/**", "packages/a/b", true},
		{"packages/**/sdk", "packages/sdk", true},
		{"packages/**/sdk", "packages/x/y/sdk", true},
		{"packages/**/sdk", "packages/x/y/sdk2", false},
		{"**/lib-*", "a/b/lib-x", true},
		{"apps/[ab]*", "apps/admin", true},
	}
	for _, c := range cases {
		if got := globMatch(c.g, c.p); got != c.ok {
			t.Errorf("globMatch(%q, %q) = %v", c.g, c.p, got)
		}
	}
	w := &workspaceGlobs{}
	w.add("./packages/**", "!packages/legacy/**", "!**/fixtures")
	for p, want := range map[string]bool{"packages/a": true, "packages/x/y": true, "packages/legacy/old": false, "packages/a/fixtures": false, "apps/x": false} {
		if w.match(p) != want {
			t.Errorf("match(%q) != %v", p, want)
		}
	}
}

func TestJSWorkspaceGlobsExportsAndKinds(t *testing.T) {
	in := fixture(map[string]string{
		"package.json":                      `{"name":"root","workspaces":{"packages":["apps/*","packages/**","!packages/legacy/**"]}}`,
		"apps/web/package.json":             `{"name":"@x/web","dependencies":{"next":"14.1.0","@x/ui":"*","@x/core":"*"}}`,
		"apps/web/app/page.tsx":             ``,
		"packages/ui/package.json":          `{"name":"@x/ui","main":"dist/index.js","exports":{".":{"types":"./dist/index.d.ts","import":"./dist/index.js"},"./icons/*":"./dist/icons/*.js","./private/*":null}}`,
		"packages/ui/src/index.ts":          ``,
		"packages/nested/core/package.json": `{"name":"@x/core","module":"./src/main.ts"}`,
		"packages/nested/core/src/main.ts":  ``,
		"packages/nested/core/src/x.ts":     ``,
		"packages/legacy/old/package.json":  `{"name":"@x/old"}`,
	},
		imp("apps/web/app/page.tsx", "@x/ui"),
		imp("apps/web/app/page.tsx", "@x/ui/icons/arrow"),
		imp("apps/web/app/page.tsx", "@x/ui/private/secret"),
		imp("apps/web/app/page.tsx", "@x/core/src/main"),
		imp("apps/web/app/page.tsx", "@x/core/src/x"),
	)
	mr := mustRun(t, in)
	eq(t, "packages", ids(mr), []string{"apps/web=@x/web", "packages/nested/core=@x/core", "packages/ui=@x/ui"})
	eq(t, "edges", edges(mr), []string{"apps/web->packages/nested/core D I V", "apps/web->packages/ui D I V"})
	if len(mr.Violations) != 2 {
		t.Errorf("violations = %d, want 2 (private/* and core/src/x)", len(mr.Violations))
	}
	for _, v := range mr.Violations {
		if v.Evidence.Snippet != "@x/ui/private/secret" && v.Evidence.Snippet != "@x/core/src/x" {
			t.Errorf("unexpected violation %s", v.Evidence.Snippet)
		}
	}
	if p := pkg(mr, "packages/ui"); p.Entry != "packages/ui/src/index.ts" || p.Kind != "library" {
		t.Errorf("ui entry/kind = %q/%q", p.Entry, p.Kind)
	}
	if p := pkg(mr, "packages/nested/core"); p.Entry != "packages/nested/core/src/main.ts" {
		t.Errorf("core entry = %q", p.Entry)
	}
	if k := pkg(mr, "apps/web").Kind; k != "app" {
		t.Errorf("web kind = %q", k)
	}
}

func TestJSAliasesAndRelativeImports(t *testing.T) {
	in := fixture(map[string]string{
		"pnpm-workspace.yaml": "packages:\n  - 'apps/*'\n  - 'libs/*'\n",
		"tsconfig.base.json": `{
			// shared aliases
			"compilerOptions": {
				"baseUrl": ".",
				"paths": {
					"@org/shared": ["libs/shared/src/index.ts"], /* public API */
					"@org/shared/*": ["libs/shared/src/*"],
				},
			},
		}`,
		"apps/admin/package.json":       `{"name":"admin","scripts":{"start":"vite"}}`,
		"apps/admin/tsconfig.json":      `{"compilerOptions":{"baseUrl":".","paths":{"@/*":["./src/*"]}}}`,
		"apps/admin/src/main.ts":        ``,
		"apps/admin/src/util.ts":        ``,
		"apps/site/package.json":        `{"name":"site","scripts":{"start":"x"}}`,
		"apps/site/tsconfig.json":       `{"extends":"../../tsconfig.base.json"}`,
		"apps/site/src/a.ts":            ``,
		"libs/shared/package.json":      `{"name":"@org/shared-pkg"}`,
		"libs/shared/src/index.ts":      ``,
		"libs/shared/src/internal/x.ts": ``,
	},
		imp("apps/admin/src/main.ts", "@/util"),             // local alias: no edge
		imp("apps/admin/src/main.ts", "~/util"),             // local alias without tsconfig entry
		imp("apps/admin/src/main.ts", "../../site/src/a"),   // cross-package relative
		imp("apps/site/src/a.ts", "@org/shared"),            // tsconfig alias via extends
		imp("apps/site/src/a.ts", "@org/shared/internal/x"), // alias into internals
	)
	mr := mustRun(t, in)
	eq(t, "edges", edges(mr), []string{"apps/admin->apps/site I V", "apps/site->libs/shared I V"})
	if len(mr.Violations) != 2 {
		t.Fatalf("violations = %d", len(mr.Violations))
	}
}

func TestGoWork(t *testing.T) {
	in := fixture(map[string]string{
		"go.work":            "go 1.23\ntoolchain go1.23.2\n\nuse ./cmd/api // the API\nuse (\n\t./libs/common\n\t\"./libs/legacy\"\n)\nreplace example.com/old/legacy v1.0.0 => ./libs/legacy\n",
		"cmd/api/go.mod":     "module example.com/api\n\ngo 1.23\n\nrequire (\n\texample.com/common v0.0.0 // indirect\n\tgithub.com/x/y v1.2.3\n)\n",
		"cmd/api/main.go":    "package main\n",
		"libs/common/go.mod": "module example.com/common\n",
		"libs/common/c.go":   "package common\n",
		"libs/legacy/go.mod": "module example.com/legacy\n",
		"libs/legacy/l.go":   "package legacy\n",
	},
		imp("cmd/api/main.go", "example.com/common/internal/db"),
		imp("cmd/api/main.go", "example.com/old/legacy/util"),
		imp("cmd/api/main.go", "github.com/x/y"),
	)
	mr := mustRun(t, in)
	eq(t, "packages", ids(mr), []string{"cmd/api=example.com/api", "libs/common=example.com/common", "libs/legacy=example.com/legacy"})
	eq(t, "edges", edges(mr), []string{"cmd/api->libs/common D I V", "cmd/api->libs/legacy I"})
	if pkg(mr, "cmd/api").Kind != "app" || pkg(mr, "libs/common").Kind != "library" {
		t.Errorf("kinds: %q %q", pkg(mr, "cmd/api").Kind, pkg(mr, "libs/common").Kind)
	}
}

func TestMaven(t *testing.T) {
	in := fixture(map[string]string{
		"pom.xml": `<project xmlns="http://maven.apache.org/POM/4.0.0"><groupId>com.acme</groupId><artifactId>root</artifactId><packaging>pom</packaging>
			<modules><module>core</module><module>services</module></modules></project>`,
		"core/pom.xml": `<project><parent><groupId>com.acme</groupId><artifactId>root</artifactId></parent><artifactId>acme-core</artifactId>
			<dependencyManagement><dependencies><dependency><artifactId>billing</artifactId></dependency></dependencies></dependencyManagement>
			<dependencies><dependency><groupId>org.slf4j</groupId><artifactId>slf4j-api</artifactId></dependency></dependencies></project>`,
		"core/src/main/java/com/acme/core/Money.java": "package com.acme.core;\npublic class Money {}\n",
		"services/pom.xml": `<project><parent><artifactId>root</artifactId></parent><artifactId>services</artifactId><packaging>pom</packaging>
			<modules><module>billing/</module></modules></project>`,
		"services/billing/pom.xml": `<project><parent><artifactId>services</artifactId></parent><artifactId>billing</artifactId>
			<dependencies><dependency><groupId>com.acme</groupId><artifactId>acme-core</artifactId></dependency></dependencies>
			<build><plugins><plugin><artifactId>spring-boot-maven-plugin</artifactId></plugin></plugins></build></project>`,
		"services/billing/src/main/java/com/acme/billing/App.java": "package com.acme.billing;\n",
	},
		imp("services/billing/src/main/java/com/acme/billing/App.java", "com.acme.core.Money"),
		imp("services/billing/src/main/java/com/acme/billing/App.java", "com.acme.billing.Other"),
		imp("core/src/main/java/com/acme/core/Money.java", "org.slf4j.Logger"),
	)
	mr := mustRun(t, in)
	eq(t, "packages", ids(mr), []string{"core=acme-core", "services/billing=billing"})
	eq(t, "edges", edges(mr), []string{"services/billing->core D I"})
	if d := pkg(mr, "core").Declared; strings.Join(d, ",") != "slf4j-api" {
		t.Errorf("core declared = %v", d)
	}
	if pkg(mr, "services/billing").Kind != "app" || pkg(mr, "core").Kind != "library" {
		t.Errorf("kinds wrong")
	}
}

func TestSolutionAndProjectReferences(t *testing.T) {
	in := fixture(map[string]string{
		"src/Acme.sln": "Microsoft Visual Studio Solution File\n" +
			`Project("{FAE04EC0-301F-11D3-BF4B-00C04F79EFBC}") = "Acme.Api", "Api\Acme.Api.csproj", "{1}"` + "\nEndProject\n" +
			`Project("{FAE04EC0-301F-11D3-BF4B-00C04F79EFBC}") = "Acme.Domain", "Domain\Acme.Domain.csproj", "{2}"` + "\nEndProject\n" +
			`Project("{FAE04EC0-301F-11D3-BF4B-00C04F79EFBC}") = "Acme.Tests", "..\tests\Acme.Tests\Acme.Tests.csproj", "{3}"` + "\nEndProject\n",
		"src/Api/Acme.Api.csproj":            "\ufeff" + `<Project Sdk="Microsoft.NET.Sdk.Web"><ItemGroup><ProjectReference Include="..\Domain\Acme.Domain.csproj" /></ItemGroup></Project>`,
		"src/Api/Program.cs":                 "using Acme.Domain.Orders;\nusing System;\nnamespace Acme.Api;\n",
		"src/Domain/Acme.Domain.csproj":      `<Project Sdk="Microsoft.NET.Sdk"><PropertyGroup><RootNamespace>Acme.Domain</RootNamespace></PropertyGroup></Project>`,
		"src/Domain/Orders/Order.cs":         "namespace Acme.Domain.Orders\n{\n}\n",
		"tests/Acme.Tests/Acme.Tests.csproj": `<Project Sdk="Microsoft.NET.Sdk"><ItemGroup><PackageReference Include="Microsoft.NET.Test.Sdk" /><ProjectReference Include="..\..\src\Api\Acme.Api.csproj" /></ItemGroup></Project>`,
		"tests/Acme.Tests/T.cs":              "namespace Acme.Tests;\n",
	},
		imp("src/Api/Program.cs", "Acme.Domain.Orders"),
		imp("src/Api/Program.cs", "System"),
		imp("tests/Acme.Tests/T.cs", "Acme.Api.Controllers"), // root-namespace fallback
	)
	// The .sln sits in src/: the repotype check only looks at the root, so
	// add a root solution file that lists nothing to trigger detection.
	in.Sources["Acme.sln"] = []byte(`Project("{x}") = "A", "src\Api\Acme.Api.csproj", "{1}"` + "\n" + `Project("{x}") = "B", "src\Domain\Acme.Domain.csproj", "{2}"` + "\n")
	in.Inv.Manifests = append([]string{"Acme.sln"}, in.Inv.Manifests...)
	mr := mustRun(t, in)
	eq(t, "packages", ids(mr), []string{"src/Api=A", "src/Domain=B", "tests/Acme.Tests=Acme.Tests"})
	eq(t, "edges", edges(mr), []string{"src/Api->src/Domain D I", "tests/Acme.Tests->src/Api D I"})
	if pkg(mr, "src/Api").Kind != "app" || pkg(mr, "tests/Acme.Tests").Kind != "test" || pkg(mr, "src/Domain").Kind != "library" {
		t.Errorf("kinds: %+v", mr.Packages)
	}
	if pkg(mr, "tests/Acme.Tests").Manifest != "tests/Acme.Tests/Acme.Tests.csproj" {
		t.Errorf("sln path not joined to the solution dir")
	}
	if len(mr.Orphans) != 0 {
		t.Errorf("orphans = %v", mr.Orphans)
	}
}

func TestSlnxFromDisk(t *testing.T) {
	dir := t.TempDir()
	write := func(p, s string) {
		full := filepath.Join(dir, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("Acme.slnx", `<Solution><Folder Name="/src/"><Project Path="src/Worker/Worker.csproj" /><Project Path="src\Lib\Lib.csproj" /></Folder></Solution>`)
	in := fixture(map[string]string{
		"src/Worker/Worker.csproj": `<Project Sdk="Microsoft.NET.Sdk"><PropertyGroup><OutputType>Exe</OutputType></PropertyGroup><ItemGroup><ProjectReference Include="../Lib/Lib.csproj" /></ItemGroup></Project>`,
		"src/Lib/Lib.csproj":       `<Project Sdk="Microsoft.NET.Sdk"></Project>`,
	})
	in.Dir = dir
	mr := mustRun(t, in)
	eq(t, "tools", mr.Tools, []string{".slnx"})
	eq(t, "edges", edges(mr), []string{"src/Worker->src/Lib D"})
	if pkg(mr, "src/Worker").Kind != "app" {
		t.Errorf("Exe output must be an app")
	}
}

func TestGradle(t *testing.T) {
	in := fixture(map[string]string{
		"settings.gradle.kts": `rootProject.name = "acme"
// include(":ignored")
include(":app", ":core-model")
include(
    ":libs:util",
    ":libs:moved",
)
includeBuild("build-logic")
project(":libs:moved").projectDir = file("modules/moved")
`,
		"app/build.gradle.kts": `plugins { id("org.springframework.boot") }
dependencies {
    implementation(project(":libs:util"))
    implementation(projects.coreModel)
}`,
		"app/src/main/kotlin/com/acme/app/Main.kt":       "package com.acme.app\n",
		"core-model/build.gradle":                        "dependencies { api project(path: ':libs:moved') }\n",
		"core-model/src/main/java/com/acme/model/M.java": "package com.acme.model;\n",
		"libs/util/build.gradle":                         "",
		"libs/util/src/main/java/com/acme/util/U.java":   "package com.acme.util;\n",
		"modules/moved/build.gradle":                     "",
	},
		imp("app/src/main/kotlin/com/acme/app/Main.kt", "com.acme.model.M"),
		imp("core-model/src/main/java/com/acme/model/M.java", "com.acme.util.*"),
	)
	mr := mustRun(t, in)
	eq(t, "packages", ids(mr), []string{"app=:app", "core-model=:core-model", "libs/util=:libs:util", "modules/moved=:libs:moved"})
	eq(t, "edges", edges(mr), []string{"app->core-model D I", "app->libs/util D", "core-model->libs/util I", "core-model->modules/moved D"})
	if pkg(mr, "app").Kind != "app" {
		t.Errorf("spring boot plugin must make an app")
	}
}

func TestGradleIncludesGroovy(t *testing.T) {
	got := gradleIncludes("include ':a', ':b:c'\ninclude \"d\"\nincludeFlat 'x'\n/* include ':no' */")
	eq(t, "includes", got, []string{":a", ":b:c", "d"})
}

func TestNxProjectJSONFromDisk(t *testing.T) {
	dir := t.TempDir()
	for p, s := range map[string]string{
		"apps/shop/project.json": `{"name":"shop","projectType":"application","implicitDependencies":["data"]}`,
		"libs/data/project.json": `{"name":"data","projectType":"library","sourceRoot":"libs/data/src"}`,
	} {
		full := filepath.Join(dir, filepath.FromSlash(p))
		_ = os.MkdirAll(filepath.Dir(full), 0o755)
		if err := os.WriteFile(full, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	in := fixture(map[string]string{
		"nx.json":                `{}`,
		"apps/shop/src/main.ts":  ``,
		"libs/data/src/index.ts": ``,
	})
	in.Dir = dir
	mr := mustRun(t, in)
	eq(t, "packages", ids(mr), []string{"apps/shop=shop", "libs/data=data"})
	eq(t, "edges", edges(mr), []string{"apps/shop->libs/data D"})
	if p := pkg(mr, "libs/data"); p.Entry != "libs/data/src/index.ts" || p.Kind != "library" {
		t.Errorf("data entry/kind = %q/%q", p.Entry, p.Kind)
	}
}

func TestReadStaysInsideDir(t *testing.T) {
	s := &scan{in: Input{Dir: t.TempDir()}, cache: map[string][]byte{}}
	if s.read("../../etc/passwd") != nil || s.read("/etc/passwd") != nil {
		t.Fatal("read escaped the checkout")
	}
}

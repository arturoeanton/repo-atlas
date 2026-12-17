// Package deploy finds the deployable units of a repo: the programs it
// builds and runs. One repo often holds several (an API and a worker, a
// server and its web app), and an architecture diagram draws each as its own
// container.
//
// A unit is something a file of the repo declares runnable: a .NET project
// that builds an executable, a Go «package main», a directory with a
// Dockerfile and its own manifest. Entry points, databases and calls are
// attributed to a unit by the code it is made of: its directory, the
// projects it references, the packages its main imports.
package deploy

import (
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/symbols"
)

// Input is what Units reads.
type Input struct {
	Repo      string
	Inv       model.Inventory
	Facts     model.Facts
	Entries   []model.Entry
	Outbounds []model.Outbound
	// Read returns a file of the repo by its relative path (nil if absent).
	Read func(rel string) []byte
	// Sources are the repo's code and configuration files, by path.
	Sources map[string][]byte
}

var (
	// builder.AddNpgsqlDbContext<CatalogContext>("catalogdb"),
	// AddRedisClient("redis"), AddSqlServer<Ctx>(…GetConnectionString("Orders"))
	csConnRe = regexp.MustCompile(`\.\s*(?:Add(?:Keyed|Azure)?(Npgsql|Postgre\w*|SqlServer|MySql|Sqlite|Oracle|Redis|Mongo\w*|Cosmos\w*)\w*\s*(?:<[^>()]*>)?\s*\(\s*(?:connectionName:\s*)?|Use(Npgsql|SqlServer|MySql|Sqlite|Oracle)\w*\s*\(\s*[^;"]{0,120}?GetConnectionString\(\s*)"([A-Za-z][\w.\-]{0,60})"`)
	connKind = map[string]string{"npgsql": "postgres", "postgre": "postgres", "sqlserver": "sqlserver", "mysql": "mysql", "sqlite": "sqlite", "oracle": "oracle",
		"redis": "redis", "mongo": "mongodb", "cosmos": "cosmosdb"}
	adoDBRe = regexp.MustCompile(`(?i)(?:Database|Initial Catalog)\s*=\s*([A-Za-z0-9_.-]+)`)
)

func connKindOf(s string) string {
	s = strings.ToLower(s)
	for k, v := range connKind {
		if strings.HasPrefix(s, k) {
			return v
		}
	}
	return ""
}

// Stores names the database each db outbound of a repo with several
// programs reaches, by outbound id: the connection the program that owns
// the code registers («AddNpgsqlDbContext<CatalogContext>("catalogdb")»).
// Code shared by programs that register different connections stays unnamed.
func Stores(in Input, units []model.Deployable, env map[string]string) map[string]string {
	out := map[string]string{}
	if len(units) < 2 {
		return out
	}
	conns := make([]map[string]map[string]bool, len(units)) // unit -> kind -> names
	for p, b := range in.Sources {
		if !strings.HasSuffix(p, ".cs") || symbols.IsTestPath(p) {
			continue
		}
		for i, u := range units {
			if u.Dir == "" || !within(p, u.Dir) {
				continue
			}
			for _, m := range csConnRe.FindAllSubmatch(b, -1) {
				kind, name := connKindOf(string(m[1])+string(m[2])), string(m[3])
				if kind == "" {
					continue
				}
				// The setting may hold the database's own name.
				for _, k := range []string{"ConnectionStrings:" + name, "ConnectionStrings__" + name} {
					if x := adoDBRe.FindStringSubmatch(env[k]); x != nil {
						name = x[1]
					}
				}
				if conns[i] == nil {
					conns[i] = map[string]map[string]bool{}
				}
				if conns[i][kind] == nil {
					conns[i][kind] = map[string]bool{}
				}
				conns[i][kind][strings.ToLower(name)] = true
			}
		}
	}
	for _, o := range in.Outbounds {
		if o.Kind != model.OutDB || o.Store != "" {
			continue
		}
		names := map[string]bool{}
		for i, u := range units {
			if u.Owns(o.Evidence.Path) {
				for n := range conns[i][o.DB] {
					names[n] = true
				}
			}
		}
		if len(names) == 1 {
			for n := range names {
				out[o.ID] = n
			}
		}
	}
	return out
}

var (
	csSdkRe    = regexp.MustCompile(`<Project[^>]*\bSdk\s*=\s*"([^"]+)"`)
	csOutputRe = regexp.MustCompile(`(?i)<OutputType>\s*(\w+)\s*</OutputType>`)
	csTestRe   = regexp.MustCompile(`(?i)<IsTestProject>\s*true|Include="(?:Microsoft\.NET\.Test\.Sdk|xunit[\w.]*|nunit[\w.]*|MSTest[\w.]*|coverlet[\w.]*|Microsoft\.AspNetCore\.Mvc\.Testing|Aspire\.Hosting\.Testing)"|Sdk\s*=\s*"MSTest\.Sdk`)
	// A test project by its name or its place: Basket.UnitTests, tests/…
	csTestNameRe = regexp.MustCompile(`(?i)(^|[._-])(unit|functional|integration|e2e|acceptance|load)?tests?$`)
	testDirRe    = regexp.MustCompile(`(?i)(^|/)(tests?|__tests__|spec|e2e)(/|$)`)
	csProjRefRe  = regexp.MustCompile(`<ProjectReference[^>]*\bInclude\s*=\s*"([^"]+)"`)
	csMauiRe     = regexp.MustCompile(`(?i)<UseMaui>\s*true|Sdk\s*=\s*"Microsoft\.NET\.Sdk\.Razor"[^>]*>[\s\S]*<UseMaui`)
	goPackageRe  = regexp.MustCompile(`(?m)^package\s+main\b`)
	goModuleRe   = regexp.MustCompile(`(?m)^module\s+(\S+)`)
	webDepRe     = regexp.MustCompile(`"(react|react-dom|vue|@angular/core|svelte|next|nuxt|vite|@vitejs/[\w-]+|solid-js|preact)"\s*:`)
	skipDirRe    = regexp.MustCompile(`(?i)(^|/)(examples?|samples?|testdata|fixtures?|vendor|third_party|node_modules|docs?)(/|$)`)
	unitManifest = []string{"package.json", "pyproject.toml", "requirements.txt", "Pipfile", "setup.py", "pom.xml", "build.gradle", "build.gradle.kts", "Gemfile", "composer.json", "Cargo.toml", "mix.exs", "CMakeLists.txt"}
)

type unit struct {
	model.Deployable
	goMain bool
	reach  map[string]bool // directories of the code the unit is made of (nil: its own directory tree)
}

// Units returns the repo's deployable units, sorted by directory.
func Units(in Input) []model.Deployable {
	if in.Read == nil {
		in.Read = func(string) []byte { return nil }
	}
	var us []*unit
	taken := map[string]bool{}
	add := func(u *unit) {
		if taken[u.Dir] || skipDirRe.MatchString(u.Dir) || testDirRe.MatchString(u.Dir) {
			return
		}
		taken[u.Dir] = true
		us = append(us, u)
	}

	// .NET: a project that builds an executable.
	projDirs := map[string]string{} // project file -> dir
	for _, m := range in.Inv.Manifests {
		if strings.HasSuffix(strings.ToLower(m), ".csproj") || strings.HasSuffix(strings.ToLower(m), ".fsproj") {
			projDirs[m] = dirOf(m)
		}
	}
	for _, m := range sortedKeys(projDirs) {
		b := in.Read(m)
		pname := strings.TrimSuffix(path.Base(m), path.Ext(m))
		if len(b) == 0 || csTestRe.Match(b) || csTestNameRe.MatchString(pname) || testDirRe.MatchString(projDirs[m]) {
			continue // a test project builds an executable, but it is not deployed
		}
		sdkName, out := "", ""
		if x := csSdkRe.FindSubmatch(b); x != nil {
			sdkName = string(x[1])
		}
		if x := csOutputRe.FindSubmatch(b); x != nil {
			out = strings.ToLower(string(x[1]))
		}
		runs, kind := "", ""
		switch {
		case strings.Contains(string(b), "Aspire.AppHost.Sdk") || strings.Contains(string(b), "<IsAspireHost>true") || strings.Contains(string(b), `"Aspire.Hosting.AppHost"`):
			continue // the Aspire host describes the deployment; it is read as such (aspire.go)
		case csMauiRe.Match(b):
			runs, kind = "aplicación .NET MAUI", model.UnitApp
		case strings.HasPrefix(sdkName, "Microsoft.NET.Sdk.Web"):
			runs, kind = "proyecto web de .NET", model.UnitService
		case strings.HasPrefix(sdkName, "Microsoft.NET.Sdk.Worker"):
			runs, kind = "worker de .NET", model.UnitWorker
		case strings.HasPrefix(sdkName, "Microsoft.NET.Sdk.BlazorWebAssembly"):
			runs, kind = "aplicación Blazor", model.UnitWeb
		case out == "exe" || out == "winexe":
			runs, kind = "ejecutable de .NET", model.UnitCLI
		default:
			continue
		}
		base := path.Base(m)
		u := &unit{Deployable: model.Deployable{Name: strings.TrimSuffix(base, path.Ext(base)), Dir: projDirs[m], Kind: kind, Lang: "csharp", Runs: runs,
			Evidence: model.Evidence{Repo: in.Repo, Path: m, Line: 1}}}
		// The projects it references are part of it.
		u.reach = map[string]bool{u.Dir: true}
		var walk func(proj string, depth int)
		walk = func(proj string, depth int) {
			if depth > 8 {
				return
			}
			for _, x := range csProjRefRe.FindAllSubmatch(in.Read(proj), -1) {
				ref := path.Clean(path.Join(dirOf(proj), strings.ReplaceAll(string(x[1]), `\`, "/")))
				if d, ok := projDirs[ref]; ok && !u.reach[d] {
					u.reach[d] = true
					walk(ref, depth+1)
				}
			}
		}
		walk(m, 0)
		add(u)
	}

	// Go: a «package main» with a main function.
	goImports := map[string]map[string]bool{} // dir -> internal dirs it imports
	module, modDir := "", ""
	if b := in.Read("go.mod"); len(b) > 0 {
		if x := goModuleRe.FindSubmatch(b); x != nil {
			module = string(x[1])
		}
	}
	if module == "" {
		for _, m := range in.Inv.Manifests {
			if path.Base(m) == "go.mod" {
				if x := goModuleRe.FindSubmatch(in.Read(m)); x != nil {
					module, modDir = string(x[1]), dirOf(m)
					break
				}
			}
		}
	}
	if module != "" {
		for _, im := range in.Facts.Imports {
			if !strings.HasSuffix(im.Path, ".go") || symbols.IsTestPath(im.Path) {
				continue
			}
			mod := strings.Trim(im.Module, `"`)
			if mod != module && !strings.HasPrefix(mod, module+"/") {
				continue
			}
			to := path.Join(modDir, strings.TrimPrefix(strings.TrimPrefix(mod, module), "/"))
			from := dirOf(im.Path)
			if goImports[from] == nil {
				goImports[from] = map[string]bool{}
			}
			goImports[from][to] = true
		}
	}
	mains := map[string]int{}
	for _, f := range in.Facts.Functions {
		if f.Name == "main" && f.Class == "" && strings.HasSuffix(f.Path, ".go") && !symbols.IsTestPath(f.Path) && goPackageRe.Match(in.Read(f.Path)) {
			if _, ok := mains[dirOf(f.Path)]; !ok {
				mains[dirOf(f.Path)] = f.Start
			}
		}
	}
	mainFile := map[string]string{}
	for _, f := range in.Facts.Functions {
		if f.Name == "main" && f.Class == "" && mains[dirOf(f.Path)] == f.Start && mainFile[dirOf(f.Path)] == "" {
			mainFile[dirOf(f.Path)] = f.Path
		}
	}
	for _, d := range sortedKeys(mains) {
		name := path.Base(d)
		if d == "" {
			name = in.Repo
		}
		u := &unit{goMain: true, Deployable: model.Deployable{Name: name, Dir: d, Kind: model.UnitCLI, Lang: "go", Runs: "package main",
			Evidence: model.Evidence{Repo: in.Repo, Path: mainFile[d], Line: mains[d]}}}
		u.reach = map[string]bool{d: true}
		queue := []string{d}
		for len(queue) > 0 && len(u.reach) < 5000 {
			cur := queue[0]
			queue = queue[1:]
			for to := range goImports[cur] {
				if !u.reach[to] {
					u.reach[to] = true
					queue = append(queue, to)
				}
			}
		}
		add(u)
	}

	// A directory with a Dockerfile and its own manifest, when no unit
	// above already lives in it or below it.
	for _, df := range in.Inv.Dockerfiles {
		d := dirOf(df)
		if strings.Contains(strings.ToLower(path.Base(df)), "scan") || strings.Contains(strings.ToLower(path.Base(df)), "test") {
			continue
		}
		covered := false
		for _, u := range us {
			if within(u.Dir, d) {
				covered = true
			}
		}
		if covered {
			continue
		}
		manifest := ""
		for _, m := range unitManifest {
			if len(in.Read(path.Join(d, m))) > 0 {
				manifest = m
				break
			}
		}
		if manifest == "" {
			continue
		}
		name := path.Base(d)
		if d == "" {
			name = in.Repo
		}
		kind, lang := model.UnitApp, manifestLang(manifest)
		ui := false
		if manifest == "package.json" && webDepRe.Match(in.Read(path.Join(d, manifest))) {
			kind, ui = model.UnitWeb, true
		}
		add(&unit{Deployable: model.Deployable{Name: name, Dir: d, Kind: kind, Lang: lang, UI: ui, Runs: "Dockerfile + " + manifest,
			Evidence: model.Evidence{Repo: in.Repo, Path: df, Line: 1}}})
	}

	// A manifest that says by itself that it builds a program to run: a
	// Spring Boot or jib build, a package.json with a start script, a
	// Python project with scripts or a Django manage.py, a Procfile. No
	// Dockerfile is needed for it to be something that is deployed.
	manifests := append([]string(nil), in.Inv.Manifests...)
	sort.Strings(manifests)
	for _, mf := range manifests {
		d, base := dirOf(mf), path.Base(mf)
		runs := ""
		switch base {
		case "pom.xml", "build.gradle", "build.gradle.kts":
			if m := jvmRunRe.Find(in.Read(mf)); m != nil {
				runs = jvmRunName(string(m)) + " (" + base + ")"
			}
		case "package.json":
			if m := npmStartRe.FindSubmatch(in.Read(mf)); m != nil && !npmToolRe.Match(m[1]) {
				runs = "npm start (package.json)"
			}
		case "pyproject.toml":
			if pyScriptsRe.Match(in.Read(mf)) {
				runs = "scripts (pyproject.toml)"
			}
		case "requirements.txt", "Pipfile", "setup.py":
			if len(in.Read(path.Join(d, "manage.py"))) > 0 {
				runs = "Django (manage.py)"
			} else if len(in.Read(path.Join(d, "Procfile"))) > 0 {
				runs = "Procfile"
			}
		}
		if runs == "" {
			continue
		}
		covered := false
		for _, u := range us {
			if within(u.Dir, d) || u.Dir != "" && within(d, u.Dir) {
				covered = true // a unit lives there, below it, or it is part of one
			}
		}
		if covered {
			continue
		}
		name := path.Base(d)
		if d == "" {
			name = in.Repo
		}
		kind, ui := model.UnitApp, false
		if base == "package.json" && webDepRe.Match(in.Read(mf)) {
			kind, ui = model.UnitWeb, true
		}
		add(&unit{Deployable: model.Deployable{Name: name, Dir: d, Kind: kind, Lang: manifestLang(base), UI: ui, Runs: runs,
			Evidence: model.Evidence{Repo: in.Repo, Path: mf, Line: 1}}})
	}

	sort.Slice(us, func(i, j int) bool { return us[i].Dir < us[j].Dir })
	owners := func(p string) []*unit {
		if p == "" {
			return nil
		}
		// The deepest unit whose directory holds the file owns it…
		var best *unit
		for _, u := range us {
			if u.Dir != "" && within(p, u.Dir) && (best == nil || len(u.Dir) > len(best.Dir)) {
				best = u
			}
		}
		if best != nil {
			return []*unit{best}
		}
		// …else every unit made of that code (referenced projects, imported
		// packages), then the unit at the root.
		var out []*unit
		d := dirOf(p)
		for _, u := range us {
			if u.reach == nil {
				continue
			}
			if u.goMain && u.reach[d] {
				out = append(out, u)
				continue
			}
			if !u.goMain {
				for r := range u.reach {
					if r != u.Dir && within(p, r) {
						out = append(out, u)
						break
					}
				}
			}
		}
		if len(out) == 0 {
			for _, u := range us {
				if u.Dir == "" && !u.goMain {
					out = append(out, u)
				}
			}
		}
		return out
	}
	for _, e := range in.Entries {
		for _, u := range owners(e.Evidence.Path) {
			if u.Entries == nil {
				u.Entries = map[string]int{}
			}
			u.Entries[e.Kind]++
		}
	}
	for _, o := range in.Outbounds {
		for _, u := range owners(o.Evidence.Path) {
			switch o.Kind {
			case model.OutDB:
				u.Uses = addUniq(u.Uses, o.DB)
			case model.OutProduce:
				u.Uses = addUniq(u.Uses, o.Broker)
			case model.OutHTTP, model.OutGRPC:
				switch {
				case o.System != "":
					u.Uses = addUniq(u.Uses, o.System)
				case o.Host != "":
					u.Calls = addUniq(u.Calls, o.Host)
				}
			}
		}
	}
	for _, e := range in.Entries {
		if e.Kind == model.EntryConsumer && e.Broker != "" {
			for _, u := range owners(e.Evidence.Path) {
				u.Uses = addUniq(u.Uses, e.Broker)
			}
		}
	}
	out := make([]model.Deployable, 0, len(us))
	for _, u := range us {
		// What it exposes says what it is: a worker may also answer a
		// health check.
		served := u.Entries[model.EntryHTTP] + u.Entries[model.EntryGRPC]
		background := u.Entries[model.EntryConsumer] + u.Entries[model.EntryCron] + u.Entries[model.EntryJob]
		switch {
		case background > served:
			u.Kind = model.UnitWorker
		case served > 0:
			u.Kind = model.UnitService
		}
		// Pages make it something a person uses, whatever else it does: when
		// the program serves them (or is an app; a mail template is not a
		// page). They are its own when they are in its code, or when it is
		// the repo's only program that serves HTTP.
		if !u.UI && (served > 0 && u.Entries[model.EntryHTTP] > 0 || u.Kind == model.UnitWeb || u.Kind == model.UnitApp) {
			httpUnits := 0
			for _, o := range us {
				if o.Entries[model.EntryHTTP] > 0 {
					httpUnits++
				}
			}
			for _, d := range in.Inv.Pages {
				inOther := false
				for _, o := range us {
					if o != u && o.Dir != "" && within(d, o.Dir) {
						inOther = true
					}
				}
				if u.Dir == "" && !inOther || u.Dir != "" && within(d, u.Dir) || u.Owns(d+"/x") || httpUnits == 1 && !inOther && u.Entries[model.EntryHTTP] > 0 {
					u.UI = true
					break
				}
			}
		}
		if u.UI && u.Kind == model.UnitWorker && served > 0 {
			u.Kind = model.UnitService
		}
		sort.Strings(u.Uses)
		sort.Strings(u.Calls)
		for d := range u.reach {
			if d != u.Dir && (u.Dir == "" || !within(d, u.Dir)) {
				u.Code = append(u.Code, d)
			}
		}
		sort.Strings(u.Code)
		out = append(out, u.Deployable)
	}
	return out
}

var (
	jvmRunRe    = regexp.MustCompile(`spring-boot-maven-plugin|org\.springframework\.boot|jib-maven-plugin|com\.google\.cloud\.tools\.jib|quarkus-maven-plugin|io\.quarkus|io\.micronaut\.application|mainClass`)
	npmStartRe  = regexp.MustCompile(`"start"\s*:\s*"([^"]{1,200})"`)
	npmToolRe   = regexp.MustCompile(`^\s*(?:storybook|start-storybook|docusaurus|expo|react-native|electron|gulp|grunt|turbo|lerna|nx|concurrently|npm-run-all|run-[ps]|docker|make)\b`)
	pyScriptsRe = regexp.MustCompile(`(?m)^\[(?:project\.scripts|tool\.poetry\.scripts)\]`)
)

// jvmRunName names what a JVM build file says it runs.
func jvmRunName(m string) string {
	switch {
	case strings.Contains(m, "spring"):
		return "Spring Boot"
	case strings.Contains(m, "jib"):
		return "jib"
	case strings.Contains(m, "quarkus"):
		return "Quarkus"
	case strings.Contains(m, "micronaut"):
		return "Micronaut"
	}
	return "aplicación JVM"
}

func manifestLang(m string) string {
	switch m {
	case "package.json":
		return "javascript"
	case "pyproject.toml", "requirements.txt", "Pipfile", "setup.py":
		return "python"
	case "Cargo.toml":
		return "rust"
	case "mix.exs":
		return "elixir"
	case "CMakeLists.txt":
		return "c++"
	case "pom.xml", "build.gradle", "build.gradle.kts":
		return "java"
	case "Gemfile":
		return "ruby"
	case "composer.json":
		return "php"
	}
	return ""
}

func dirOf(p string) string {
	if d := path.Dir(p); d != "." {
		return d
	}
	return ""
}

// within reports whether p is dir or lies under it ("" holds everything).
func within(p, dir string) bool {
	return dir == "" || p == dir || strings.HasPrefix(p, dir+"/")
}

func addUniq(s []string, v string) []string {
	if v == "" {
		return s
	}
	for _, x := range s {
		if x == v {
			return s
		}
	}
	return append(s, v)
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

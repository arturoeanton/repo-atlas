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
}

var (
	csSdkRe      = regexp.MustCompile(`<Project[^>]*\bSdk\s*=\s*"([^"]+)"`)
	csOutputRe   = regexp.MustCompile(`(?i)<OutputType>\s*(\w+)\s*</OutputType>`)
	csTestRe     = regexp.MustCompile(`(?i)<IsTestProject>\s*true|Include="(?:Microsoft\.NET\.Test\.Sdk|xunit|nunit|MSTest\.TestFramework)"`)
	csProjRefRe  = regexp.MustCompile(`<ProjectReference[^>]*\bInclude\s*=\s*"([^"]+)"`)
	goPackageRe  = regexp.MustCompile(`(?m)^package\s+main\b`)
	goModuleRe   = regexp.MustCompile(`(?m)^module\s+(\S+)`)
	webDepRe     = regexp.MustCompile(`"(react|react-dom|vue|@angular/core|svelte|next|nuxt|vite|@vitejs/[\w-]+|solid-js|preact)"\s*:`)
	skipDirRe    = regexp.MustCompile(`(?i)(^|/)(examples?|samples?|testdata|fixtures?|vendor|third_party|node_modules|docs?)(/|$)`)
	unitManifest = []string{"package.json", "pyproject.toml", "requirements.txt", "pom.xml", "build.gradle", "build.gradle.kts", "Gemfile", "composer.json"}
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
		if taken[u.Dir] || skipDirRe.MatchString(u.Dir) {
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
		if len(b) == 0 || csTestRe.Match(b) {
			continue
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
		if manifest == "package.json" && webDepRe.Match(in.Read(path.Join(d, manifest))) {
			kind = model.UnitWeb
		}
		add(&unit{Deployable: model.Deployable{Name: name, Dir: d, Kind: kind, Lang: lang, Runs: "Dockerfile + " + manifest,
			Evidence: model.Evidence{Repo: in.Repo, Path: df, Line: 1}}})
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
		sort.Strings(u.Uses)
		sort.Strings(u.Calls)
		out = append(out, u.Deployable)
	}
	return out
}

func manifestLang(m string) string {
	switch m {
	case "package.json":
		return "javascript"
	case "pyproject.toml", "requirements.txt":
		return "python"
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

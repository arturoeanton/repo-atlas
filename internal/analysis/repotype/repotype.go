// Package repotype is stage 2: it classifies a repo as monorepo, service,
// frontend, library or application. The heuristic is documented in
// docs/ARCHITECTURE.md.
package repotype

import (
	"encoding/json"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

// WorkspaceTools returns the monorepo tools found and the files that prove it.
func WorkspaceTools(inv model.Inventory, src map[string][]byte) (tools, files []string) {
	add := func(t, f string) {
		for _, x := range tools {
			if x == t {
				return
			}
		}
		tools = append(tools, t)
		files = append(files, f)
	}
	for _, m := range inv.Manifests {
		if strings.Contains(m, "/") {
			continue // only root-level workspace files
		}
		switch strings.ToLower(m) {
		case "pnpm-workspace.yaml":
			add("pnpm", m)
		case "turbo.json":
			add("Turborepo", m)
		case "nx.json":
			add("Nx", m)
		case "lerna.json":
			add("Lerna", m)
		case "go.work":
			add("go.work", m)
		case "package.json":
			var pj struct {
				Workspaces any `json:"workspaces"`
			}
			if json.Unmarshal(src[m], &pj) == nil && pj.Workspaces != nil {
				add("npm/yarn workspaces", m)
			}
		case "pom.xml":
			if strings.Contains(string(src[m]), "<modules>") {
				add("Maven", m)
			}
		case "settings.gradle", "settings.gradle.kts":
			if strings.Contains(string(src[m]), "include") {
				add("Gradle", m)
			}
		}
		if strings.HasSuffix(strings.ToLower(m), ".sln") && len(slnProject.FindAllString(string(src[m]), -1)) > 1 {
			add(".sln", m)
		}
		if strings.HasSuffix(strings.ToLower(m), ".slnx") && strings.Count(string(src[m]), "<Project ") > 1 {
			add(".slnx", m)
		}
	}
	return tools, files
}

var slnProject = regexp.MustCompile(`(?m)^Project\(`)

// Classify returns the repo kind and the reason.
func Classify(inv model.Inventory, src map[string][]byte, entries []model.Entry) model.RepoType {
	tools, _ := WorkspaceTools(inv, src)
	if len(tools) > 0 {
		return model.RepoType{Kind: model.KindMonorepo, Reason: "workspace detectado: " + strings.Join(tools, ", "), Workspace: tools}
	}
	rootDirs := map[string]bool{}
	for _, m := range inv.Manifests {
		dir := filepath.Dir(m)
		if dir != "." && strings.Count(dir, "/") <= 1 {
			rootDirs[dir] = true
		}
	}
	if len(rootDirs) >= 3 {
		return model.RepoType{Kind: model.KindMonorepo, Reason: "varios manifiestos en subdirectorios de primer nivel"}
	}
	return classifyRest(inv, entries)
}

// WithoutPackages reclassifies a repo the manifest heuristic called a
// monorepo when the monorepo stage found no packages in it (a compiler with
// a runtime/ in another language, examples with their own go.mod…): the
// badge would say «Monorepo» with nothing to show under it.
func WithoutPackages(t model.RepoType, inv model.Inventory, entries []model.Entry) model.RepoType {
	if t.Kind != model.KindMonorepo || len(t.Workspace) > 0 {
		return t
	}
	r := classifyRest(inv, entries)
	r.Reason += " (tiene manifiestos en varios subdirectorios, pero no forman paquetes de un monorepo)"
	return r
}

func classifyRest(inv model.Inventory, entries []model.Entry) model.RepoType {
	backend := 0
	for _, e := range entries {
		if e.Framework != "Next.js" {
			backend++
		}
	}
	if backend > 0 {
		return model.RepoType{Kind: model.KindService, Reason: "expone rutas, servicios gRPC, consumidores o crons"}
	}
	for _, fw := range inv.Frameworks {
		for _, x := range []string{"React", "Vue", "Angular", "Next.js", "Flutter"} {
			if strings.HasPrefix(fw, x) {
				return model.RepoType{Kind: model.KindFrontend, Reason: "usa " + fw + " y no expone entradas de backend"}
			}
		}
	}
	codeLines := 0
	for _, l := range inv.Languages {
		if l.Name != "Protobuf" {
			codeLines += l.Lines
		}
	}
	if len(inv.Protos) > 0 && codeLines < 50 {
		return model.RepoType{Kind: model.KindLibrary, Reason: "solo contiene contratos .proto"}
	}
	if len(inv.Dockerfiles) == 0 && len(inv.K8s) == 0 && len(inv.Compose) == 0 {
		return model.RepoType{Kind: model.KindLibrary, Reason: "sin entradas ni descriptores de despliegue"}
	}
	return model.RepoType{Kind: model.KindApplication, Reason: "desplegable sin entradas detectadas"}
}

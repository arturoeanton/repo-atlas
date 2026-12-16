package repotype

import (
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

func TestWithoutPackagesReclassifies(t *testing.T) {
	inv := model.Inventory{Manifests: []string{"go.mod", "runtime/dotnet/a.csproj", "runtime/stdlib/b.csproj", "examples/c/go.mod"}}
	entries := []model.Entry{{Framework: "Echo"}}
	got := Classify(inv, nil, entries)
	if got.Kind != model.KindMonorepo {
		t.Fatalf("heuristic = %+v", got)
	}
	got = WithoutPackages(got, inv, entries)
	if got.Kind != model.KindService {
		t.Errorf("no packages: a repo with HTTP routes is a service, got %+v", got)
	}
	ws := model.RepoType{Kind: model.KindMonorepo, Workspace: []string{"pnpm"}}
	if WithoutPackages(ws, inv, entries).Kind != model.KindMonorepo {
		t.Error("a declared workspace (pnpm, go.work…) stays a monorepo")
	}
}

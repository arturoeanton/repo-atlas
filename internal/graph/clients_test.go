package graph

import (
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/config"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
)

func catalogRepos(code string) []model.RepoResult {
	src := map[string][]byte{
		"Api/Settings/appsettings.Development.json": []byte(`{"DataGateway":{"BaseUri":"http://localhost:3003"}}`),
		"Api/Program.cs":               []byte(code),
		"Api.Tests/Integration/E2E.cs": []byte(`var c = new Dictionary<string,string>{ ["DataGateway:BaseUri"] = "http://x" };`),
	}
	inv := model.Inventory{}
	cat := model.RepoResult{Repo: model.RepoRef{Name: "Acme.X.Catalog"}, Config: config.Parse("Acme.X.Catalog", inv, src),
		Clients: []model.ExternalClient{{Type: "IRepositoryClient", Calls: 3, Methods: []string{"QueryAsync"}, Evidence: []model.Evidence{{Repo: "Acme.X.Catalog", Path: "Api/C.cs", Line: 9}}}}}
	gw := model.RepoResult{Repo: model.RepoRef{Name: "Acme.Microservice.DataGateway"}}
	return []model.RepoResult{cat, gw}
}

// The code reads the setting that holds the gateway's address: the edge is
// drawn without anyone confirming it, with the setting and the code as
// evidence.
func TestConfigLinkFromCode(t *testing.T) {
	repos := catalogRepos(`builder.Services.AddHttpClient(nameof(DataGatewayHealthCheck), (sp, c) => c.BaseAddress = new Uri(o.BaseUri));`)
	SuggestTargets(repos)
	c := repos[0].Clients[0]
	if c.Target != "Acme.Microservice.DataGateway" || c.TargetBy != model.TargetByCode || c.Suggest != nil {
		t.Fatalf("client = %+v", c)
	}
	topo := Build(repos)
	var e *Edge
	for i := range topo.Edges {
		if topo.Edges[i].From == "repo:Acme.X.Catalog" && topo.Edges[i].To == "repo:Acme.Microservice.DataGateway" {
			e = &topo.Edges[i]
		}
	}
	if e == nil || e.Confidence != model.ConfMedium || e.Protocol != "cliente" {
		t.Fatalf("edge = %+v", e)
	}
	code := false
	for _, ev := range e.Evidence {
		if ev.Path == "Api.Tests/Integration/E2E.cs" {
			t.Errorf("test code as evidence: %+v", ev)
		}
		code = code || ev.Path == "Api/Program.cs"
	}
	if !code {
		t.Errorf("no code evidence: %+v", e.Evidence)
	}
}

// Without code that reads it, the setting is only a suggestion.
func TestConfigLinkOnlySuggestedWithoutCode(t *testing.T) {
	repos := catalogRepos(`return ErrorResult(503, "UNAVAILABLE");`)
	SuggestTargets(repos)
	c := repos[0].Clients[0]
	if c.Target != "" || c.Suggest == nil || c.Suggest.Repo != "Acme.Microservice.DataGateway" {
		t.Fatalf("client = %+v", c)
	}
	for _, e := range Build(repos).Edges {
		if e.To == "repo:Acme.Microservice.DataGateway" {
			t.Fatalf("edge without confirmation or code: %+v", e)
		}
	}
}

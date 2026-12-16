package ai

import (
	"strings"
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/flows"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/pipeline"
)

func urlWorkspace() *Workspace {
	client := "package mp\n\nconst defaultBase = \"https://api.mercadopago.com\"\n\nfunc (c *Client) Create() {\n\tc.http.Post(c.baseURL+\"/preapproval\", body)\n}\n"
	cfg := "package mp\n\nfunc New() *Client {\n\tbase := os.Getenv(\"MP_BASE_URL\")\n\treturn &Client{baseURL: base}\n}\n"
	return &Workspace{Result: &pipeline.WorkspaceResult{
		Repos: []model.RepoResult{{
			Repo:  model.RepoRef{Name: "svc"},
			Facts: model.Facts{Functions: []model.Function{{ID: "c", Name: "Create", Path: "mp/client.go", Start: 5, End: 7}}},
			Outbounds: []model.Outbound{
				{Kind: "http", Method: "POST", Route: "/preapproval", BaseRef: "c.baseURL", Evidence: model.Evidence{Repo: "svc", Path: "mp/client.go", Line: 6}},
				{Kind: "http", Host: "api.github.com", Evidence: model.Evidence{Repo: "svc", Path: "gh.go", Line: 3}},
			},
		}},
		Sources: map[string]map[string][]byte{"svc": {"mp/client.go": []byte(client), "mp/config.go": []byte(cfg)}},
	}}
}

func TestURLGapsAndVerification(t *testing.T) {
	w := urlWorkspace()
	gaps, files := selectURLGaps(w)
	if len(gaps) != 1 || gaps[0].Base != "c.baseURL" {
		t.Fatalf("gaps = %+v", gaps)
	}
	shown := map[string]bool{}
	for _, f := range files {
		shown[f.path] = true
	}
	if !shown["mp/client.go"] || !shown["mp/config.go"] {
		t.Fatalf("the call and where baseURL is assigned must be shown: %+v", files)
	}
	if !strings.Contains(urlPrompt(w, gaps, files), "<<<DATOS") {
		t.Error("repo code must go inside the untrusted-data envelope")
	}
	prop := URLPatch{Targets: []URLTarget{
		{Repo: "svc", Path: "mp/client.go", Base: "c.baseURL", Kind: "env", Value: "MP_BASE_URL", Evidence: model.Evidence{Path: "mp/config.go", Line: 4}},
		{Repo: "svc", Path: "mp/client.go", Base: "c.baseURL", Kind: "url", Value: "https://api.mercadopago.com", Evidence: model.Evidence{Path: "mp/client.go", Line: 3}}, // duplicate gap
		{Repo: "svc", Path: "mp/other.go", Base: "x", Kind: "url", Value: "https://evil.example", Evidence: model.Evidence{Path: "mp/client.go", Line: 3}},                 // unknown gap
		{Repo: "svc", Path: "mp/client.go", Base: "c.baseURL", Kind: "url", Value: "https://invented.io", Evidence: model.Evidence{Path: "mp/client.go", Line: 3}},
	}}
	p := verifyURLs(prop, gaps, files, w.Result.Sources)
	if len(p.Targets) != 1 || p.Targets[0].Label != "$MP_BASE_URL" || p.Targets[0].Evidence.Line != 4 || p.Rejected != 3 {
		t.Fatalf("patch = %+v", p)
	}
	// Not on the cited line → rejected.
	bad := verifyURLs(URLPatch{Targets: []URLTarget{{Repo: "svc", Path: "mp/client.go", Base: "c.baseURL", Kind: "url", Value: "https://api.mercadopago.com", Evidence: model.Evidence{Path: "mp/client.go", Line: 6}}}}, gaps, files, w.Result.Sources)
	if len(bad.Targets) != 0 {
		t.Error("a value that is not on the cited line must be rejected")
	}

	f := flows.Flow{
		Participants: []flows.Participant{{ID: "svc:create", Kind: "comp"}, {ID: "ext:c.baseURL", Label: "API externa (URL dinámica)", Kind: "ext"}},
		Steps: []flows.Step{
			{N: 1, From: "svc:create", To: "ext:c.baseURL", Evidence: model.Evidence{Repo: "svc", Path: "mp/client.go", Line: 6}},
			{N: 2, From: "ext:c.baseURL", To: "svc:create", Evidence: model.Evidence{Repo: "svc", Path: "mp/client.go", Line: 6}},
		},
	}
	out := ApplyURLs(f, &p, map[string][]model.Outbound{"svc": w.Result.Repos[0].Outbounds})
	if out.Steps[0].To != "ext:ai:$MP_BASE_URL" || out.Steps[1].From != "ext:ai:$MP_BASE_URL" {
		t.Fatalf("steps = %+v", out.Steps)
	}
	if len(out.Participants) != 2 || !out.Participants[1].AI || out.Participants[1].Evidence == nil || out.External[0] != "$MP_BASE_URL" {
		t.Fatalf("participants = %+v external=%v", out.Participants, out.External)
	}
	if f.Steps[0].To != "ext:c.baseURL" {
		t.Error("ApplyURLs must not modify the stored flow")
	}
}

func TestStateGaps(t *testing.T) {
	code := "package x\n\nfunc Poll(p *P) {\n\tif p.State != \"pending\" {\n\t\treturn\n\t}\n\tp.State = \"connected\"\n}\n\nfunc Reply() map[string]string {\n\treturn map[string]string{\"status\": \"success\"}\n}\n"
	w := &Workspace{Result: &pipeline.WorkspaceResult{
		Repos: []model.RepoResult{{Repo: model.RepoRef{Name: "svc"}, StateMachines: []model.StateMachine{{Name: "jobs.status", Source: "sql", Dynamic: []model.Evidence{{Repo: "svc", Path: "jobs.go", Line: 4}}}},
			Facts: model.Facts{Functions: []model.Function{{ID: "s", Name: "SetStatus", Path: "jobs.go", Start: 3, End: 5}}, Calls: []model.Call{{Path: "worker.go", Line: 9, Name: "SetStatus"}}}}},
		Sources: map[string]map[string][]byte{"svc": {"login.go": []byte(code), "jobs.go": []byte("package x\n\nfunc SetStatus(s string) {\n\tdb.Exec(`UPDATE jobs SET status = $1`, s)\n}\n"), "worker.go": []byte(strings.Repeat("\n", 8) + "SetStatus(\"done\")\n"), "reply.go": []byte("package x\nvar a = map[string]string{\"status\": \"ok\"}\nvar b = map[string]string{\"status\": \"error\"}\n")}},
	}}
	got := map[string]bool{}
	for _, g := range StateGaps(w) {
		got[g.Path] = true
	}
	if !got["login.go"] || !got["jobs.go"] || !got["worker.go"] {
		t.Errorf("gaps = %v", got)
	}
	if got["reply.go"] {
		t.Error("response bodies ({\"status\": \"ok\"}) are not lifecycles")
	}
}

func TestURLDefinitionHops(t *testing.T) {
	mp := "package mp\n\nconst baseURL = \"https://api.mercadopago.com\"\n\ntype Client struct{ apiBase string }\n\nfunc (c *Client) base() string {\n\tif c.apiBase != \"\" {\n\t\treturn c.apiBase\n\t}\n\treturn baseURL\n}\n\nfunc (c *Client) Plan() {\n\thttp.NewRequest(\"POST\", c.base()+\"/preapproval_plan\", nil)\n}\n"
	drv := "package drv\n\nfunc (d *D) List(p Profile) {\n\tbase, err := normalizeBaseURL(p.BaseURL)\n\thttp.NewRequest(\"GET\", base+\"/v1/models\", nil)\n}\n"
	store := "package store\n\nvar defaults = []Profile{\n\t{Name: \"anthropic\", BaseURL: \"https://api.anthropic.com\"},\n}\n"
	w := &Workspace{Result: &pipeline.WorkspaceResult{
		Repos: []model.RepoResult{{Repo: model.RepoRef{Name: "svc"}, Outbounds: []model.Outbound{
			{Kind: "http", BaseRef: "?", Route: "/preapproval_plan", Evidence: model.Evidence{Repo: "svc", Path: "mp/client.go", Line: 15}},
			{Kind: "http", BaseRef: "base", Route: "/v1/models", Evidence: model.Evidence{Repo: "svc", Path: "drv/a.go", Line: 5}},
		}}},
		Sources: map[string]map[string][]byte{"svc": {"mp/client.go": []byte(mp), "drv/a.go": []byte(drv), "store/defaults.go": []byte(store)}},
	}}
	gaps, files := selectURLGaps(w)
	if len(gaps) != 2 {
		t.Fatalf("gaps = %+v", gaps)
	}
	covers := func(path string, line int) bool {
		for _, f := range files {
			if f.path == path && line >= f.from && line <= f.to {
				return true
			}
		}
		return false
	}
	if !covers("mp/client.go", 3) {
		t.Errorf("c.base() returns baseURL: the constant must be shown (%+v)", files)
	}
	if !covers("store/defaults.go", 4) {
		t.Errorf("second hop: BaseURL gets its default in store/defaults.go (%+v)", files)
	}
}

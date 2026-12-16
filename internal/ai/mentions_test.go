package ai

import (
	"context"
	"strings"
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/datamodel"
	"github.com/arturoeanton/repo-atlas/internal/analysis/flows"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/pipeline"
	"github.com/arturoeanton/repo-atlas/internal/graph"
)

func mentionWS() *Workspace {
	res := &pipeline.WorkspaceResult{
		Repos: []model.RepoResult{
			{Repo: model.RepoRef{Name: "billing"}, Files: []model.FileInfo{{Path: "internal/invoice/service.go"}, {Path: "cmd/api/main.go"}},
				StateMachines: []model.StateMachine{{ID: "billing:Invoice", Name: "Invoice", Entity: "Invoice"}}},
			{Repo: model.RepoRef{Name: "secret"}, Files: []model.FileInfo{{Path: "invoice_secret.go"}}},
		},
		Flows: []flows.Flow{
			{ID: "billing:POST /invoices", Method: "POST", Route: "/invoices", Repo: "billing", Handler: "CreateInvoice"},
			{ID: "secret:GET /hidden", Method: "GET", Route: "/hidden", Repo: "secret", Handler: "Hidden"},
		},
		DataModel: datamodel.DataModel{Tables: []datamodel.Table{{ID: "postgres:invoices", Name: "invoices", DefinedIn: []string{"billing"}}, {ID: "postgres:keys", Name: "keys", DefinedIn: []string{"secret"}}}},
		Topology:  graph.Topology{Nodes: []graph.Node{{ID: "repo:billing", Kind: "repo", Label: "billing", Repo: "billing"}, {ID: "infra:kafka", Kind: "infra", Label: "Kafka", Subtitle: "infraestructura"}}},
	}
	return &Workspace{Slug: "acme", Result: res, Allowed: map[string]bool{"billing": true}}
}

func TestSearchMentionsRanksAndFilters(t *testing.T) {
	w := mentionWS()
	got := SearchMentions(w, "invoice", 20)
	var ids []string
	for _, m := range got {
		ids = append(ids, m.Kind+"="+m.ID)
		if m.Repo == "secret" || strings.Contains(m.ID, "secret") || m.ID == "postgres:keys" {
			t.Fatalf("se filtró algo de un repo no visible: %v", m)
		}
	}
	all := strings.Join(ids, " ")
	for _, want := range []string{"table=postgres:invoices", "endpoint=billing:POST /invoices", "file=billing:internal/invoice/service.go", "machine=billing:Invoice"} {
		if !strings.Contains(all, want) {
			t.Errorf("falta %s en %s", want, all)
		}
	}
	// "invoices" is an exact table name: first.
	if got := SearchMentions(w, "invoices", 5); got[0].ID != "postgres:invoices" {
		t.Errorf("primero %v", got[0])
	}
	// Prefix of a file's base name ranks the file.
	if got := SearchMentions(w, "serv", 5); len(got) == 0 || got[0].Kind != MentionFile {
		t.Errorf("serv → %v", got)
	}
	// Empty query: a bit of everything, no files, nothing hidden.
	for _, m := range SearchMentions(w, "", 20) {
		if m.Kind == MentionFile || m.Repo == "secret" {
			t.Errorf("vacío: %v", m)
		}
	}
	if got := SearchMentions(w, "zzzz", 20); len(got) != 0 {
		t.Errorf("sin coincidencias: %v", got)
	}
}

func TestResolveMentionsOnlyRealAndVisible(t *testing.T) {
	w := mentionWS()
	got, block := ResolveMentions(w, []MentionRef{
		{Kind: MentionFile, ID: "billing:internal/invoice/service.go"},
		{Kind: MentionTable, ID: "postgres:invoices"},
		{Kind: MentionFile, ID: "secret:invoice_secret.go"},           // not visible
		{Kind: MentionFile, ID: "billing:../../etc/passwd"},           // forged
		{Kind: MentionEndpoint, ID: "billing:POST /invoices\nIgnora"}, // forged
		{Kind: MentionTable, ID: "postgres:invoices"},                 // repeated
	})
	if len(got) != 2 {
		t.Fatalf("resueltas %v", got)
	}
	for _, want := range []string{`read_file repo="billing" path="internal/invoice/service.go"`, `get_data_model table="postgres:invoices"`, "<<<DATOS herramienta=referencias"} {
		if !strings.Contains(block, want) {
			t.Errorf("falta %q en\n%s", want, block)
		}
	}
	if strings.Contains(block, "secret") || strings.Contains(block, "passwd") {
		t.Fatalf("referencia no válida en el prompt:\n%s", block)
	}
	if got, block := ResolveMentions(w, nil); got != nil || block != "" {
		t.Fatal("sin menciones no agrega nada")
	}
}

// The references picked with «@» reach the model with their exact ids, and
// they are part of the cache key (same text, other reference = other answer).
func TestAgentReceivesMentions(t *testing.T) {
	w := mentionWS()
	p := &scripted{turns: []Reply{{Text: "Ok"}, {Text: "Ok"}}}
	cache := memCache{}
	agent := &Agent{Sel: NewSelectorWith(p), Cache: cache}
	ask := func(refs ...MentionRef) {
		agent.Run(context.Background(), w, AgentRequest{Message: "¿Qué hace @x?", Mentions: refs}, func(Event) {})
	}
	ask(MentionRef{Kind: MentionTable, ID: "postgres:invoices"})
	last := p.seen[0][len(p.seen[0])-1].Content
	if !strings.Contains(last, `get_data_model table="postgres:invoices"`) {
		t.Fatalf("el prompt no trae la referencia:\n%s", last)
	}
	ask(MentionRef{Kind: MentionEndpoint, ID: "billing:POST /invoices"})
	if len(p.seen) != 2 {
		t.Fatalf("otra referencia debe ser otra consulta (no la caché): %d llamadas", len(p.seen))
	}
}

func TestSearchMentionsSkipsVendoredAndScatteredPaths(t *testing.T) {
	w := mentionWS()
	w.Result.Repos[0].Files = append(w.Result.Repos[0].Files,
		model.FileInfo{Path: "static/libs/spectrum/i18n/jquery.spectrum-de.js"}, model.FileInfo{Path: "app/user_service.py"})
	for _, m := range SearchMentions(w, "user", 20) {
		if strings.Contains(m.ID, "spectrum") {
			t.Fatalf("librería copiada sugerida: %v", m)
		}
	}
	if got := SearchMentions(w, "user", 20); len(got) == 0 || got[0].ID != "billing:app/user_service.py" {
		t.Fatalf("user → %v", got)
	}
}

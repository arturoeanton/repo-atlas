package ai

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/datamodel"
	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/pipeline"
	"github.com/arturoeanton/repo-atlas/internal/graph"
)

// jsonFake answers JSON prompts with a fixed body and records the prompt.
type jsonFake struct {
	body   string
	prompt string
	calls  int
}

func (f *jsonFake) Name() string                { return "fake" }
func (f *jsonFake) Model() string               { return "fake-1" }
func (f *jsonFake) Check(context.Context) error { return nil }
func (f *jsonFake) Chat(context.Context, string, []Message, []ToolDef) (Reply, error) {
	return Reply{}, errors.New("no")
}
func (f *jsonFake) JSON(_ context.Context, _, prompt string, _ map[string]any) (json.RawMessage, error) {
	f.calls++
	f.prompt = prompt
	return json.RawMessage(f.body), nil
}

func dataWorkspace() *Workspace {
	src := map[string][]byte{
		"models/user.js": []byte("const { pgTable, integer, varchar } = require('drizzle-orm/pg-core')\nconst users = pgTable('users', {\n  email: varchar('email').unique(),\n  orgId: integer('org_id'),\n})\nmodule.exports = users\n"),
		"src/secret.js":  []byte("module.exports = 'not a data file'\n"),
	}
	repos := []model.RepoResult{{Repo: model.RepoRef{Name: "api"}}}
	srcs := map[string]map[string][]byte{"api": src}
	res := &pipeline.WorkspaceResult{Repos: repos, Sources: srcs, DataModel: datamodel.Build(repos, srcs, graph.Topology{})}
	return &Workspace{Slug: "x", Result: res}
}

func TestCompleteDataModelVerifiesAndCaches(t *testing.T) {
	w := dataWorkspace()
	if !w.Result.DataModel.Coverage.NeedsAI {
		t.Fatalf("coverage %+v", w.Result.DataModel.Coverage)
	}
	f := &jsonFake{body: `{"tables":[
		{"name":"users","entity":"User","evidence":{"repo":"api","path":"models/user.js","line":2},"columns":[
			{"name":"email","type":"String","unique":true,"evidence":{"path":"models/user.js","line":3}},
			{"name":"password","type":"String","evidence":{"path":"models/user.js","line":3}}]},
		{"name":"orgs","entity":"Org","evidence":{"repo":"api","path":"models/org.js","line":1},"columns":[]}],
		"relations":[]}`}
	cache := memCache{}
	p, err := CompleteDataModel(context.Background(), NewSelectorWith(f), cache, w)
	if err != nil {
		t.Fatal(err)
	}
	// Only data files go to the model, with numbered lines.
	if !strings.Contains(f.prompt, "repo=api path=models/user.js") || !strings.Contains(f.prompt, "3|   email:") || strings.Contains(f.prompt, "src/secret.js") {
		t.Fatalf("prompt:\n%s", f.prompt)
	}
	// password is not on line 3±3 and orgs cites a file that does not exist.
	if len(p.Tables) != 1 || len(p.Tables[0].Columns) != 1 || p.Dropped != 2 || p.Provider != "fake" {
		t.Fatalf("patch %+v", p)
	}
	m := MergedDataModel(context.Background(), cache, w)
	if m.AI == nil || m.AI.Pct != 100 || !m.Tables[0].AI {
		t.Fatalf("merged %+v", m.AI)
	}
	// Cached: no second provider call; the agent tool marks AI items.
	if _, err := CompleteDataModel(context.Background(), NewSelectorWith(f), cache, w); err != nil || f.calls != 1 {
		t.Fatalf("cache: %v calls=%d", err, f.calls)
	}
	w.DataModelAI = LoadDataModelAI(context.Background(), cache, w)
	tools := &Tools{W: w}
	out, _ := tools.Run("get_data_model", json.RawMessage(`{"table":"users"}`))
	if !strings.Contains(out, "tabla users (IA)") || !strings.Contains(out, "columna email (IA)") || !strings.Contains(out, "[api/models/user.js:3]") {
		t.Fatalf("tool:\n%s", out)
	}
}

func TestCompleteDataModelWithoutProvider(t *testing.T) {
	if _, err := CompleteDataModel(context.Background(), NewSelectorWith(), memCache{}, dataWorkspace()); !errors.Is(err, ErrDisabled) {
		t.Fatalf("err %v", err)
	}
}

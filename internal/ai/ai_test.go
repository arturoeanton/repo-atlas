package ai

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/arturoeanton/repo-atlas/internal/analysis/model"
	"github.com/arturoeanton/repo-atlas/internal/analysis/pipeline"
)

func testWorkspace(t *testing.T) *Workspace {
	t.Helper()
	wd, _ := os.Getwd()
	dirs, _ := filepath.Glob(filepath.Join(wd, "..", "..", "testdata", "repos", "*"))
	sort.Strings(dirs)
	var ins []pipeline.RepoInput
	for i, d := range dirs {
		ins = append(ins, pipeline.RepoInput{Ref: model.RepoRef{ID: int64(i + 1), Name: filepath.Base(d), FullName: "acme/" + filepath.Base(d)}, Dir: d})
	}
	res, err := pipeline.Run(context.Background(), ins, pipeline.Options{Now: time.Now()}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return &Workspace{Slug: "acme", Result: res}
}

// scripted is a fake provider that replays turns.
type scripted struct {
	turns []Reply
	i     int
	seen  [][]Message
}

func (s *scripted) Name() string                { return "fake" }
func (s *scripted) Model() string               { return "fake-1" }
func (s *scripted) Check(context.Context) error { return nil }
func (s *scripted) Chat(_ context.Context, _ string, msgs []Message, _ []ToolDef) (Reply, error) {
	s.seen = append(s.seen, msgs)
	if s.i >= len(s.turns) {
		return Reply{Text: "fin"}, nil
	}
	r := s.turns[s.i]
	s.i++
	return r, nil
}
func (s *scripted) JSON(context.Context, string, string, map[string]any) (json.RawMessage, error) {
	return nil, errors.New("no")
}

type memCache map[string][]byte

func (m memCache) Get(_ context.Context, k string) ([]byte, bool) { v, ok := m[k]; return v, ok }
func (m memCache) Put(_ context.Context, k, _ string, v []byte)   { m[k] = v }

func TestAgentLoopCitationsAndHighlights(t *testing.T) {
	w := testWorkspace(t)
	p := &scripted{turns: []Reply{
		{ToolCalls: []ToolCall{{ID: "1", Name: "query_graph", Args: json.RawMessage(`{"op":"consumers","topic":"invoice.proto"}`)}}},
		{ToolCalls: []ToolCall{{ID: "2", Name: "get_references", Args: json.RawMessage(`{"symbol":"tax_breakdown"}`)}}},
		{ToolCalls: []ToolCall{{ID: "3", Name: "highlight_nodes", Args: json.RawMessage(`{"ids":["shared-contracts"],"role":"source"}`)}}},
		{Text: "El campo 7 es tax_breakdown [shared-contracts/proto/invoice.proto:12]. Inventado: [x/y.go:3]"},
	}}
	agent := &Agent{Sel: NewSelectorWith(p), Cache: memCache{}}
	var events []Event
	agent.Run(context.Background(), w, AgentRequest{Message: "¿Qué se rompe si renombro el campo 7 de invoice.proto?", Context: ScreenContext{View: "topology"}}, func(e Event) { events = append(events, e) })
	last := events[len(events)-1]
	if last.Type != "done" {
		t.Fatalf("last event %+v", last)
	}
	// One valid citation but also an invented one: not verified.
	if len(last.Steps) != 3 || *last.Verified {
		t.Fatalf("steps %d verified %v", len(last.Steps), *last.Verified)
	}
	if len(last.Citations) != 1 || last.Citations[0].Path != "proto/invoice.proto" {
		t.Fatalf("citations %+v", last.Citations)
	}
	if len(last.Highlights) != 1 || last.Highlights[0].IDs[0] != "repo:shared-contracts" {
		t.Fatalf("highlights %+v", last.Highlights)
	}
	// Tool results reached the model.
	toolMsg := p.seen[1][len(p.seen[1])-1]
	if toolMsg.Role != "tool" || !strings.Contains(toolMsg.Content, "invoices-core") {
		t.Fatalf("tool result %+v", toolMsg)
	}
	// Second identical question comes from the cache without calling the model.
	calls := p.i
	events = nil
	agent.Run(context.Background(), w, AgentRequest{Message: "¿qué se rompe si renombro el campo 7 de invoice.proto", Context: ScreenContext{View: "topology"}}, func(e Event) { events = append(events, e) })
	if p.i != calls || !events[len(events)-1].Cached {
		t.Fatal("expected cached answer")
	}
}

func TestAgentUnverifiedWithoutCitations(t *testing.T) {
	w := testWorkspace(t)
	agent := &Agent{Sel: NewSelectorWith(&scripted{turns: []Reply{{Text: "Creo que sí."}}})}
	var last Event
	agent.Run(context.Background(), w, AgentRequest{Message: "hola"}, func(e Event) { last = e })
	if last.Verified == nil || *last.Verified {
		t.Fatal("answer without citations must be unverified")
	}
}

func TestAgentDisabled(t *testing.T) {
	w := testWorkspace(t)
	agent := &Agent{Sel: NewSelectorWith()}
	var last Event
	agent.Run(context.Background(), w, AgentRequest{Message: "hola"}, func(e Event) { last = e })
	if last.Type != "error" {
		t.Fatalf("%+v", last)
	}
}

func TestToolsReadFileCap(t *testing.T) {
	w := testWorkspace(t)
	tools := &Tools{W: w}
	out, _ := tools.Run("read_file", json.RawMessage(`{"repo":"invoices-core","path":"InvoiceService.java","start":1,"end":1000}`))
	if !strings.Contains(out, "InvoiceService.java líneas 1-") {
		t.Fatal(out)
	}
	if n := strings.Count(out, "\n"); n > MaxReadLines+1 {
		t.Fatalf("read %d lines", n)
	}
	w.Allowed = map[string]bool{"web-portal": true}
	out, _ = tools.Run("read_file", json.RawMessage(`{"repo":"invoices-core","path":"InvoiceService.java"}`))
	if !strings.Contains(out, "no tengo acceso") {
		t.Fatal("read a repo outside the allowed set")
	}
}

func TestRuleTroubleshooting(t *testing.T) {
	w := testWorkspace(t)
	d := Troubleshoot(context.Background(), NewSelectorWith(), nil, w, "Las facturas quedan en Emitida pero nunca se cobran.", nil)
	if d.FlowID != "createinvoice" || d.GeneratedBy != "reglas" {
		t.Fatalf("flow %s by %s", d.FlowID, d.GeneratedBy)
	}
	if len(d.Hypotheses) == 0 || !strings.Contains(d.Hypotheses[0].Title, "billing-service no está consumiendo factura.emitida") {
		t.Fatalf("%+v", d.Hypotheses)
	}
	if !strings.Contains(d.Hypotheses[0].Verify, "--group billing-service") {
		t.Fatal(d.Hypotheses[0].Verify)
	}
}

func TestParseAgyOutput(t *testing.T) {
	got, err := ParseAgyOutput([]byte(`{"conversation_id":"x","status":"SUCCESS","response":"{\"ok\":true}\n","num_turns":1}`))
	if err != nil || strings.TrimSpace(got) != `{"ok":true}` {
		t.Fatalf("%q %v", got, err)
	}
	if _, err := ParseAgyOutput([]byte(`{"status":"ERROR","error":"quota"}`)); err == nil {
		t.Fatal("expected error")
	}
	r := parseProtoReply("```json\n{\"action\":\"tool\",\"tool\":\"find_symbol\",\"args\":{\"name\":\"Invoice\"}}\n```", 3)
	if len(r.ToolCalls) != 1 || r.ToolCalls[0].Name != "find_symbol" {
		t.Fatalf("%+v", r)
	}
}

func TestToolGetDataModelAndTableHighlight(t *testing.T) {
	w := testWorkspace(t)
	tools := &Tools{W: w}
	list, _ := tools.Run("get_data_model", json.RawMessage(`{}`))
	if !strings.Contains(list, "postgres:customers") || !strings.Contains(list, "highlight_nodes") {
		t.Fatalf("lista: %s", list)
	}
	detail, _ := tools.Run("get_data_model", json.RawMessage(`{"table":"customers"}`))
	for _, want := range []string{"columna email", "SENSIBLE:pii", "V1__init.sql", "relación postgres:invoices.customer_id"} {
		if !strings.Contains(detail, want) {
			t.Errorf("detalle sin %q:\n%s", want, detail)
		}
	}
	inv, _ := tools.Run("get_data_model", json.RawMessage(`{"table":"invoices"}`))
	if !strings.Contains(inv, "shared-write") || !strings.Contains(inv, "[billing-service/Handlers/ChargeHandler.cs:37]") {
		t.Errorf("invoices:\n%s", inv)
	}
	res, _ := tools.Run("highlight_nodes", json.RawMessage(`{"ids":["postgres:invoices","postgres:nope"],"role":"affected"}`))
	if !strings.Contains(res, "1 nodos") {
		t.Fatalf("highlight: %s", res)
	}
	// A user who cannot see invoices-core does not see the tables only it declares.
	w.Allowed = map[string]bool{"ml-scoring": true}
	res, _ = tools.Run("highlight_nodes", json.RawMessage(`{"ids":["postgres:invoice_lines","postgres:scores"],"role":"affected"}`))
	if !strings.Contains(res, "1 nodos") {
		t.Fatalf("highlight filtrado: %s", res)
	}
}

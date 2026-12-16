package ai

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/analysis/summary"
)

func gatewayCard(t *testing.T, w *Workspace) summary.Card {
	t.Helper()
	for _, c := range SummaryCards(w) {
		if c.Repo == "api-gateway" {
			return c
		}
	}
	t.Fatal("no card for api-gateway")
	return summary.Card{}
}

func TestGenerateSummaryValidatesCitations(t *testing.T) {
	w := testWorkspace(t)
	c := gatewayCard(t, w)
	payload := `{
		"headline": "api-gateway es la puerta de entrada HTTP del sistema de facturación [api-gateway/cmd/gateway/main.go:10].",
		"what_it_does": ["Recibe las peticiones de los clientes y las reenvía a los servicios internos [api-gateway/cmd/gateway/main.go:12]. Además cobra en efectivo.", "Valida tokens [api-gateway/internal/inventado.go:3]."],
		"how_it_works": ["Arranca en main.go [cmd/gateway/main.go:5].", "Usa otro repo [billing-service/Program.cs:1]."],
		"main_capabilities": ["Publica rutas de facturas [api-gateway/internal/routes/admin.go:9999].", "Autentica [api-gateway/internal/middleware/auth.go:3]."],
		"tech": "Go · chi [api-gateway/go.mod:1]",
		"start_reading": [{"path": "api-gateway/cmd/gateway/main.go", "why": "Arranque."}, {"path": "no/existe.go", "why": "x"}],
		"glossary": [{"term": "Gateway", "meaning": "Punto único de entrada [api-gateway/cmd/gateway/main.go:3]."}, {"term": "Fantasma", "meaning": "Algo sin cita."}]
	}`
	p := &jsonProvider{payload: payload}
	cache := memCache{}
	s, err := GenerateSummary(context.Background(), NewSelectorWith(p), cache, w, c, false)
	if err != nil {
		t.Fatal(err)
	}
	if !s.Headline.Verified || len(s.Headline.Citations) != 1 || s.Provider != "fake" || s.GeneratedAt.IsZero() {
		t.Errorf("headline: %+v", s.Headline)
	}
	// "Además cobra en efectivo." has no citation: split and flagged.
	if len(s.WhatItDoes) != 3 || !s.WhatItDoes[0].Verified || s.WhatItDoes[1].Verified || s.WhatItDoes[1].Text != "Además cobra en efectivo." {
		t.Errorf("what_it_does: %+v", s.WhatItDoes)
	}
	// An invented file is removed and the sentence flagged.
	if s.WhatItDoes[2].Verified || strings.Contains(s.WhatItDoes[2].Text, "inventado") || s.WhatItDoes[2].Text != "Valida tokens." {
		t.Errorf("invented citation kept: %+v", s.WhatItDoes[2])
	}
	// A citation without the repo resolves to the summarized repo; other repos are not quoted.
	if !s.HowItWorks[0].Verified || !strings.Contains(s.HowItWorks[0].Text, "[api-gateway/cmd/gateway/main.go:5]") {
		t.Errorf("repo-less citation: %+v", s.HowItWorks[0])
	}
	if s.HowItWorks[1].Verified || strings.Contains(s.HowItWorks[1].Text, "billing-service") {
		t.Errorf("citation to another repo kept: %+v", s.HowItWorks[1])
	}
	// A line past the end of the file is not valid.
	if s.Capabilities[0].Verified || !s.Capabilities[1].Verified {
		t.Errorf("capabilities: %+v", s.Capabilities)
	}
	if s.Tech != "Go · chi" {
		t.Errorf("tech = %q", s.Tech)
	}
	if len(s.StartReading) != 1 || s.StartReading[0].Path != "cmd/gateway/main.go" {
		t.Errorf("start_reading: %+v", s.StartReading)
	}
	if len(s.Glossary) != 2 || !s.Glossary[0].Verified || s.Glossary[1].Verified {
		t.Errorf("glossary: %+v", s.Glossary)
	}
	// 5 verified of 10 sentences.
	if s.VerifiedRatio != 0.5 || s.Dropped != 4 {
		t.Errorf("ratio %.2f dropped %d", s.VerifiedRatio, s.Dropped)
	}
	// Prompt: card, numbered excerpts, never the whole repo.
	for _, want := range []string{"# Ficha del repo api-gateway", "Tipo: Servicio backend", "líneas numeradas", "El repo no tiene README", "[api-gateway/"} {
		if !strings.Contains(p.prompt, want) {
			t.Errorf("prompt lacks %q", want)
		}
	}
	if n := strings.Count(p.prompt, "\n## api-gateway/"); n == 0 || n > SummaryMaxExcerpts {
		t.Errorf("%d excerpts", n)
	}
	// Cached by repo and commit.
	got := LoadSummary(context.Background(), cache, c.Repo, c.CommitSHA)
	if got == nil || got.Headline.Text != s.Headline.Text {
		t.Fatalf("cache: %+v", got)
	}
	again, err := GenerateSummary(context.Background(), NewSelectorWith(), cache, w, c, false)
	if err != nil || again.Headline.Text != s.Headline.Text {
		t.Errorf("cached summary not reused: %v", err)
	}
	if _, err := GenerateSummary(context.Background(), NewSelectorWith(), cache, w, c, true); !errors.Is(err, ErrDisabled) {
		t.Errorf("forced without AI: %v", err)
	}
}

func TestSplitSentences(t *testing.T) {
	got := splitSentences("Hace A, p. ej. B [r/a.go:1]. Luego `x.Y` hace C. [r/b.go:2] ¿Y D? Sí.")
	want := []string{"Hace A, p. ej. B [r/a.go:1].", "Luego `x.Y` hace C. [r/b.go:2]", "¿Y D?", "Sí."}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got %q", got)
	}
}

func TestRepoSummaryTool(t *testing.T) {
	w := testWorkspace(t)
	tl := &Tools{W: w}
	out, label := tl.Run("get_repo_summary", []byte(`{"repo":"api-gateway"}`))
	if !strings.Contains(out, "## api-gateway") || !strings.Contains(out, "resumen determinista") || !strings.Contains(out, "[api-gateway/") || label != "get_repo_summary · api-gateway" {
		t.Errorf("tool: %s\n%s", label, out)
	}
	w.Allowed = map[string]bool{"billing-service": true}
	if out, _ := tl.Run("get_repo_summary", []byte(`{"repo":"api-gateway"}`)); !strings.Contains(out, "no encuentro") {
		t.Errorf("hidden repo summarized: %s", out)
	}
}

package ai

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestSettingsValidate(t *testing.T) {
	ok := Settings{Order: []string{"lmstudio", "agy"}, AgyModel: "gemini-4-neon-high", AgyEffort: "low", AgyTimeoutSec: 180,
		LMStudioURL: "http://192.168.1.20:1234", LMStudioModel: "qwen/qwen3.8-27b", AnthropicModel: "claude-sonnet-5-5"}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	bad := map[string]Settings{
		"proveedor desconocido": {Order: []string{"copilot"}},
		"repetido":              {Order: []string{"agy", "agy"}},
		"modelo como flag":      {AgyModel: "--dangerously-skip-permissions"},
		"modelo con espacios":   {LMStudioModel: "a b"},
		"esfuerzo":              {AgyEffort: "max; rm -rf"},
		"timeout":               {AgyTimeoutSec: 5},
		"url javascript":        {LMStudioURL: "javascript:alert(1)"},
		"url file":              {LMStudioURL: "file:///etc/passwd"},
		"url con credenciales":  {LMStudioURL: "http://user:pass@host:1234"},
		"url con query":         {LMStudioURL: "http://host:1234/?x=1"},
	}
	for name, s := range bad {
		if s.Validate() == nil {
			t.Errorf("%s: debería fallar", name)
		}
	}
}

func TestSettingsApplyAndFrom(t *testing.T) {
	base := Config{Provider: "auto", AgyBin: "agy", LMStudioURL: "http://localhost:1234", AnthropicKey: "env-key", AnthropicModel: "claude-sonnet-5-5", AgyTimeout: 3 * time.Minute}
	if got := SettingsFrom(base).Order; strings.Join(got, ",") != "agy,lmstudio,ollama,codex,anthropic" {
		t.Fatalf("orden por defecto %v", got)
	}
	if got := SettingsFrom(Config{Provider: "none"}).Order; len(got) != 0 {
		t.Fatalf("none: %v", got)
	}
	c := Settings{Order: []string{"anthropic"}, AnthropicModel: "claude-opus-5-5", AgyTimeoutSec: 60}.Apply(base, Keys{})
	if c.AnthropicKey != "env-key" || c.AnthropicModel != "claude-opus-5-5" || c.AgyTimeout != time.Minute || c.AgyBin != "agy" {
		t.Fatalf("apply: %+v", c)
	}
	if c := (Settings{Order: []string{"anthropic"}}).Apply(base, Keys{Anthropic: "ui-key"}); c.AnthropicKey != "ui-key" {
		t.Fatal("la clave de la UI debe reemplazar a la del entorno")
	}
	if ps := buildProviders(Settings{Order: []string{}}.Apply(base, Keys{})); len(ps) != 0 {
		t.Fatalf("sin proveedores habilitados la IA queda apagada: %d", len(ps))
	}
}

// The selector follows its source: a saved change reorders the providers in
// every process without a restart.
func TestSelectorFollowsSource(t *testing.T) {
	cfg := Config{AgyBin: "/no/existe/agy", LMStudioURL: "http://127.0.0.1:1", Order: []string{"lmstudio", "agy"}}
	version := "v1"
	sel := NewSelector(Config{Provider: "none"})
	sel.SetSource(func(context.Context) (Config, string, error) { return cfg, version, nil }, time.Hour)
	if err := sel.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	names := func() string {
		var n []string
		for _, c := range sel.Status(context.Background()).Checked {
			n = append(n, c.Name)
		}
		return strings.Join(n, ",")
	}
	if got := names(); got != "lmstudio,agy" {
		t.Fatalf("orden %q", got)
	}
	cfg.Order, version = []string{"anthropic"}, "v2"
	if err := sel.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	st := sel.Status(context.Background())
	if got := names(); got != "anthropic" || st.Enabled {
		t.Fatalf("tras el cambio: %q enabled=%v", got, st.Enabled)
	}
}

func TestParseAgyModels(t *testing.T) {
	out := "Fetching available models...\ngemini-4-neon-high\tGemini 4 Neon (High)\nclaude-opus-5-5-low\tClaude Opus 5.5 (Low)\n\n"
	ms := ParseAgyModels(out)
	if len(ms) != 2 || ms[0].ID != "gemini-4-neon-high" || ms[1].Label != "Claude Opus 5.5 (Low)" {
		t.Fatalf("%+v", ms)
	}
}

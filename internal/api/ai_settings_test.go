package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/api"
)

const fakeKey = "sk-ant-api03-PRUEBA-0123456789abcdefghijklmnop"

type aiSettingsResp struct {
	CanEdit  bool   `json:"can_edit"`
	Source   string `json:"source"`
	Settings struct {
		Order          []string `json:"order"`
		AnthropicModel string   `json:"anthropic_model"`
	} `json:"settings"`
	AnthropicKey struct {
		Set    bool   `json:"set"`
		Source string `json:"source"`
	} `json:"anthropic_key"`
	UpdatedBy string `json:"updated_by"`
	Status    struct {
		Enabled  bool   `json:"enabled"`
		Provider string `json:"provider"`
		Model    string `json:"model"`
	} `json:"status"`
}

// The AI is configured from the UI: saved settings take effect at once, the
// Anthropic key is stored sealed and never returned, and only admins write.
func TestAISettingsFromUI(t *testing.T) {
	c := setup(t)
	t.Cleanup(func() { _ = c.srv.Store.ResetAISettings(context.Background()) })
	_ = c.srv.Store.ResetAISettings(context.Background())
	if code, b := c.do(http.MethodPost, "/api/auth/dev", ""); code != 200 {
		t.Fatalf("login %d %s", code, b)
	}
	var r aiSettingsResp
	c.json("/api/ai/settings", &r)
	if !r.CanEdit || r.Source != "env" || len(r.Settings.Order) != 0 || r.Status.Enabled {
		t.Fatalf("inicial: %+v", r)
	}

	// Invalid settings are rejected and nothing is stored.
	for _, body := range []string{
		`{"settings":{"order":["copilot"]}}`,
		`{"settings":{"order":["agy"],"agy_model":"--dangerously-skip-permissions"}}`,
		`{"settings":{"order":["lmstudio"],"lmstudio_url":"file:///etc/passwd"}}`,
		`{"settings":{"order":["anthropic"]},"anthropic_key":"corta"}`,
	} {
		if code, b := c.do(http.MethodPut, "/api/ai/settings", body); code != 400 {
			t.Errorf("%s → %d %s", body, code, b)
		}
	}

	// Save: Anthropic first with a key typed in the UI.
	code, b := c.do(http.MethodPut, "/api/ai/settings", `{"settings":{"order":["anthropic","lmstudio"],"anthropic_model":"claude-opus-5-5"},"anthropic_key":"`+fakeKey+`"}`)
	if code != 200 {
		t.Fatalf("guardar %d %s", code, b)
	}
	if bytes.Contains(b, []byte(fakeKey)) || bytes.Contains(b, []byte("PRUEBA")) {
		t.Fatal("la respuesta contiene la clave")
	}
	_ = json.Unmarshal(b, &r)
	if r.Source != "ui" || !r.AnthropicKey.Set || r.AnthropicKey.Source != "ui" || r.UpdatedBy == "" {
		t.Fatalf("guardado: %+v", r)
	}
	// Applied without a restart: the selector now answers with Anthropic.
	if !r.Status.Enabled || r.Status.Provider != "anthropic" || r.Status.Model != "claude-opus-5-5" {
		t.Fatalf("estado: %+v", r.Status)
	}
	// Sealed at rest.
	row, ok, err := c.srv.Store.GetAISettings(context.Background())
	if err != nil || !ok || len(row.AnthropicKey) == 0 || bytes.Contains(row.AnthropicKey, []byte("PRUEBA")) {
		t.Fatalf("en la base: ok=%v err=%v", ok, err)
	}

	// Saving without a key keeps the stored one; clear removes it.
	if code, b := c.do(http.MethodPut, "/api/ai/settings", `{"settings":{"order":["anthropic"]}}`); code != 200 || !strings.Contains(string(b), `"set":true`) {
		t.Fatalf("mantener clave: %d %s", code, b)
	}
	if code, b := c.do(http.MethodPut, "/api/ai/settings", `{"settings":{"order":["anthropic"]},"clear_anthropic_key":true}`); code != 200 || strings.Contains(string(b), `"set":true`) {
		t.Fatalf("borrar clave: %d %s", code, b)
	}

	// The Ollama Cloud key follows the same path: sealed apart, never returned,
	// and independent of the Anthropic one.
	ollamaKey := "0123456789abcdef.OLLAMA-PRUEBA-0123456789"
	code, b = c.do(http.MethodPut, "/api/ai/settings", `{"settings":{"order":["ollama"],"ollama_model":"gpt-oss:120b"},"ollama_key":"`+ollamaKey+`"}`)
	if code != 200 || bytes.Contains(b, []byte("OLLAMA-PRUEBA")) || !strings.Contains(string(b), `"ollama_key":{"set":true,"source":"ui"}`) {
		t.Fatalf("clave de Ollama: %d %s", code, b)
	}
	row, _, _ = c.srv.Store.GetAISettings(context.Background())
	if len(row.OllamaKey) == 0 || bytes.Contains(row.OllamaKey, []byte("OLLAMA-PRUEBA")) || len(row.AnthropicKey) != 0 {
		t.Fatal("la clave de Ollama no quedó cifrada aparte")
	}
	if cfg, _, _, keys, _ := c.srv.CurrentAIForTest(context.Background()); cfg.OllamaKey != ollamaKey || keys.Ollama == "" || cfg.OllamaModel != "gpt-oss:120b" {
		t.Fatal("la clave de Ollama no se aplica")
	}

	// The organization's own OpenAI-compatible provider: address and model
	// in the settings, its key sealed apart and never returned.
	corpKey := "corp-token-0123456789-CORP-PRUEBA"
	code, b = c.do(http.MethodPut, "/api/ai/settings", `{"settings":{"order":["openai"],"openai_url":"https://ia.acme.example/v1","openai_model":"corp-large"},"openai_key":"`+corpKey+`"}`)
	if code != 200 || bytes.Contains(b, []byte("CORP-PRUEBA")) || !strings.Contains(string(b), `"openai_key":{"set":true,"source":"ui"}`) {
		t.Fatalf("clave del proveedor de la organización: %d %s", code, b)
	}
	row, _, _ = c.srv.Store.GetAISettings(context.Background())
	if len(row.OpenAIKey) == 0 || bytes.Contains(row.OpenAIKey, []byte("CORP-PRUEBA")) {
		t.Fatal("la clave del proveedor de la organización no quedó cifrada")
	}
	if cfg, _, _, keys, _ := c.srv.CurrentAIForTest(context.Background()); cfg.OpenAIKey != corpKey || keys.OpenAI == "" || cfg.OpenAIURL != "https://ia.acme.example/v1" || cfg.OpenAIModel != "corp-large" {
		t.Fatal("la configuración del proveedor de la organización no se aplica")
	}
	if code, b := c.do(http.MethodPut, "/api/ai/settings", `{"settings":{"order":["openai"],"openai_url":"https://user:pass@ia.acme.example/v1"}}`); code != 400 {
		t.Fatalf("una URL con credenciales debe rechazarse: %d %s", code, b)
	}
	if code, b := c.do(http.MethodPut, "/api/ai/settings", `{"settings":{"order":["openai"],"openai_url":"https://ia.acme.example/v1"},"clear_openai_key":true}`); code != 200 || strings.Contains(string(b), `"openai_key":{"set":true`) {
		t.Fatalf("borrar la clave: %d %s", code, b)
	}

	// Without the admin role: read-only.
	cfg := c.srv.Cfg
	cfg.Env, cfg.DevLogin, cfg.AdminLogins = "production", true, []string{"otra-persona"}
	other := &client{t: t, srv: api.New(cfg, c.srv.Store, c.srv.Sealer, nil)}
	if code, b := other.do(http.MethodPost, "/api/auth/dev", ""); code != 200 {
		t.Fatalf("login 2 %d %s", code, b)
	}
	var ro aiSettingsResp
	other.json("/api/ai/settings", &ro)
	if ro.CanEdit {
		t.Fatal("un no administrador no puede editar")
	}
	for _, m := range [][2]string{{http.MethodPut, "/api/ai/settings"}, {http.MethodDelete, "/api/ai/settings"}, {http.MethodPost, "/api/ai/models"}, {http.MethodPost, "/api/ai/test"}} {
		if code, _ := other.do(m[0], m[1], `{"settings":{"order":[]},"provider":"lmstudio"}`); code != 403 {
			t.Errorf("%s %s → %d, quiero 403", m[0], m[1], code)
		}
	}

	// Reset: back to the environment.
	if code, b := c.do(http.MethodDelete, "/api/ai/settings", ""); code != 200 || !strings.Contains(string(b), `"source":"env"`) {
		t.Fatalf("restablecer: %d %s", code, b)
	}
}

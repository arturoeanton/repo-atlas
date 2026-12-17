package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// gateway is an OpenAI-compatible server as an organization runs it.
type gateway struct {
	mu       sync.Mutex
	paths    []string
	auth     []string
	models   []string // nil: the server does not publish /models
	key      string
	noMaxTok bool // rejects max_tokens and temperature, like some models
	cutShort bool // a limited answer comes without choices
	lastBody map[string]any
}

func (g *gateway) serve(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		defer g.mu.Unlock()
		g.paths = append(g.paths, r.Method+" "+r.URL.Path)
		g.auth = append(g.auth, r.Header.Get("Authorization"))
		if g.key != "" && r.Header.Get("Authorization") != "Bearer "+g.key {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/models"):
			if g.models == nil {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			var data []map[string]string
			for _, m := range g.models {
				data = append(data, map[string]string{"id": m})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
		case strings.HasSuffix(r.URL.Path, "/chat/completions"):
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			g.lastBody = body
			for _, k := range []string{"max_tokens", "temperature"} {
				if _, has := body[k]; has && g.noMaxTok {
					w.WriteHeader(http.StatusBadRequest)
					_, _ = w.Write([]byte(`{"error":{"message":"Unsupported parameter: '` + k + `' is not supported with this model.","code":"invalid_request_body"}}`))
					return
				}
			}
			if n, _ := body["max_tokens"].(float64); n > 0 && g.cutShort {
				_, _ = w.Write([]byte(`{"choices":[],"usage":{"completion_tokens":1}}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"choices": []map[string]any{{"message": map[string]string{"role": "assistant", "content": "OK"}}}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// The base URL is the one an OpenAI SDK takes: the routes hang from it, the
// key travels as a Bearer token, the model is the configured one.
func TestOpenAICompatibleProvider(t *testing.T) {
	g := &gateway{models: []string{"corp-large", "corp-embed-v2", "corp-small"}, key: "corp-token-0123456789"}
	srv := g.serve(t)
	p := NewOpenAI(Config{OpenAIURL: srv.URL + "/llm/v1/", OpenAIKey: g.key, OpenAIModel: "corp-small"})
	if p.Name() != "openai" {
		t.Fatalf("name %q", p.Name())
	}
	if err := p.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if p.Model() != "corp-small" {
		t.Errorf("model %q", p.Model())
	}
	if got := strings.Join(g.paths, ", "); got != "GET /llm/v1/models, POST /llm/v1/chat/completions" {
		t.Errorf("requests: %s", got)
	}
	for _, a := range g.auth {
		if a != "Bearer "+g.key {
			t.Errorf("authorization %q", a)
		}
	}
	if g.lastBody["model"] != "corp-small" {
		t.Errorf("model sent: %v", g.lastBody["model"])
	}
	// The model list leaves embeddings out.
	ms, err := p.Models(context.Background())
	if err != nil || len(ms) != 2 || ms[0].ID != "corp-large" {
		t.Errorf("models %v %v", ms, err)
	}
	// Without a configured model, the first one the server offers.
	if q := NewOpenAI(Config{OpenAIURL: srv.URL + "/llm/v1", OpenAIKey: g.key}); q.Check(context.Background()) != nil || q.Model() != "corp-large" {
		t.Errorf("default model %q", q.Model())
	}
	// A model the server does not have is said, not sent.
	if err := NewOpenAI(Config{OpenAIURL: srv.URL + "/llm/v1", OpenAIKey: g.key, OpenAIModel: "nope"}).Check(context.Background()); err == nil || !strings.Contains(err.Error(), "no tiene el modelo nope") {
		t.Errorf("unknown model: %v", err)
	}
}

// A bare host gets /v1, like the SDKs' default.
func TestOpenAIBareHost(t *testing.T) {
	g := &gateway{models: []string{"m1"}}
	srv := g.serve(t)
	if err := NewOpenAI(Config{OpenAIURL: srv.URL}).Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if g.paths[0] != "GET /v1/models" || g.paths[1] != "POST /v1/chat/completions" {
		t.Errorf("requests: %v", g.paths)
	}
}

// Many gateways do not publish /models and some reject max_tokens: the
// configured model is used and an answer proves it.
func TestOpenAIGatewayWithoutModelList(t *testing.T) {
	g := &gateway{noMaxTok: true}
	srv := g.serve(t)
	p := NewOpenAI(Config{OpenAIURL: srv.URL + "/v1", OpenAIModel: "corp-large"})
	if err := p.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if p.Model() != "corp-large" {
		t.Errorf("model %q", p.Model())
	}
	if ms, err := p.Models(context.Background()); err != nil || len(ms) != 1 || ms[0].ID != "corp-large" {
		t.Errorf("models %v %v", ms, err)
	}
	// With no model configured there is nothing to ask for.
	err := NewOpenAI(Config{OpenAIURL: srv.URL + "/v1"}).Check(context.Background())
	if err == nil || !strings.Contains(err.Error(), "indica el modelo") {
		t.Errorf("no model: %v", err)
	}
}

func TestOpenAIRejectedKeyAndMissingURL(t *testing.T) {
	g := &gateway{models: []string{"m1"}, key: "the-right-key-0123456789"}
	srv := g.serve(t)
	err := NewOpenAI(Config{OpenAIURL: srv.URL + "/v1", OpenAIKey: "a-wrong-key-0123456789", OpenAIModel: "m1"}).Check(context.Background())
	if err == nil || !strings.Contains(err.Error(), "rechazó la clave") {
		t.Errorf("wrong key: %v", err)
	}
	if strings.Contains(err.Error(), "a-wrong-key") {
		t.Error("the key is in the error")
	}
	if err := NewOpenAI(Config{}).Check(context.Background()); err == nil || !strings.Contains(err.Error(), "falta la URL") {
		t.Errorf("no URL: %v", err)
	}
}

// Configured, the organization's provider is the first one tried; not
// configured, it is not a provider at all.
func TestOpenAIComesFirstWhenConfigured(t *testing.T) {
	names := func(c Config) string {
		var out []string
		for _, p := range buildProviders(c) {
			out = append(out, p.Name())
		}
		return strings.Join(out, ",")
	}
	if got := names(Config{Provider: "auto", OpenAIURL: "https://ia.acme.example/v1"}); !strings.HasPrefix(got, "openai,agy,") {
		t.Errorf("configured: %s", got)
	}
	if got := names(Config{Provider: "auto"}); strings.Contains(got, "openai") {
		t.Errorf("not configured: %s", got)
	}
	// Chosen explicitly it stays, to say what it lacks.
	if got := names(Config{Order: []string{"openai"}}); got != "openai" {
		t.Errorf("chosen: %s", got)
	}
}

func TestOpenAIInDefaultSettings(t *testing.T) {
	if got := strings.Join(SettingsFrom(Config{Provider: "auto", OpenAIURL: "https://ia.acme.example/v1"}).Order, ","); !strings.HasPrefix(got, "openai,agy") {
		t.Errorf("configured: %s", got)
	}
	bad := Settings{Order: []string{"openai"}, OpenAIURL: "https://user:pass@ia.acme.example/v1"}
	if bad.Validate() == nil {
		t.Error("a URL with credentials must be rejected")
	}
	c := Settings{Order: []string{"openai"}, OpenAIURL: "https://ia.acme.example/v1", OpenAIModel: "corp-large"}.Apply(Config{OpenAIKey: "env-key"}, Keys{OpenAI: "ui-key"})
	if c.OpenAIURL != "https://ia.acme.example/v1" || c.OpenAIModel != "corp-large" || c.OpenAIKey != "ui-key" {
		t.Errorf("apply: %+v", c)
	}
}

// Opt-in check against a real service: set OPENAI_LIVE_BASE_URL (and
// OPENAI_LIVE_API_KEY, OPENAI_LIVE_MODEL when it needs them).
func TestOpenAILive(t *testing.T) {
	base := os.Getenv("OPENAI_LIVE_BASE_URL")
	if base == "" {
		t.Skip("OPENAI_LIVE_BASE_URL is not set")
	}
	p := NewOpenAI(Config{OpenAIURL: base, OpenAIKey: os.Getenv("OPENAI_LIVE_API_KEY"), OpenAIModel: os.Getenv("OPENAI_LIVE_MODEL")})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := p.Check(ctx); err != nil {
		t.Fatal(err)
	}
	raw, err := p.JSON(ctx, "Respondes solo con JSON.", `Devuelve {"ok": true}.`, map[string]any{"type": "object", "properties": map[string]any{"ok": map[string]any{"type": "boolean"}}, "required": []string{"ok"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("model %s answered %s", p.Model(), raw)
}

// What real servers send: content in parts, a stream nobody asked for, an
// error with status 200, a web page behind a wrong address.
func TestParseCompletionShapes(t *testing.T) {
	ok := map[string]string{
		"string":  `{"choices":[{"message":{"role":"assistant","content":"OK"}}]}`,
		"parts":   `{"choices":[{"message":{"role":"assistant","content":[{"type":"text","text":"O"},{"type":"text","text":"K"}]}}]}`,
		"legacy":  `{"choices":[{"text":"OK"}]}`,
		"stream":  "data: {\"choices\":[{\"delta\":{\"role\":\"assistant\",\"content\":\"O\"}}]}\n\ndata: {\"choices\":[{\"delta\":{\"content\":\"K\"}}]}\n\ndata: [DONE]\n",
		"null+ok": `{"choices":[{"message":{"role":"assistant","content":null,"tool_calls":[{"id":"1","type":"function","function":{"name":"OK","arguments":"{}"}}]}}]}`,
	}
	for name, body := range ok {
		m, err := parseCompletion([]byte(body), "application/json")
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if m.Content != "OK" && (len(m.ToolCalls) != 1 || m.ToolCalls[0].Function.Name != "OK") {
			t.Errorf("%s: %+v", name, m)
		}
	}
	// Tool calls arrive in pieces in a stream.
	m, err := parseCompletion([]byte("data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"c1\",\"function\":{\"name\":\"buscar\",\"arguments\":\"{\\\"q\\\":\"}}]}}]}\ndata: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":\"\\\"x\\\"}\"}}]}}]}\n"), "text/event-stream")
	if err != nil || len(m.ToolCalls) != 1 || m.ToolCalls[0].ID != "c1" || m.ToolCalls[0].Function.Arguments != `{"q":"x"}` {
		t.Errorf("stream tool call: %+v %v", m, err)
	}
	bad := map[string][2]string{
		"html":       {`<!doctype html><html><body>Login</body></html>`, "página web"},
		"error 200":  {`{"error":{"message":"model not allowed for this team"}}`, "model not allowed for this team"},
		"other api":  {`{"output":[{"content":"x"}]}`, "sin «choices»"},
		"empty body": {``, "cuerpo vacío"},
	}
	for name, c := range bad {
		if _, err := parseCompletion([]byte(c[0]), ""); err == nil || !strings.Contains(err.Error(), c[1]) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A model that takes neither temperature nor max_tokens still answers: the
// parameters the server names are left out. And a check cut by its limit
// (no choices) is an answer from the server.
func TestOpenAIDropsUnsupportedParameters(t *testing.T) {
	g := &gateway{noMaxTok: true, models: []string{"luna"}}
	srv := g.serve(t)
	p := NewOpenAI(Config{OpenAIURL: srv.URL + "/v1", OpenAIModel: "luna"})
	m, err := p.complete(context.Background(), map[string]any{"messages": []oaiMsg{{Role: "user", Content: "hola"}}, "temperature": 0.2, "max_tokens": 100})
	if err != nil || m.Content != "OK" {
		t.Fatalf("%+v %v", m, err)
	}
	if _, has := g.lastBody["temperature"]; has {
		t.Error("temperature was sent again")
	}
	g2 := &gateway{cutShort: true, models: []string{"m"}}
	if err := NewOpenAI(Config{OpenAIURL: g2.serve(t).URL + "/v1", OpenAIModel: "m"}).Check(context.Background()); err != nil {
		t.Errorf("check: %v", err)
	}
}

package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// LMStudio talks to an OpenAI-compatible chat server: LM Studio (default
// http://localhost:1234) or Ollama (local http://localhost:11434, or Ollama
// Cloud at https://ollama.com with an API key). It uses native tool calling
// and falls back to the JSON protocol when the model ignores tools.
type LMStudio struct {
	kind       string // lmstudio | ollama | openai
	url, model string
	v1         string // prefix of the OpenAI routes under url: "/v1", or "" when url already is the OpenAI base
	key        string // Bearer token (Ollama Cloud, the organization's provider); never logged
	http       *http.Client
	mu         sync.Mutex
	resolved   string
	keyOK      time.Time // Ollama Cloud: the key answered a request until then
}

// NewLMStudio configures the LM Studio provider.
func NewLMStudio(c Config) *LMStudio {
	u := c.LMStudioURL
	if u == "" {
		u = "http://localhost:1234"
	}
	return &LMStudio{kind: "lmstudio", url: strings.TrimRight(u, "/"), v1: "/v1", model: c.LMStudioModel, http: &http.Client{Timeout: 5 * time.Minute}}
}

// OllamaCloudURL is Ollama's hosted API.
const OllamaCloudURL = "https://ollama.com"

// NewOllama configures the Ollama provider: Ollama Cloud when there is a key
// and no URL, the local server otherwise.
func NewOllama(c Config) *LMStudio {
	u := c.OllamaURL
	if u == "" {
		u = "http://localhost:11434"
		if c.OllamaKey != "" {
			u = OllamaCloudURL
		}
	}
	return &LMStudio{kind: "ollama", url: strings.TrimRight(u, "/"), v1: "/v1", model: c.OllamaModel, key: c.OllamaKey, http: &http.Client{Timeout: 5 * time.Minute}}
}

// OpenAILabel names the generic provider in messages.
const OpenAILabel = "el proveedor compatible con OpenAI"

// NewOpenAI configures a generic OpenAI-compatible provider: the AI
// service an organization runs for itself (a gateway in front of its
// models), or any server that speaks the OpenAI chat API. The URL is the
// base the OpenAI SDKs take («https://ia.example.com/v1»): the routes
// /chat/completions and /models hang from it. A bare host gets /v1.
func NewOpenAI(c Config) *LMStudio {
	u := strings.TrimRight(strings.TrimSpace(c.OpenAIURL), "/")
	v1 := ""
	if i := strings.Index(u, "://"); i >= 0 && !strings.Contains(u[i+3:], "/") {
		v1 = "/v1" // https://ia.example.com
	}
	return &LMStudio{kind: "openai", url: u, v1: v1, model: c.OpenAIModel, key: c.OpenAIKey, http: &http.Client{Timeout: 5 * time.Minute}}
}

// IsOllamaCloud tells whether a base URL is Ollama's hosted API.
func IsOllamaCloud(u string) bool {
	return strings.HasPrefix(strings.TrimRight(u, "/"), OllamaCloudURL) || strings.HasPrefix(u, "https://www.ollama.com")
}

func (l *LMStudio) label() string {
	if l.kind == "openai" {
		return OpenAILabel
	}
	if l.kind == "ollama" {
		if IsOllamaCloud(l.url) {
			return "Ollama Cloud"
		}
		return "Ollama"
	}
	return "LM Studio"
}

func (l *LMStudio) Name() string { return l.kind }
func (l *LMStudio) Model() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.resolved != "" {
		return l.resolved
	}
	return l.model
}

// Check finds a usable model: LMSTUDIO_MODEL, or the first loaded LLM.
// On Ollama Cloud the model list is public, so a one-token request proves
// the key (remembered for 10 minutes).
func (l *LMStudio) Check(ctx context.Context) error {
	m, err := l.pickModel(ctx)
	if err != nil {
		return err
	}
	l.mu.Lock()
	l.resolved = m
	fresh := time.Now().Before(l.keyOK)
	l.mu.Unlock()
	// A hosted service is proven by an answer, not by its model list
	// (public on Ollama Cloud, often absent on a company gateway).
	if l.kind == "lmstudio" || l.kind == "ollama" && !IsOllamaCloud(l.url) || fresh {
		return nil
	}
	if _, err := l.complete(ctx, map[string]any{"messages": []oaiMsg{{Role: "user", Content: "OK"}}, "max_tokens": 1}); err != nil {
		// Some servers reject «max_tokens» (newer models take
		// max_completion_tokens): the question is whether it answers.
		if l.kind != "openai" || !strings.Contains(err.Error(), "HTTP 400") {
			return err
		}
		if _, err := l.complete(ctx, map[string]any{"messages": []oaiMsg{{Role: "user", Content: "OK"}}}); err != nil {
			return err
		}
	}
	l.mu.Lock()
	l.keyOK = time.Now().Add(10 * time.Minute)
	l.mu.Unlock()
	return nil
}

func (l *LMStudio) pickModel(ctx context.Context) (string, error) {
	if l.kind == "ollama" {
		return l.pickOllama(ctx)
	}
	if l.kind == "openai" {
		return l.pickOpenAI(ctx)
	}
	// LM Studio's native API tells which models are loaded.
	var native struct {
		Data []struct {
			ID    string `json:"id"`
			Type  string `json:"type"`
			State string `json:"state"`
		} `json:"data"`
	}
	if err := l.get(ctx, "/api/v0/models", &native); err == nil {
		var loaded, any []string
		for _, m := range native.Data {
			if m.Type == "embeddings" {
				continue
			}
			if l.model != "" && m.ID == l.model {
				return m.ID, nil
			}
			if m.State == "loaded" {
				loaded = append(loaded, m.ID)
			}
			any = append(any, m.ID)
		}
		if l.model != "" {
			return "", fmt.Errorf("LM Studio no tiene el modelo %s", l.model)
		}
		if len(loaded) > 0 {
			return loaded[0], nil
		}
		if len(any) > 0 {
			return "", errors.New("LM Studio no tiene ningún modelo cargado")
		}
		return "", errors.New("LM Studio no tiene modelos")
	}
	var oai struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := l.get(ctx, l.v1+"/models", &oai); err != nil {
		return "", fmt.Errorf("LM Studio no responde en %s", l.url)
	}
	for _, m := range oai.Data {
		if l.model == "" || m.ID == l.model {
			if !strings.Contains(m.ID, "embed") {
				return m.ID, nil
			}
		}
	}
	return "", errors.New("LM Studio no tiene un modelo de chat disponible")
}

// pickOpenAI: the configured model, checked against the server's list when
// it has one (many gateways do not publish /models: the configured model
// is then taken as it is, and the first request proves it).
func (l *LMStudio) pickOpenAI(ctx context.Context) (string, error) {
	if l.url == "" {
		return "", errors.New("falta la URL del proveedor compatible con OpenAI" + " (Configuración de IA u OPENAI_BASE_URL)")
	}
	ms, err := l.ollamaModels(ctx)
	if err != nil {
		if l.model != "" && !strings.Contains(err.Error(), "rechazó la clave") {
			return l.model, nil
		}
		if l.model == "" && !strings.Contains(err.Error(), "rechazó la clave") {
			return "", fmt.Errorf("%s no publica su lista de modelos: indica el modelo (Configuración de IA u OPENAI_MODEL)", l.label())
		}
		return "", err
	}
	for _, m := range ms {
		if l.model == "" || m.ID == l.model {
			return m.ID, nil
		}
	}
	if l.model != "" {
		return "", fmt.Errorf("%s no tiene el modelo %s", l.label(), l.model)
	}
	return "", fmt.Errorf("%s no tiene modelos", l.label())
}

// pickOllama: OLLAMA_MODEL when the server has it, else the first model.
func (l *LMStudio) pickOllama(ctx context.Context) (string, error) {
	if IsOllamaCloud(l.url) && l.key == "" {
		return "", errors.New("falta la clave de Ollama Cloud (Configuración de IA u OLLAMA_API_KEY)")
	}
	ms, err := l.ollamaModels(ctx)
	if err != nil {
		return "", err
	}
	for _, m := range ms {
		if l.model == "" || m.ID == l.model {
			return m.ID, nil
		}
	}
	if l.model != "" {
		return "", fmt.Errorf("%s no tiene el modelo %s", l.label(), l.model)
	}
	return "", fmt.Errorf("%s no tiene modelos", l.label())
}

// ollamaModels lists Ollama's models: the OpenAI-compatible /v1/models,
// else the native /api/tags.
func (l *LMStudio) ollamaModels(ctx context.Context) ([]ModelInfo, error) {
	var oai struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	var out []ModelInfo
	err := l.get(ctx, l.v1+"/models", &oai)
	if err == nil {
		for _, m := range oai.Data {
			if m.ID != "" && !strings.Contains(m.ID, "embed") {
				out = append(out, ModelInfo{ID: m.ID})
			}
		}
		return sortModels(out), nil
	}
	if errors.Is(err, errUnauthorized) {
		return nil, fmt.Errorf("%s rechazó la clave", l.label())
	}
	if l.kind == "openai" {
		return nil, fmt.Errorf("%s no responde en %s", l.label(), l.url)
	}
	var tags struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := l.get(ctx, "/api/tags", &tags); err != nil {
		if errors.Is(err, errUnauthorized) {
			return nil, fmt.Errorf("%s rechazó la clave", l.label())
		}
		return nil, fmt.Errorf("%s no responde en %s", l.label(), l.url)
	}
	for _, m := range tags.Models {
		if m.Name != "" && !strings.Contains(m.Name, "embed") {
			out = append(out, ModelInfo{ID: m.Name})
		}
	}
	return sortModels(out), nil
}

// sortModels orders by id: Ollama's listing order changes between calls,
// and the default model must not.
func sortModels(ms []ModelInfo) []ModelInfo {
	sort.Slice(ms, func(i, j int) bool { return ms[i].ID < ms[j].ID })
	return ms
}

var errUnauthorized = errors.New("no autorizado")

func (l *LMStudio) auth(req *http.Request) {
	if l.key != "" {
		req.Header.Set("Authorization", "Bearer "+l.key)
	}
}

func (l *LMStudio) get(ctx context.Context, path string, out any) error {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, l.url+path, nil)
	l.auth(req)
	resp, err := l.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return errUnauthorized
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out)
}

type oaiMsg struct {
	Role       string        `json:"role"`
	Content    string        `json:"content"`
	ToolCalls  []oaiToolCall `json:"tool_calls,omitempty"`
	ToolCallID string        `json:"tool_call_id,omitempty"`
	Name       string        `json:"name,omitempty"`
}

type oaiToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

func (l *LMStudio) complete(ctx context.Context, body map[string]any) (oaiMsg, error) {
	if l.Model() == "" {
		if err := l.Check(ctx); err != nil {
			return oaiMsg{}, err
		}
	}
	body["model"] = l.Model()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, l.url+l.v1+"/chat/completions", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	l.auth(req)
	resp, err := l.http.Do(req)
	if err != nil {
		return oaiMsg{}, fmt.Errorf("%s: %w", l.label(), err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return oaiMsg{}, fmt.Errorf("%s rechazó la clave (HTTP %d)", l.label(), resp.StatusCode)
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return oaiMsg{}, fmt.Errorf("%s: límite de uso alcanzado, prueba más tarde", l.label())
	}
	if resp.StatusCode != http.StatusOK {
		return oaiMsg{}, fmt.Errorf("%s HTTP %d: %s", l.label(), resp.StatusCode, trunc(firstLine(string(data)), 300))
	}
	var out struct {
		Choices []struct {
			Message oaiMsg `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(data, &out); err != nil || len(out.Choices) == 0 {
		return oaiMsg{}, fmt.Errorf("%s devolvió una respuesta vacía", l.label())
	}
	m := out.Choices[0].Message
	m.Content = stripThinking(m.Content)
	return m, nil
}

// stripThinking removes <think>…</think> blocks some local models emit.
func stripThinking(s string) string {
	for {
		i := strings.Index(s, "<think>")
		if i < 0 {
			break
		}
		j := strings.Index(s[i:], "</think>")
		if j < 0 {
			s = s[:i]
			break
		}
		s = s[:i] + s[i+j+len("</think>"):]
	}
	return strings.TrimSpace(s)
}

func (l *LMStudio) Chat(ctx context.Context, system string, msgs []Message, tools []ToolDef) (Reply, error) {
	om := []oaiMsg{{Role: "system", Content: system}}
	for _, m := range msgs {
		x := oaiMsg{Role: m.Role, Content: m.Content, ToolCallID: m.ToolCallID, Name: m.Name}
		for _, tc := range m.ToolCalls {
			c := oaiToolCall{ID: tc.ID, Type: "function"}
			c.Function.Name, c.Function.Arguments = tc.Name, string(orEmptyObj(tc.Args))
			x.ToolCalls = append(x.ToolCalls, c)
		}
		om = append(om, x)
	}
	body := map[string]any{"messages": om, "temperature": 0.2}
	if len(tools) > 0 {
		var ts []map[string]any
		for _, t := range tools {
			ts = append(ts, map[string]any{"type": "function", "function": map[string]any{"name": t.Name, "description": t.Description, "parameters": t.Parameters}})
		}
		body["tools"] = ts
	}
	m, err := l.complete(ctx, body)
	if err != nil {
		return Reply{}, err
	}
	r := Reply{Text: m.Content}
	for _, tc := range m.ToolCalls {
		r.ToolCalls = append(r.ToolCalls, ToolCall{ID: tc.ID, Name: tc.Function.Name, Args: json.RawMessage(orDefault(tc.Function.Arguments, "{}"))})
	}
	// Models without native tool calling may still answer with the JSON protocol.
	if len(r.ToolCalls) == 0 && len(tools) > 0 && strings.Contains(r.Text, `"action"`) {
		return parseProtoReply(r.Text, len(msgs)), nil
	}
	return r, nil
}

func orDefault(s, d string) string {
	if strings.TrimSpace(s) == "" {
		return d
	}
	return s
}

func (l *LMStudio) JSON(ctx context.Context, system, prompt string, schema map[string]any) (json.RawMessage, error) {
	body := map[string]any{
		"messages":    []oaiMsg{{Role: "system", Content: system}, {Role: "user", Content: prompt + "\n\nResponde solo con el objeto JSON."}},
		"temperature": 0.2,
	}
	if schema != nil {
		body["response_format"] = map[string]any{"type": "json_schema", "json_schema": map[string]any{"name": "respuesta", "strict": false, "schema": schema}}
	}
	m, err := l.complete(ctx, body)
	if err != nil && schema != nil {
		// Older LM Studio builds, and Ollama Cloud models, reject
		// response_format: retry without it.
		delete(body, "response_format")
		m, err = l.complete(ctx, body)
	}
	if err != nil {
		return nil, err
	}
	return ExtractJSON(m.Content)
}

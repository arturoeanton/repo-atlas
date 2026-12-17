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
	// An answer cut by the limit may come without choices: the server
	// answered, which is what is asked here.
	if _, err := l.complete(ctx, map[string]any{"messages": []oaiMsg{{Role: "user", Content: "OK"}}, "max_tokens": 16}); err != nil && !errors.Is(err, errNoChoices) {
		return err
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
	if l.kind == "openai" {
		body["stream"] = false // some gateways stream unless told not to
	}
	var data []byte
	var contentType string
	for try := 0; ; try++ {
		status, d, ct, err := l.post(ctx, body)
		if err != nil {
			return oaiMsg{}, err
		}
		if status == http.StatusOK {
			data, contentType = d, ct
			break
		}
		// A model may not take a parameter the others do (temperature,
		// max_tokens…): the server names it, and the request goes without.
		if p := unsupportedParam(body, d); status == http.StatusBadRequest && p != "" && try < 4 {
			delete(body, p)
			continue
		}
		return oaiMsg{}, fmt.Errorf("%s HTTP %d: %s", l.label(), status, trunc(firstLine(string(d)), 300))
	}
	m, err := parseCompletion(data, contentType)
	if err != nil {
		return oaiMsg{}, fmt.Errorf("%s %w", l.label(), err)
	}
	m.Content = stripThinking(m.Content)
	return m, nil
}

// post sends one chat request and returns the status and the body.
func (l *LMStudio) post(ctx context.Context, body map[string]any) (int, []byte, string, error) {
	b, _ := json.Marshal(body)
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, l.url+l.v1+"/chat/completions", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	l.auth(req)
	resp, err := l.http.Do(req)
	if err != nil {
		return 0, nil, "", fmt.Errorf("%s: %w", l.label(), err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return 0, nil, "", fmt.Errorf("%s rechazó la clave (HTTP %d)", l.label(), resp.StatusCode)
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		return 0, nil, "", fmt.Errorf("%s: límite de uso alcanzado, prueba más tarde", l.label())
	}
	return resp.StatusCode, data, resp.Header.Get("Content-Type"), nil
}

// unsupportedParam: the optional parameter of the request a 400 names.
func unsupportedParam(body map[string]any, resp []byte) string {
	text := strings.ToLower(string(resp))
	if !strings.Contains(text, "unsupported") && !strings.Contains(text, "not supported") && !strings.Contains(text, "unknown parameter") && !strings.Contains(text, "unrecognized") && !strings.Contains(text, "not allowed") {
		return ""
	}
	for k := range body {
		if k == "model" || k == "messages" || k == "tools" {
			continue
		}
		if strings.Contains(text, "'"+k+"'") || strings.Contains(text, `\"`+k+`\"`) || strings.Contains(text, "`"+k+"`") || strings.Contains(text, " "+k+" ") {
			return k
		}
	}
	return ""
}

// errNoChoices: the server answered a completion with no choice in it.
var errNoChoices = errors.New("respondió sin texto")

// parseCompletion reads a chat completion as the servers that speak the
// OpenAI API actually send it: the content as a string or as a list of
// parts, an event stream from a gateway that streams whatever it is asked,
// or an error with status 200. What cannot be read is said with what came.
func parseCompletion(data []byte, contentType string) (oaiMsg, error) {
	body := bytes.TrimSpace(data)
	if bytes.HasPrefix(body, []byte("data:")) || strings.Contains(contentType, "event-stream") {
		return parseStream(body)
	}
	if len(body) == 0 {
		return oaiMsg{}, errors.New("respondió sin contenido (HTTP 200 y cuerpo vacío): revisa la dirección base")
	}
	type rawMsg struct {
		Role      string          `json:"role"`
		Content   json.RawMessage `json:"content"`
		Reasoning string          `json:"reasoning_content"`
		ToolCalls []oaiToolCall   `json:"tool_calls"`
	}
	var out struct {
		Choices []struct {
			Message rawMsg `json:"message"`
			Text    string `json:"text"`
		} `json:"choices"`
		Error json.RawMessage `json:"error"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		if bytes.HasPrefix(body, []byte("<")) || strings.Contains(contentType, "html") {
			return oaiMsg{}, errors.New("respondió una página web, no la API de chat: revisa la dirección base (suele terminar en /v1)")
		}
		return oaiMsg{}, fmt.Errorf("respondió algo que no es la API de chat de OpenAI: %s", trunc(firstLine(string(body)), 200))
	}
	if len(out.Choices) == 0 {
		if e := errorText(out.Error); e != "" {
			return oaiMsg{}, fmt.Errorf("devolvió un error: %s", trunc(e, 300))
		}
		if bytes.Contains(body, []byte(`"choices"`)) {
			return oaiMsg{}, fmt.Errorf("%w (el modelo no devolvió ninguna opción)", errNoChoices)
		}
		return oaiMsg{}, fmt.Errorf("respondió sin «choices» (¿la dirección base es la de la API de chat?): %s", trunc(firstLine(string(body)), 200))
	}
	c := out.Choices[0]
	m := oaiMsg{Role: c.Message.Role, Content: contentText(c.Message.Content), ToolCalls: c.Message.ToolCalls}
	if m.Content == "" {
		m.Content = c.Text
	}
	if m.Role == "" {
		m.Role = "assistant"
	}
	return m, nil
}

// contentText: «content» is a string, or a list of parts with text.
func contentText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) != nil {
		return ""
	}
	var b strings.Builder
	for _, p := range parts {
		b.WriteString(p.Text)
	}
	return b.String()
}

// errorText: {"error":{"message":…}} or {"error":"…"}.
func errorText(raw json.RawMessage) string {
	var o struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &o) == nil && o.Message != "" {
		return o.Message
	}
	var s string
	_ = json.Unmarshal(raw, &s)
	return s
}

// parseStream joins the deltas of a server-sent event stream.
func parseStream(body []byte) (oaiMsg, error) {
	m := oaiMsg{Role: "assistant"}
	var text strings.Builder
	calls := map[int]*oaiToolCall{}
	var order []int
	seen := false
	for _, line := range strings.Split(string(body), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if line == "" || line == "[DONE]" {
			continue
		}
		var ev struct {
			Choices []struct {
				Delta struct {
					Content   json.RawMessage `json:"content"`
					ToolCalls []struct {
						Index int `json:"index"`
						oaiToolCall
					} `json:"tool_calls"`
				} `json:"delta"`
			} `json:"choices"`
			Error json.RawMessage `json:"error"`
		}
		if json.Unmarshal([]byte(line), &ev) != nil {
			continue
		}
		if e := errorText(ev.Error); e != "" {
			return oaiMsg{}, fmt.Errorf("devolvió un error: %s", trunc(e, 300))
		}
		for _, c := range ev.Choices {
			seen = true
			text.WriteString(contentText(c.Delta.Content))
			for _, tc := range c.Delta.ToolCalls {
				cur, ok := calls[tc.Index]
				if !ok {
					cur = &oaiToolCall{Type: "function"}
					calls[tc.Index] = cur
					order = append(order, tc.Index)
				}
				if tc.ID != "" {
					cur.ID = tc.ID
				}
				cur.Function.Name += tc.Function.Name
				cur.Function.Arguments += tc.Function.Arguments
			}
		}
	}
	if !seen {
		return oaiMsg{}, errors.New("devolvió una respuesta vacía")
	}
	m.Content = text.String()
	for _, i := range order {
		m.ToolCalls = append(m.ToolCalls, *calls[i])
	}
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

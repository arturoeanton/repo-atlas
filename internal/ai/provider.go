// Package ai is the AI layer: providers (agy → LM Studio → Anthropic), the
// theory of the system, troubleshooting and the read-only agent. The model
// never receives whole repos: only graph summaries and fragments requested
// through tools.
package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
)

// Message is a chat message in a provider-neutral format.
type Message struct {
	Role       string     `json:"role"` // user | assistant | tool
	Content    string     `json:"content"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	Name       string     `json:"name,omitempty"`
}

// ToolDef describes a tool to the model.
type ToolDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"` // JSON schema (object)
}

// ToolCall is a tool invocation requested by the model.
type ToolCall struct {
	ID   string          `json:"id"`
	Name string          `json:"name"`
	Args json.RawMessage `json:"args"`
}

// Reply is one model turn: either text or tool calls.
type Reply struct {
	Text      string
	ToolCalls []ToolCall
}

// Provider is an LLM backend.
type Provider interface {
	Name() string
	Model() string
	// Check reports whether the provider can answer now.
	Check(ctx context.Context) error
	// Chat runs one turn. With tools, the reply may contain tool calls.
	Chat(ctx context.Context, system string, msgs []Message, tools []ToolDef) (Reply, error)
	// JSON runs a one-shot prompt that must answer with JSON matching schema.
	JSON(ctx context.Context, system, prompt string, schema map[string]any) (json.RawMessage, error)
}

// Config selects and configures providers.
type Config struct {
	Provider       string // auto | openai | agy | lmstudio | ollama | codex | anthropic | none
	AgyBin         string
	AgyModel       string
	AgyBridgeURL   string
	AgyTimeout     time.Duration
	AgyEffort      string
	LMStudioURL    string
	LMStudioModel  string
	AnthropicKey   string
	AnthropicModel string
	// Ollama: local server, or Ollama Cloud (https://ollama.com) with a key.
	OllamaURL   string
	OllamaModel string
	OllamaKey   string
	// OpenAI-compatible server of the organization (its own AI gateway, or
	// any service that speaks the OpenAI chat API): base URL as the OpenAI
	// SDKs take it (https://ia.example.com/v1), key and model.
	OpenAIURL   string
	OpenAIModel string
	OpenAIKey   string
	// Codex CLI signed in with a ChatGPT subscription.
	CodexBin     string
	CodexModel   string
	CodexTimeout time.Duration
	// Order, when set, is the priority of the enabled providers (from the UI
	// settings); otherwise Provider decides (auto = agy → LM Studio → Anthropic).
	Order []string
}

// ErrDisabled means no provider is available.
var ErrDisabled = errors.New("la IA está desactivada: no hay ningún proveedor disponible (el de la organización, agy, LM Studio, Ollama, ChatGPT o Anthropic)")

// Status is what the UI shows about the AI.
type Status struct {
	Enabled  bool             `json:"enabled"`
	Provider string           `json:"provider,omitempty"`
	Model    string           `json:"model,omitempty"`
	Message  string           `json:"message"`
	Checked  []ProviderStatus `json:"checked"`
}

// ProviderStatus is the result of checking one provider.
type ProviderStatus struct {
	Name  string `json:"name"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// Selector picks the first available provider in priority order and caches
// the decision for a short time.
type Selector struct {
	providers []Provider
	mu        sync.Mutex
	at        time.Time
	status    Status
	chosen    Provider
	// Optional live configuration (settings.go).
	source   Source
	every    time.Duration
	loadedAt time.Time
	version  string
}

// NewSelector builds the providers in priority order: agy, LM Studio, Anthropic.
func NewSelector(c Config) *Selector { return &Selector{providers: buildProviders(c)} }

func buildProviders(c Config) []Provider {
	order := c.Order
	if len(order) == 0 {
		switch c.Provider {
		case "none":
			return []Provider{}
		case "", "auto":
			order = ProviderNames
		default:
			order = []string{c.Provider}
		}
	}
	ps := []Provider{}
	for _, n := range order {
		if n == "openai" && c.OpenAIURL == "" && len(c.Order) == 0 {
			continue // nobody configured it: it is not a provider that failed
		}
		if p, err := ProviderFor(n, c); err == nil {
			ps = append(ps, p)
		}
	}
	return ps
}

// NewSelectorWith is used by tests to inject providers.
func NewSelectorWith(ps ...Provider) *Selector { return &Selector{providers: ps} }

// Status checks providers (cached 30 s).
func (s *Selector) Status(ctx context.Context) Status {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.reloadLocked(ctx, false); err != nil {
		slog.Warn("no se pudo leer la configuración de IA; se mantiene la anterior", "err", err)
	}
	ttl := 30 * time.Second
	if s.status.Enabled {
		ttl = 5 * time.Minute
	}
	if time.Since(s.at) < ttl && !s.at.IsZero() {
		return s.status
	}
	st := Status{Checked: []ProviderStatus{}}
	s.chosen = nil
	for _, p := range s.providers {
		cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		err := p.Check(cctx)
		cancel()
		ps := ProviderStatus{Name: p.Name(), OK: err == nil}
		if err != nil {
			ps.Error = err.Error()
		}
		st.Checked = append(st.Checked, ps)
		if err == nil && s.chosen == nil {
			s.chosen = p
			st.Enabled, st.Provider, st.Model = true, p.Name(), p.Model()
		}
	}
	if st.Enabled {
		st.Message = fmt.Sprintf("IA activa con %s (%s)", st.Provider, st.Model)
	} else {
		var why []string
		for _, c := range st.Checked {
			why = append(why, c.Name+": "+c.Error)
		}
		st.Message = "IA desactivada: no hay ningún proveedor disponible. Elige uno en Configuración de IA."
		if len(s.providers) == 0 {
			st.Message = "IA desactivada: no hay ningún proveedor habilitado en la configuración."
		}
		if len(why) > 0 {
			st.Message += " (" + strings.Join(why, "; ") + ")"
		}
	}
	s.status, s.at = st, time.Now()
	return st
}

// Get returns the active provider or ErrDisabled.
func (s *Selector) Get(ctx context.Context) (Provider, error) {
	s.Status(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.chosen == nil {
		return nil, ErrDisabled
	}
	return withRedaction(s.chosen), nil
}

// Cached returns the last provider check without checking again (ok is
// false when providers were never checked).
func (s *Selector) Cached() (st Status, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status, !s.at.IsZero()
}

// Invalidate forces a new check on the next call (after a provider error).
func (s *Selector) Invalidate() {
	s.mu.Lock()
	s.at = time.Time{}
	s.mu.Unlock()
}

package ai

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"time"
)

// ProviderNames are the providers RepoAtlas knows, in the default priority.
// The organization's own provider (OpenAI-compatible) goes first: when it
// is configured it is the one to use; when it is not, it is skipped.
var ProviderNames = []string{"openai", "agy", "lmstudio", "ollama", "codex", "anthropic"}

// AgyEfforts are the reasoning levels agy accepts.
var AgyEfforts = []string{"low", "medium", "high"}

// Settings is the part of the AI configuration an administrator can change
// from the UI. It overrides the environment (Config) when saved; secrets
// (the Anthropic key) travel separately and are stored sealed. The agy
// binary and bridge stay environment-only: choosing what the server
// executes, or where it sends prompts unauthenticated, is not a UI setting.
type Settings struct {
	// Order lists the enabled providers by priority; the first available one
	// answers. Empty means the AI is off.
	Order          []string `json:"order"`
	AgyModel       string   `json:"agy_model"`
	AgyEffort      string   `json:"agy_effort"`
	AgyTimeoutSec  int      `json:"agy_timeout_sec"`
	LMStudioURL    string   `json:"lmstudio_url"`
	LMStudioModel  string   `json:"lmstudio_model"`
	AnthropicModel string   `json:"anthropic_model"`
	OllamaURL      string   `json:"ollama_url"`
	OllamaModel    string   `json:"ollama_model"`
	OpenAIURL      string   `json:"openai_url"`
	OpenAIModel    string   `json:"openai_model"`
	CodexModel     string   `json:"codex_model"`
}

// Keys are the secrets the UI can set: they travel apart from Settings and
// are stored sealed. Empty means "keep the one in force".
type Keys struct {
	Anthropic string
	Ollama    string
	OpenAI    string
}

// modelName is a model id as the providers print them ("gemini-4-neon-high",
// "qwen/qwen3.8-27b", "claude-sonnet-5-5"). It never starts with "-" so it
// can't be read as a flag by agy.
var modelName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@+-]{0,159}$`)

// Validate rejects anything that could not be a real setting.
func (s Settings) Validate() error {
	seen := map[string]bool{}
	for _, p := range s.Order {
		if !slices.Contains(ProviderNames, p) {
			return fmt.Errorf("proveedor desconocido: %q", p)
		}
		if seen[p] {
			return fmt.Errorf("proveedor repetido: %s", p)
		}
		seen[p] = true
	}
	for _, m := range [][2]string{{"agy", s.AgyModel}, {"LM Studio", s.LMStudioModel}, {"Anthropic", s.AnthropicModel}, {"Ollama", s.OllamaModel}, {"ChatGPT", s.CodexModel}, {"el proveedor compatible con OpenAI", s.OpenAIModel}} {
		if m[1] != "" && !modelName.MatchString(m[1]) {
			return fmt.Errorf("nombre de modelo inválido para %s", m[0])
		}
	}
	if s.AgyEffort != "" && !slices.Contains(AgyEfforts, s.AgyEffort) {
		return fmt.Errorf("esfuerzo de agy inválido: %q", s.AgyEffort)
	}
	if s.AgyTimeoutSec != 0 && (s.AgyTimeoutSec < 30 || s.AgyTimeoutSec > 900) {
		return errors.New("el tiempo máximo de agy debe estar entre 30 s y 15 min")
	}
	if s.LMStudioURL != "" {
		if err := checkServerURL(s.LMStudioURL); err != nil {
			return fmt.Errorf("URL de LM Studio: %w", err)
		}
	}
	if s.OllamaURL != "" {
		if err := checkServerURL(s.OllamaURL); err != nil {
			return fmt.Errorf("URL de Ollama: %w", err)
		}
	}
	if s.OpenAIURL != "" {
		if err := checkServerURL(s.OpenAIURL); err != nil {
			return fmt.Errorf("URL del proveedor compatible con OpenAI: %w", err)
		}
	}
	return nil
}

// checkServerURL accepts a plain http(s) base URL: no credentials, query or
// fragment (they would end up in logs and requests).
func checkServerURL(raw string) error {
	if len(raw) > 300 {
		return errors.New("demasiado larga")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return errors.New("no es una URL válida")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return errors.New("debe empezar con http:// o https://")
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("no puede llevar usuario, contraseña, query ni fragmento")
	}
	return nil
}

// SettingsFrom describes an environment Config as Settings (what the UI shows
// before anyone saves).
func SettingsFrom(c Config) Settings {
	s := Settings{AgyModel: c.AgyModel, AgyEffort: c.AgyEffort, AgyTimeoutSec: int(c.AgyTimeout / time.Second),
		LMStudioURL: c.LMStudioURL, LMStudioModel: c.LMStudioModel, AnthropicModel: c.AnthropicModel,
		OllamaURL: c.OllamaURL, OllamaModel: c.OllamaModel, CodexModel: c.CodexModel,
		OpenAIURL: c.OpenAIURL, OpenAIModel: c.OpenAIModel, Order: []string{}}
	switch c.Provider {
	case "none":
	case "", "auto":
		for _, n := range ProviderNames {
			if n != "openai" || c.OpenAIURL != "" { // the organization's provider counts once it has an address
				s.Order = append(s.Order, n)
			}
		}
	default:
		s.Order = append(s.Order, c.Provider)
	}
	return s
}

// Apply returns base with the settings on top. Non-empty keys replace the
// ones in base.
func (s Settings) Apply(base Config, keys Keys) Config {
	c := base
	c.Order = slices.Clone(s.Order)
	c.Provider = "auto"
	if len(c.Order) == 0 {
		c.Provider = "none"
	}
	c.AgyModel, c.AgyEffort = s.AgyModel, s.AgyEffort
	if s.AgyTimeoutSec > 0 {
		c.AgyTimeout = time.Duration(s.AgyTimeoutSec) * time.Second
	}
	if s.LMStudioURL != "" {
		c.LMStudioURL = s.LMStudioURL
	}
	c.LMStudioModel = s.LMStudioModel
	if s.AnthropicModel != "" {
		c.AnthropicModel = s.AnthropicModel
	}
	if keys.Anthropic != "" {
		c.AnthropicKey = keys.Anthropic
	}
	if s.OllamaURL != "" {
		c.OllamaURL = s.OllamaURL
	}
	c.OllamaModel, c.CodexModel = s.OllamaModel, s.CodexModel
	if keys.Ollama != "" {
		c.OllamaKey = keys.Ollama
	}
	if s.OpenAIURL != "" {
		c.OpenAIURL = s.OpenAIURL
	}
	c.OpenAIModel = s.OpenAIModel
	if keys.OpenAI != "" {
		c.OpenAIKey = keys.OpenAI
	}
	return c
}

// ProviderFor builds one provider from a config (to list its models or test
// it before saving).
func ProviderFor(name string, c Config) (Provider, error) {
	switch name {
	case "agy":
		return NewAgy(c), nil
	case "lmstudio":
		return NewLMStudio(c), nil
	case "ollama":
		return NewOllama(c), nil
	case "openai":
		return NewOpenAI(c), nil
	case "codex":
		return NewCodex(c), nil
	case "anthropic":
		return NewAnthropic(c), nil
	}
	return nil, fmt.Errorf("proveedor desconocido: %q", name)
}

// ModelInfo is one model a provider offers.
type ModelInfo struct {
	ID     string `json:"id"`
	Label  string `json:"label,omitempty"`
	Loaded bool   `json:"loaded,omitempty"`
}

// ModelLister is implemented by providers that can list their models.
type ModelLister interface {
	Models(ctx context.Context) ([]ModelInfo, error)
}

// Source returns the AI configuration currently in force and a version that
// changes whenever it does (the settings row's update time).
type Source func(ctx context.Context) (Config, string, error)

// SetSource makes the selector follow a configuration that can change while
// the process runs (the UI settings in the database): it is re-read at most
// every interval, and providers are rebuilt when its version changes. Every
// process (API and worker) converges within the interval.
func (s *Selector) SetSource(src Source, interval time.Duration) {
	s.mu.Lock()
	s.source, s.every = src, interval
	s.mu.Unlock()
}

// Reload re-reads the source now (after the settings were saved).
func (s *Selector) Reload(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reloadLocked(ctx, true)
}

func (s *Selector) reloadLocked(ctx context.Context, force bool) error {
	if s.source == nil || (!force && time.Since(s.loadedAt) < s.every) {
		return nil
	}
	s.loadedAt = time.Now()
	c, v, err := s.source(ctx)
	if err != nil {
		return err
	}
	if v == s.version && s.providers != nil {
		return nil
	}
	s.version = v
	s.providers = buildProviders(c)
	s.at, s.chosen = time.Time{}, nil // check the new providers on the next call
	return nil
}

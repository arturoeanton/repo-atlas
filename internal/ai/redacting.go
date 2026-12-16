package ai

import (
	"context"
	"encoding/json"
	"os"
	"strings"

	"github.com/arturoeanton/repo-atlas/internal/redact"
)

// redacting wraps the active provider so that nothing secret-shaped from
// the analyzed repos reaches it: the system prompt, every message (user
// questions, history, tool results such as read_file/search excerpts) and
// one-shot JSON prompts (theory, summary, data model, fix, troubleshoot)
// pass through redact.Block. It is the single choke point between RepoAtlas
// and any AI provider: Selector.Get only returns wrapped providers. It also
// appends the untrusted-data policy to every system prompt and keeps
// one-shot prompts within MaxPromptBytes (see untrusted.go).
type redacting struct{ Provider }

func (r redacting) Chat(ctx context.Context, system string, msgs []Message, tools []ToolDef) (Reply, error) {
	clean := make([]Message, len(msgs))
	for i, m := range msgs {
		m.Content = redact.Block(m.Content)
		if len(m.ToolCalls) > 0 {
			tcs := make([]ToolCall, len(m.ToolCalls))
			for j, tc := range m.ToolCalls {
				tc.Args = redact.JSON(tc.Args)
				tcs[j] = tc
			}
			m.ToolCalls = tcs
		}
		clean[i] = m
	}
	return r.Provider.Chat(ctx, redact.Block(system)+untrustedPolicy, clean, tools)
}

func (r redacting) JSON(ctx context.Context, system, prompt string, schema map[string]any) (json.RawMessage, error) {
	return r.Provider.JSON(ctx, redact.Block(system)+untrustedPolicy, fitPrompt(redact.Block(prompt), MaxPromptBytes), schema)
}

// Unwrap returns the provider behind the redaction (tests).
func (r redacting) Unwrap() Provider { return r.Provider }

func withRedaction(p Provider) Provider {
	if p == nil {
		return nil
	}
	if _, ok := p.(redacting); ok {
		return p
	}
	return redacting{p}
}

// childSecretEnv are the variables of this process that a provider CLI (agy)
// never inherits: it runs a model fed with repo content, and a prompt
// injection must not find the database, the encryption key or tokens in
// its environment.
var childSecretEnv = []string{"APP_SECRET_KEY", "APP_SECRET_KEY_PREVIOUS", "DATABASE_URL", "GITHUB_TOKEN", "GH_TOKEN",
	"GITHUB_CLIENT_SECRET", "GITHUB_CLIENT_ID", "ANTHROPIC_API_KEY", "OLLAMA_API_KEY", "OPENAI_API_KEY", "AGY_BRIDGE_TOKEN", "PGPASSWORD", "PGPASSFILE", "PGUSER", "PGHOST", "PGDATABASE"}

// childEnv is os.Environ() without childSecretEnv.
func childEnv() []string {
	drop := map[string]bool{}
	for _, k := range childSecretEnv {
		drop[k] = true
	}
	var out []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if !drop[k] {
			out = append(out, kv)
		}
	}
	return out
}

package ai

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
)

// Planted fake secrets (hardening session 2): none may reach a provider.
var plantedSecrets = []string{"AKIAQWERTYUIOPASDFGH", "ghp_0123456789abcdefghijABCDEFGHIJ012345", "hunter2hunter2", "MIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcwggSjAgEAAoIBAQC7"}

const plantedFile = `package config

// plantedLookup holds the credentials.
var plantedLookup = map[string]string{
	"aws": "AKIAQWERTYUIOPASDFGH",
	"gh":  "ghp_0123456789abcdefghijABCDEFGHIJ012345",
}

const password = "hunter2hunter2"

const key = ` + "`" + `-----BEGIN PRIVATE KEY-----
MIIEvQIBADANBgkqhkiG9w0BAQEFAASCBKcwggSjAgEAAoIBAQC7
-----END PRIVATE KEY-----` + "`" + `
`

// recorder captures everything sent to the provider.
type recorder struct {
	scripted
	prompts []string
}

func (r *recorder) Chat(ctx context.Context, system string, msgs []Message, tools []ToolDef) (Reply, error) {
	r.prompts = append(r.prompts, system)
	for _, m := range msgs {
		r.prompts = append(r.prompts, m.Content)
	}
	return r.scripted.Chat(ctx, system, msgs, tools)
}

func (r *recorder) JSON(_ context.Context, system, prompt string, _ map[string]any) (json.RawMessage, error) {
	r.prompts = append(r.prompts, system, prompt)
	return nil, errors.New("sin respuesta")
}

func (r *recorder) assertClean(t *testing.T) {
	t.Helper()
	if len(r.prompts) == 0 {
		t.Fatal("nothing reached the provider")
	}
	all := strings.Join(r.prompts, "\n")
	for _, s := range plantedSecrets {
		if strings.Contains(all, s) {
			t.Errorf("provider received %q", s)
		}
	}
}

// The agent's read_file and get_references (search) results, the user's
// question and the history are redacted before the provider sees them.
func TestAgentToolsNeverSendSecrets(t *testing.T) {
	w := testWorkspace(t)
	repo := w.Result.Repos[0].Repo.Name
	w.Result.Sources[repo]["internal/config/planted.go"] = []byte(plantedFile)
	rec := &recorder{scripted: scripted{turns: []Reply{
		{ToolCalls: []ToolCall{{ID: "1", Name: "read_file", Args: json.RawMessage(`{"repo":"` + repo + `","path":"internal/config/planted.go"}`)}}},
		{ToolCalls: []ToolCall{{ID: "2", Name: "get_references", Args: json.RawMessage(`{"symbol":"plantedLookup"}`)}}},
		{Text: "Listo."},
	}}}
	agent := &Agent{Sel: NewSelectorWith(rec), Cache: memCache{}}
	var last Event
	agent.Run(context.Background(), w, AgentRequest{Message: "¿qué es AKIAQWERTYUIOPASDFGH?", History: []Message{{Role: "user", Content: "password=hunter2hunter2"}}}, func(e Event) { last = e })
	if last.Type != "done" {
		t.Fatalf("last event %+v", last)
	}
	// The tool really read the file (masked, not empty).
	all := strings.Join(rec.prompts, "\n")
	if !strings.Contains(all, "plantedLookup") || !strings.Contains(all, "«redactado»") {
		t.Fatalf("read_file result missing:\n%.2000s", all)
	}
	rec.assertClean(t)
}

// One-shot JSON prompts (theory with key-file excerpts) are redacted too.
func TestJSONPromptsNeverSendSecrets(t *testing.T) {
	w := testWorkspace(t)
	base := w.Result.Theory
	if len(base.KeyFiles) == 0 {
		t.Skip("sin archivos clave")
	}
	k := base.KeyFiles[0]
	w.Result.Sources[k.Repo][k.Path] = []byte(plantedFile + string(w.Result.Sources[k.Repo][k.Path]))
	rec := &recorder{}
	_, _ = GenerateTheory(context.Background(), NewSelectorWith(rec), nil, w, base)
	rec.assertClean(t)
}

// Selector.Get never hands out an unwrapped provider.
func TestSelectorWrapsProviders(t *testing.T) {
	rec := &recorder{}
	p, err := NewSelectorWith(rec).Get(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := p.(redacting); !ok {
		t.Fatalf("provider %T is not redacted", p)
	}
	_, _ = p.JSON(context.Background(), "sistema ghp_0123456789abcdefghijABCDEFGHIJ012345", "AKIAQWERTYUIOPASDFGH", nil)
	rec.assertClean(t)
}

// agy runs a model over repo content: it never inherits the app's secrets.
func TestChildEnvDropsSecrets(t *testing.T) {
	t.Setenv("APP_SECRET_KEY", "k")
	t.Setenv("DATABASE_URL", "postgres://u:p@h/db")
	t.Setenv("GITHUB_TOKEN", "ghp_x")
	t.Setenv("ANTHROPIC_API_KEY", "sk-ant")
	for _, kv := range childEnv() {
		k, _, _ := strings.Cut(kv, "=")
		for _, s := range childSecretEnv {
			if k == s {
				t.Errorf("%s reaches agy", k)
			}
		}
	}
	if os.Getenv("PATH") != "" {
		found := false
		for _, kv := range childEnv() {
			if strings.HasPrefix(kv, "PATH=") {
				found = true
			}
		}
		if !found {
			t.Error("PATH must be kept")
		}
	}
}

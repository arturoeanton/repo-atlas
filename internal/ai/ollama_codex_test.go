package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestOllamaSendsKeyAndPicksStableModel(t *testing.T) {
	var auth []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = append(auth, r.Header.Get("Authorization"))
		switch r.URL.Path {
		case "/v1/models":
			_, _ = w.Write([]byte(`{"data":[{"id":"zeta:1b"},{"id":"nomic-embed-text"},{"id":"alpha:7b"}]}`))
		case "/v1/chat/completions":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["model"] != "alpha:7b" {
				t.Errorf("model = %v", body["model"])
			}
			_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"OK"}}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	p := NewOllama(Config{OllamaURL: srv.URL, OllamaKey: "secret-key-0123456789"})
	ms, err := p.Models(context.Background())
	if err != nil || len(ms) != 2 || ms[0].ID != "alpha:7b" {
		t.Fatalf("models = %+v, %v", ms, err)
	}
	r, err := p.Chat(context.Background(), "s", []Message{{Role: "user", Content: "hola"}}, nil)
	if err != nil || r.Text != "OK" || p.Name() != "ollama" {
		t.Fatalf("chat = %+v, %v", r, err)
	}
	for _, a := range auth {
		if a != "Bearer secret-key-0123456789" {
			t.Fatalf("auth header = %q", a)
		}
	}
}

func TestOllamaDefaults(t *testing.T) {
	if NewOllama(Config{OllamaKey: "k"}).url != OllamaCloudURL || NewOllama(Config{}).url != "http://localhost:11434" {
		t.Fatal("default URLs")
	}
	if err := NewOllama(Config{OllamaURL: "https://ollama.com"}).Check(context.Background()); err == nil || !strings.Contains(err.Error(), "falta la clave") {
		t.Fatalf("cloud without key: %v", err)
	}
	c := Settings{Order: []string{"ollama"}, OllamaModel: "gpt-oss:120b"}.Apply(Config{}, Keys{Ollama: "ui-key"})
	if c.OllamaKey != "ui-key" || c.OllamaModel != "gpt-oss:120b" {
		t.Fatalf("apply = %+v", c)
	}
}

// fakeCodex writes a shell script that behaves like the Codex CLI.
func fakeCodex(t *testing.T, script string) string {
	if runtime.GOOS == "windows" {
		t.Skip("shell script")
	}
	bin := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

func TestCodexRunsExecWithPromptOnStdin(t *testing.T) {
	log := filepath.Join(t.TempDir(), "args")
	bin := fakeCodex(t, `
if [ "$1" = login ]; then exit 0; fi
echo "$@" > `+log+`
out=""
while [ $# -gt 0 ]; do
  if [ "$1" = --output-last-message ]; then out="$2"; fi
  shift
done
prompt=$(cat)
case "$prompt" in *"No ejecutes comandos"*) ;; *) echo "sin preámbulo" >&2; exit 3;; esac
env | grep -q '^APP_SECRET_KEY=' && { echo "secreto filtrado" >&2; exit 4; }
printf '{"nombre":"x"}' > "$out"
`)
	t.Setenv("APP_SECRET_KEY", "no-debe-llegar")
	x := NewCodex(Config{CodexBin: bin, CodexModel: "gpt-5.5"})
	if err := x.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	raw, err := x.JSON(context.Background(), "s", "p", nil)
	if err != nil || string(raw) != `{"nombre":"x"}` {
		t.Fatalf("json = %s, %v", raw, err)
	}
	b, _ := os.ReadFile(log)
	for _, w := range []string{"exec", "--sandbox read-only", "--skip-git-repo-check", "--ephemeral", "--ignore-user-config", "--model gpt-5.5"} {
		if !strings.Contains(string(b), w) {
			t.Errorf("args %q lack %q", b, w)
		}
	}
	if !strings.HasSuffix(strings.TrimSpace(string(b)), " -") {
		t.Errorf("prompt must come from stdin: %q", b)
	}
}

func TestCodexRetriesWithoutUnknownFlagAndReportsLogin(t *testing.T) {
	bin := fakeCodex(t, `
if [ "$1" = login ]; then echo "Not logged in" ; exit 1; fi
for a in "$@"; do
  if [ "$a" = --ephemeral ]; then echo "error: unexpected argument '--ephemeral' found" >&2; exit 2; fi
done
out=""
while [ $# -gt 0 ]; do
  if [ "$1" = --output-last-message ]; then out="$2"; fi
  shift
done
cat >/dev/null
echo "respuesta" > "$out"
`)
	x := NewCodex(Config{CodexBin: bin})
	if err := x.Check(context.Background()); err == nil || !strings.Contains(err.Error(), "codex login") {
		t.Fatalf("check = %v", err)
	}
	r, err := x.Chat(context.Background(), "s", []Message{{Role: "user", Content: "hola"}}, nil)
	if err != nil || r.Text != "respuesta" {
		t.Fatalf("chat = %+v, %v", r, err)
	}
}

func TestCodexArgsRejectFlagLikeModel(t *testing.T) {
	if _, err := CodexArgs("--danger", "/d", "/o", nil); err == nil {
		t.Fatal("model starting with -- accepted")
	}
}

func TestParseCodexModelsKeepsListedInPriorityOrder(t *testing.T) {
	ms, err := ParseCodexModels([]byte(`{"models":[
		{"slug":"gpt-b","display_name":"GPT B","visibility":"list","priority":2},
		{"slug":"hidden","display_name":"H","visibility":"hide","priority":0},
		{"slug":"gpt-a","display_name":"GPT A","visibility":"list","priority":1,"base_instructions":"long"}]}`))
	if err != nil || len(ms) != 2 || ms[0].ID != "gpt-a" || ms[0].Label != "GPT A" || ms[1].ID != "gpt-b" {
		t.Fatalf("models = %+v, %v", ms, err)
	}
	if _, err := ParseCodexModels([]byte("not json")); err == nil {
		t.Fatal("garbage accepted")
	}
}

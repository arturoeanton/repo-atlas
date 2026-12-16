package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/arturoeanton/repo-atlas/internal/gitexec"
)

// Codex uses a ChatGPT subscription (Plus, Pro, Business…) through the
// official Codex CLI signed in with «Sign in with ChatGPT»: the subscription
// has no API key, and `codex exec` is OpenAI's non-interactive way to use it.
//
// Codex is an agent with its own tools. Every run happens in a fresh empty
// directory, with the read-only sandbox, without the user's config.toml (so
// none of their MCP servers), without session files, with the minimal
// environment (childEnv: no database URL, secret key or tokens) and the
// prompt tells it everything is in the message. The read-only sandbox still
// lets a command read files the OS user can read: that is the residual risk
// of an agent CLI, the same one agy has.
type Codex struct {
	bin, model string
	timeout    time.Duration
	mu         sync.Mutex
	okUntil    time.Time
}

// NewCodex configures the ChatGPT (Codex CLI) provider.
func NewCodex(c Config) *Codex {
	bin := c.CodexBin
	if bin == "" {
		bin = "codex"
	}
	t := c.CodexTimeout
	if t == 0 {
		t = 3 * time.Minute
	}
	return &Codex{bin: bin, model: c.CodexModel, timeout: t}
}

func (x *Codex) Name() string { return "codex" }
func (x *Codex) Model() string {
	if x.model == "" {
		return "ChatGPT (Codex)"
	}
	return x.model
}

// Check verifies codex is installed and signed in (`codex login status`).
func (x *Codex) Check(ctx context.Context) error {
	x.mu.Lock()
	ok := time.Now().Before(x.okUntil)
	x.mu.Unlock()
	if ok {
		return nil
	}
	if err := CodexHealth(ctx, x.bin); err != nil {
		return err
	}
	x.mu.Lock()
	x.okUntil = time.Now().Add(10 * time.Minute)
	x.mu.Unlock()
	return nil
}

// CodexHealth runs `codex login status`, which exits 0 when signed in.
func CodexHealth(ctx context.Context, bin string) error {
	if _, err := exec.LookPath(bin); err != nil {
		return errors.New("Codex no está instalado (npm i -g @openai/codex)")
	}
	dir, err := os.MkdirTemp("", "repoatlas-codex-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "login", "status")
	cmd.Dir = dir
	cmd.Env = childEnv()
	gitexec.ProcessGroup(cmd)
	cmd.WaitDelay = 5 * time.Second
	var buf bytes.Buffer
	cmd.Stdout = gitexec.LimitedBuffer(&buf, 64<<10)
	cmd.Stderr = cmd.Stdout
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return errors.New("codex no respondió")
		}
		return errors.New("Codex no tiene sesión iniciada: ejecuta `codex login` y elige «Sign in with ChatGPT»")
	}
	return nil
}

func (x *Codex) Chat(ctx context.Context, system string, msgs []Message, tools []ToolDef) (Reply, error) {
	text, err := x.run(ctx, protoPrompt(system, msgs, tools))
	if err != nil {
		return Reply{}, err
	}
	if len(tools) == 0 {
		return Reply{Text: unwrapAnswer(text)}, nil
	}
	return parseProtoReply(text, len(msgs)), nil
}

func (x *Codex) JSON(ctx context.Context, system, prompt string, schema map[string]any) (json.RawMessage, error) {
	p := system + "\n\n" + prompt
	if schema != nil {
		s, _ := json.Marshal(schema)
		p += "\n\nEl JSON debe cumplir este esquema:\n" + string(s)
	}
	text, err := x.run(ctx, p+"\n\nResponde solo con el objeto JSON.")
	if err != nil {
		return nil, err
	}
	return ExtractJSON(text)
}

// codexPreamble keeps the agent from looking around: everything it needs is
// in the prompt.
const codexPreamble = "No ejecutes comandos, no leas ni escribas archivos y no busques en la web: todo lo que necesitas está en este mensaje. Responde solo con texto.\n\n"

// Limits of a Codex run (same as agy's).
const (
	CodexMaxOutput     = 8 << 20
	CodexMaxPrompt     = 2 << 20 // through stdin, not argv
	CodexMaxConcurrent = 2
)

var codexSem = make(chan struct{}, CodexMaxConcurrent)

// codexOptional are flags newer Codex versions accept; an older CLI that
// rejects one is retried without it.
var codexOptional = []string{"--ephemeral", "--ignore-user-config"}

// CodexArgs builds the argv of one run. The prompt goes through stdin ("-").
func CodexArgs(model, dir, out string, skip map[string]bool) ([]string, error) {
	args := []string{"exec", "--skip-git-repo-check", "--sandbox", "read-only", "--color", "never", "-C", dir, "--output-last-message", out}
	for _, f := range codexOptional {
		if !skip[f] {
			args = append(args, f)
		}
	}
	if model != "" {
		if !modelName.MatchString(model) || !agyFlagValue.MatchString(model) {
			return nil, errors.New("valor inválido para --model")
		}
		args = append(args, "--model", model)
	}
	return append(args, "-"), nil
}

var codexUnknownFlag = regexp.MustCompile(`unexpected argument '(--[a-z-]+)'`)

func (x *Codex) run(ctx context.Context, prompt string) (string, error) {
	prompt = codexPreamble + prompt
	if len(prompt) > CodexMaxPrompt {
		return "", fmt.Errorf("el prompt para Codex supera el límite (%d bytes)", CodexMaxPrompt)
	}
	ctx, cancel := context.WithTimeout(ctx, x.timeout)
	defer cancel()
	select {
	case codexSem <- struct{}{}:
		defer func() { <-codexSem }()
	case <-ctx.Done():
		return "", errors.New("Codex está ocupado: demasiadas consultas a la vez")
	}
	dir, err := os.MkdirTemp("", "repoatlas-codex-*")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	work := filepath.Join(dir, "w")
	if err := os.Mkdir(work, 0o700); err != nil {
		return "", err
	}
	out := filepath.Join(dir, "last.txt")
	skip := map[string]bool{}
	for {
		args, err := CodexArgs(x.model, work, out, skip)
		if err != nil {
			return "", err
		}
		cmd := exec.CommandContext(ctx, x.bin, args...)
		cmd.Dir = work
		cmd.Env = childEnv()
		cmd.Stdin = strings.NewReader(prompt)
		gitexec.ProcessGroup(cmd)
		cmd.WaitDelay = 5 * time.Second
		stdout, err := gitexec.Output(cmd, CodexMaxOutput)
		if err == nil {
			b, rerr := os.ReadFile(out)
			if rerr != nil || len(bytes.TrimSpace(b)) == 0 {
				b = stdout // older versions: the answer is the last stdout block
			}
			if len(b) > CodexMaxOutput {
				return "", errors.New("la respuesta de Codex supera el límite")
			}
			return strings.TrimSpace(string(b)), nil
		}
		if ctx.Err() != nil {
			return "", errors.New("Codex superó el tiempo límite")
		}
		if errors.Is(err, gitexec.ErrOutputTooLarge) {
			return "", errors.New("la respuesta de Codex supera el límite")
		}
		msg := err.Error() + "\n" + string(stdout)
		if m := codexUnknownFlag.FindStringSubmatch(msg); m != nil && !skip[m[1]] && isCodexOptional(m[1]) {
			skip[m[1]] = true
			continue
		}
		return "", fmt.Errorf("Codex falló: %s", trunc(codexError(msg), 300))
	}
}

func isCodexOptional(f string) bool {
	for _, o := range codexOptional {
		if o == f {
			return true
		}
	}
	return false
}

// codexError picks the most telling line of a failed run.
func codexError(s string) string {
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(l)
		low := strings.ToLower(l)
		if strings.Contains(low, "error") || strings.Contains(low, "login") || strings.Contains(low, "limit") || strings.Contains(low, "usage") {
			return l
		}
	}
	return firstLine(s)
}

// Models lists the models of the signed-in ChatGPT plan with `codex debug
// models` (the catalog Codex's own model picker uses): only the ones Codex
// shows (visibility "list"), in its priority order.
func (x *Codex) Models(ctx context.Context) ([]ModelInfo, error) {
	if _, err := exec.LookPath(x.bin); err != nil {
		return nil, errors.New("Codex no está instalado (npm i -g @openai/codex)")
	}
	dir, err := os.MkdirTemp("", "repoatlas-codex-*")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, x.bin, "debug", "models")
	cmd.Dir = dir
	cmd.Env = childEnv()
	gitexec.ProcessGroup(cmd)
	cmd.WaitDelay = 5 * time.Second
	out, err := gitexec.Output(cmd, CodexMaxOutput)
	if err != nil {
		if ctx.Err() != nil {
			return nil, errors.New("codex no respondió")
		}
		return nil, fmt.Errorf("codex debug models falló: %s", trunc(codexError(err.Error()), 200))
	}
	return ParseCodexModels(out)
}

// ParseCodexModels reads {"models":[{"slug","display_name","visibility","priority"}…]}.
func ParseCodexModels(b []byte) ([]ModelInfo, error) {
	var cat struct {
		Models []struct {
			Slug        string `json:"slug"`
			DisplayName string `json:"display_name"`
			Visibility  string `json:"visibility"`
			Priority    int    `json:"priority"`
		} `json:"models"`
	}
	if err := json.Unmarshal(b, &cat); err != nil {
		return nil, errors.New("codex devolvió un catálogo de modelos que no se pudo leer")
	}
	sort.SliceStable(cat.Models, func(i, j int) bool { return cat.Models[i].Priority < cat.Models[j].Priority })
	out := []ModelInfo{}
	for _, m := range cat.Models {
		if m.Visibility != "list" || !modelName.MatchString(m.Slug) {
			continue
		}
		out = append(out, ModelInfo{ID: m.Slug, Label: m.DisplayName})
	}
	return out, nil
}

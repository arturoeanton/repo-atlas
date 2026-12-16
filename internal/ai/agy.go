package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/arturoeanton/repo-atlas/internal/gitexec"
)

// Agy runs the Antigravity CLI (Google Gemini subscription) in print mode.
// It runs in an empty temporary directory with --sandbox and every agy tool
// denied (see agyDeny), so it has nothing to read or execute: everything it
// knows comes from the prompt. When the
// API runs in a container, AGY_BRIDGE_URL points to `repoatlas ai-bridge`
// running on the host, which executes agy there.
type Agy struct {
	bin, model, bridge, effort string
	timeout                    time.Duration
	http                       *http.Client
	mu                         sync.Mutex
	okUntil                    time.Time
}

// NewAgy configures the agy provider.
func NewAgy(c Config) *Agy {
	bin := c.AgyBin
	if bin == "" {
		bin = "agy"
	}
	t := c.AgyTimeout
	if t == 0 {
		t = 3 * time.Minute
	}
	return &Agy{bin: bin, model: c.AgyModel, effort: c.AgyEffort, bridge: strings.TrimRight(c.AgyBridgeURL, "/"), timeout: t, http: &http.Client{Timeout: t + 10*time.Second}}
}

func (a *Agy) Name() string { return "agy" }
func (a *Agy) Model() string {
	if a.model == "" {
		return "Gemini (Antigravity)"
	}
	return a.model
}

// Check verifies the binary (or the bridge) is usable. It does not spend a
// model call: `agy models` fails fast when the user is not signed in.
func (a *Agy) Check(ctx context.Context) error {
	// A successful check is remembered: `agy models` takes a few seconds.
	a.mu.Lock()
	ok := time.Now().Before(a.okUntil)
	a.mu.Unlock()
	if ok {
		return nil
	}
	err := a.check(ctx)
	if err == nil {
		a.mu.Lock()
		a.okUntil = time.Now().Add(10 * time.Minute)
		a.mu.Unlock()
	}
	return err
}

func (a *Agy) check(ctx context.Context) error {
	if a.bridge != "" {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, a.bridge+"/health", nil)
		if t := os.Getenv("AGY_BRIDGE_TOKEN"); t != "" {
			req.Header.Set("Authorization", "Bearer "+t)
		}
		resp, err := a.http.Do(req)
		if err != nil {
			return fmt.Errorf("puente de agy no disponible en %s", a.bridge)
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 500))
			return fmt.Errorf("puente de agy: %s", strings.TrimSpace(string(b)))
		}
		return nil
	}
	return AgyHealth(ctx, a.bin)
}

// AgyHealth runs `agy models` to see whether agy is installed and signed in.
func AgyHealth(ctx context.Context, bin string) error {
	if _, err := exec.LookPath(bin); err != nil {
		return errors.New("agy no está instalado")
	}
	dir, err := os.MkdirTemp("", "repoatlas-agy-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "models")
	cmd.Dir = dir
	cmd.Env = childEnv()
	gitexec.ProcessGroup(cmd)
	cmd.WaitDelay = 5 * time.Second
	var buf bytes.Buffer
	cmd.Stdout = gitexec.LimitedBuffer(&buf, 64<<10)
	cmd.Stderr = cmd.Stdout
	err = cmd.Run()
	out := buf.Bytes()
	low := strings.ToLower(string(out))
	if strings.Contains(low, "sign in") || strings.Contains(low, "login") && strings.Contains(low, "please") {
		return errors.New("agy no tiene sesión iniciada (ejecuta `agy` una vez para entrar)")
	}
	if err != nil {
		return fmt.Errorf("agy models falló: %s", firstLine(string(out)))
	}
	return nil
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func (a *Agy) Chat(ctx context.Context, system string, msgs []Message, tools []ToolDef) (Reply, error) {
	prompt := protoPrompt(system, msgs, tools)
	var schema map[string]any
	if len(tools) > 0 {
		schema = protoSchema
	}
	text, err := a.run(ctx, prompt, schema)
	if err != nil {
		return Reply{}, err
	}
	if len(tools) == 0 {
		return Reply{Text: unwrapAnswer(text)}, nil
	}
	return parseProtoReply(text, len(msgs)), nil
}

func (a *Agy) JSON(ctx context.Context, system, prompt string, schema map[string]any) (json.RawMessage, error) {
	text, err := a.run(ctx, system+"\n\n"+prompt+"\n\nResponde solo con el objeto JSON.", schema)
	if err != nil {
		return nil, err
	}
	return ExtractJSON(text)
}

// unwrapAnswer accepts {"action":"answer","answer":...} even without tools.
func unwrapAnswer(text string) string {
	if raw, err := ExtractJSON(text); err == nil {
		var p struct {
			Answer string `json:"answer"`
		}
		if json.Unmarshal(raw, &p) == nil && p.Answer != "" {
			return p.Answer
		}
	}
	return strings.TrimSpace(text)
}

// AgyRequest is the bridge payload.
type AgyRequest struct {
	Prompt string         `json:"prompt"`
	Schema map[string]any `json:"schema,omitempty"`
	Model  string         `json:"model,omitempty"`
	Effort string         `json:"effort,omitempty"`
}

func (a *Agy) run(ctx context.Context, prompt string, schema map[string]any) (string, error) {
	if a.bridge != "" {
		body, _ := json.Marshal(AgyRequest{Prompt: prompt, Schema: schema, Model: a.model, Effort: a.effort})
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, a.bridge+"/run", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if t := os.Getenv("AGY_BRIDGE_TOKEN"); t != "" {
			req.Header.Set("Authorization", "Bearer "+t)
		}
		resp, err := a.http.Do(req)
		if err != nil {
			return "", fmt.Errorf("puente de agy: %w", err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		if resp.StatusCode != http.StatusOK {
			return "", fmt.Errorf("puente de agy: %s", strings.TrimSpace(string(b)))
		}
		var out struct {
			Response string `json:"response"`
		}
		if err := json.Unmarshal(b, &out); err != nil {
			return "", err
		}
		return out.Response, nil
	}
	return RunAgy(ctx, a.bin, a.model, a.effort, a.timeout, prompt, schema)
}

// agyDeny is the permission policy passed to every agy run: agy is an agent
// CLI with its own file, shell, web and MCP tools, and --sandbox only
// restricts the terminal (verified: with --sandbox alone it read a file
// outside its working directory when asked to by the prompt). RepoAtlas
// gives it everything in the prompt, so all of its tools are denied.
const agyDeny = `{"permissions":{"deny":["read_file(*)","write_file(*)","command(*)","read_url(*)","mcp(*)"]}}`

// Limits of an agy run.
const (
	AgyMaxOutput     = 8 << 20 // bytes of stdout accepted
	AgyMaxPrompt     = 900_000 // bytes (argv; macOS ARG_MAX is 1 MiB)
	AgyMaxConcurrent = 2       // agy processes at once (each is a full agent)
)

var agySem = make(chan struct{}, AgyMaxConcurrent)

var agyFlagValue = regexp.MustCompile(`^[A-Za-z0-9._:/-]{1,80}$`)

// AgyArgs builds the argv of one run. The prompt travels as a single
// --print=<prompt> argument (never through a shell, and never parsed as a
// flag even when it starts with "-"); model and effort must be plain names.
func AgyArgs(model, effort string, timeout time.Duration, prompt string, schema map[string]any) ([]string, error) {
	if len(prompt) > AgyMaxPrompt {
		return nil, fmt.Errorf("el prompt para agy supera el límite (%d bytes)", AgyMaxPrompt)
	}
	args := []string{"--output-format", "json", "--sandbox", "--disable-slash-commands", "--settings", agyDeny, "--print-timeout", timeout.String()}
	for _, kv := range [][2]string{{"--model", model}, {"--effort", effort}} {
		if kv[1] == "" {
			continue
		}
		if !agyFlagValue.MatchString(kv[1]) {
			return nil, fmt.Errorf("valor inválido para %s", kv[0])
		}
		args = append(args, kv[0], kv[1])
	}
	if schema != nil {
		s, _ := json.Marshal(schema)
		args = append(args, "--json-schema", string(s))
	}
	return append(args, "--print="+prompt), nil
}

// RunAgy executes `agy --print` once and returns the response text. Used
// directly and by the host bridge. agy runs in a fresh empty directory, with
// the minimal environment (childEnv), every tool denied (agyDeny), in its own
// process group killed on timeout, with a capped output, and at most
// AgyMaxConcurrent at once.
func RunAgy(ctx context.Context, bin, model, effort string, timeout time.Duration, prompt string, schema map[string]any) (string, error) {
	args, err := AgyArgs(model, effort, timeout, prompt, schema)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	select {
	case agySem <- struct{}{}:
		defer func() { <-agySem }()
	case <-ctx.Done():
		return "", errors.New("agy está ocupado: demasiadas consultas a la vez")
	}
	dir, err := os.MkdirTemp("", "repoatlas-agy-*")
	if err != nil {
		return "", err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = dir
	cmd.Env = childEnv()
	gitexec.ProcessGroup(cmd)
	cmd.WaitDelay = 5 * time.Second
	out, err := gitexec.Output(cmd, AgyMaxOutput)
	if err != nil {
		if ctx.Err() != nil {
			return "", errors.New("agy superó el tiempo límite")
		}
		if errors.Is(err, gitexec.ErrOutputTooLarge) {
			return "", errors.New("la respuesta de agy supera el límite")
		}
		msg := firstLine(err.Error())
		if msg == "" || strings.HasPrefix(msg, "exit status") {
			if l := firstLine(string(out)); l != "" {
				msg = l
			}
		}
		return "", fmt.Errorf("agy falló: %s", trunc(msg, 300))
	}
	return ParseAgyOutput(out)
}

// ParseAgyOutput reads the JSON envelope printed by `agy -p --output-format json`:
// {"conversation_id":..., "status":"SUCCESS", "response":"...", ...}.
func ParseAgyOutput(b []byte) (string, error) {
	var env struct {
		Status   string `json:"status"`
		Response string `json:"response"`
		Result   string `json:"result"`
		Error    any    `json:"error"`
	}
	raw, err := ExtractJSON(string(b))
	if err != nil || json.Unmarshal(raw, &env) != nil {
		// Not an envelope: treat stdout as the answer.
		return strings.TrimSpace(string(b)), nil
	}
	if env.Status != "" && !strings.EqualFold(env.Status, "SUCCESS") {
		return "", fmt.Errorf("agy respondió %s: %v", env.Status, env.Error)
	}
	if env.Response != "" {
		return env.Response, nil
	}
	return env.Result, nil
}

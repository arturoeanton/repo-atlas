package ai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go"

	"github.com/arturoeanton/repo-atlas/internal/gitexec"
)

// Models lists agy's models (`agy models`, or the host bridge's /models).
func (a *Agy) Models(ctx context.Context) ([]ModelInfo, error) {
	if a.bridge != "" {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, a.bridge+"/models", nil)
		if t := os.Getenv("AGY_BRIDGE_TOKEN"); t != "" {
			req.Header.Set("Authorization", "Bearer "+t)
		}
		resp, err := a.http.Do(req)
		if err != nil {
			return nil, fmt.Errorf("puente de agy no disponible en %s", a.bridge)
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			b, _ := io.ReadAll(io.LimitReader(resp.Body, 500))
			return nil, fmt.Errorf("puente de agy: %s", strings.TrimSpace(string(b)))
		}
		var out []ModelInfo
		if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
			return nil, errors.New("puente de agy: respuesta inválida")
		}
		return out, nil
	}
	return AgyModels(ctx, a.bin)
}

// AgyModels runs `agy models` (same sandbox as AgyHealth) and parses its
// "id<TAB>label" lines.
func AgyModels(ctx context.Context, bin string) ([]ModelInfo, error) {
	if _, err := exec.LookPath(bin); err != nil {
		return nil, errors.New("agy no está instalado")
	}
	dir, err := os.MkdirTemp("", "repoatlas-agy-*")
	if err != nil {
		return nil, err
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
	cmd.Stdout = gitexec.LimitedBuffer(&buf, 256<<10)
	cmd.Stderr = cmd.Stdout
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("agy models falló: %s", firstLine(buf.String()))
	}
	return ParseAgyModels(buf.String()), nil
}

// ParseAgyModels reads `agy models` output; lines that are not a valid model
// id (headers, progress) are skipped.
func ParseAgyModels(out string) []ModelInfo {
	var ms []ModelInfo
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		id, label, _ := strings.Cut(strings.TrimSpace(sc.Text()), "\t")
		id = strings.TrimSpace(id)
		if !modelName.MatchString(id) || strings.ContainsAny(id, " ") {
			continue
		}
		ms = append(ms, ModelInfo{ID: id, Label: strings.TrimSpace(label)})
	}
	return ms
}

// Models lists LM Studio's chat models, loaded ones first (or Ollama's).
func (l *LMStudio) Models(ctx context.Context) ([]ModelInfo, error) {
	if l.kind == "ollama" {
		if IsOllamaCloud(l.url) && l.key == "" {
			return nil, errors.New("falta la clave de Ollama Cloud")
		}
		return l.ollamaModels(ctx)
	}
	if l.kind == "openai" {
		if l.url == "" {
			return nil, errors.New("falta la URL del proveedor compatible con OpenAI")
		}
		ms, err := l.ollamaModels(ctx)
		if err != nil && l.model != "" && !strings.Contains(err.Error(), "rechazó la clave") {
			return []ModelInfo{{ID: l.model}}, nil // no /models on the server: the configured one
		}
		return ms, err
	}
	var native struct {
		Data []struct {
			ID    string `json:"id"`
			Type  string `json:"type"`
			State string `json:"state"`
		} `json:"data"`
	}
	var out []ModelInfo
	if err := l.get(ctx, "/api/v0/models", &native); err == nil {
		for _, m := range native.Data {
			if m.Type != "embeddings" {
				out = append(out, ModelInfo{ID: m.ID, Loaded: m.State == "loaded"})
			}
		}
	} else {
		var oai struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		if err := l.get(ctx, l.v1+"/models", &oai); err != nil {
			return nil, fmt.Errorf("LM Studio no responde en %s", l.url)
		}
		for _, m := range oai.Data {
			if !strings.Contains(m.ID, "embed") {
				out = append(out, ModelInfo{ID: m.ID})
			}
		}
	}
	// Loaded first, keeping LM Studio's order otherwise.
	var loaded, rest []ModelInfo
	for _, m := range out {
		if m.Loaded {
			loaded = append(loaded, m)
		} else {
			rest = append(rest, m)
		}
	}
	return append(loaded, rest...), nil
}

// Models lists the models the Anthropic key can use.
func (a *Anthropic) Models(ctx context.Context) ([]ModelInfo, error) {
	if a.key == "" {
		return nil, errors.New("falta la clave de Anthropic")
	}
	var out []ModelInfo
	it := a.client.Models.ListAutoPaging(ctx, anthropic.ModelListParams{})
	for it.Next() && len(out) < 100 {
		m := it.Current()
		out = append(out, ModelInfo{ID: m.ID, Label: m.DisplayName})
	}
	if err := it.Err(); err != nil {
		return nil, fmt.Errorf("Anthropic: %s", firstLine(err.Error()))
	}
	return out, nil
}

// Ping runs one tiny real request, to prove the provider answers (Check only
// proves it is reachable).
func Ping(ctx context.Context, p Provider) error {
	r, err := p.Chat(ctx, "Respondé solo con la palabra OK.", []Message{{Role: "user", Content: "¿Estás disponible?"}}, nil)
	if err != nil {
		return err
	}
	if strings.TrimSpace(r.Text) == "" {
		return errors.New("respondió vacío")
	}
	return nil
}

package api_test

// Integration test: real Postgres, demo workspace seeded from testdata, HTTP
// requests through the Fiber app. Skipped when no database is reachable.
//   TEST_DATABASE_URL=postgres://repoatlas:repoatlas@localhost:5432/repoatlas_test?sslmode=disable

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/arturoeanton/repo-atlas/internal/api"
	"github.com/arturoeanton/repo-atlas/internal/app"
	"github.com/arturoeanton/repo-atlas/internal/jobs"
	"github.com/arturoeanton/repo-atlas/internal/store"
)

type client struct {
	t      *testing.T
	srv    *api.Server
	cookie string
}

func (c *client) do(method, path, body string) (int, []byte) {
	c.t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, r)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if method != http.MethodGet {
		req.Header.Set("X-Requested-With", "repoatlas")
	}
	if c.cookie != "" {
		req.Header.Set("Cookie", c.cookie)
	}
	resp, err := c.srv.App().Test(req, fiberTestConfig())
	if err != nil {
		c.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	for _, ck := range resp.Cookies() {
		if ck.Name == "ra_session" {
			c.cookie = ck.Name + "=" + ck.Value
		}
	}
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

func (c *client) json(path string, v any) {
	c.t.Helper()
	code, b := c.do(http.MethodGet, path, "")
	if code != 200 {
		c.t.Fatalf("GET %s → %d %s", path, code, b)
	}
	if err := json.Unmarshal(b, v); err != nil {
		c.t.Fatalf("GET %s: %v", path, err)
	}
}

func setup(t *testing.T) *client {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		url = "postgres://repoatlas:repoatlas@localhost:5432/repoatlas_test?sslmode=disable"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	st, err := store.Open(ctx, url)
	if err != nil {
		t.Skipf("sin base de datos de prueba (%v)", err)
	}
	t.Cleanup(st.Close)
	ctx = context.Background()
	if err := st.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("AI_PROVIDER", "none")
	t.Setenv("APP_ENV", "development")
	cfg := app.Load()
	cfg.DatabaseURL = url
	cfg.DemoReposDir, _ = filepath.Abs("../../testdata/repos")
	sealer, err := store.NewSealer(cfg.SecretKey)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := jobs.SeedDemo(ctx, &jobs.Deps{Cfg: cfg, Store: st, Sealer: sealer}); err != nil {
		t.Fatal(err)
	}
	return &client{t: t, srv: api.New(cfg, st, sealer, nil)}
}

func TestAPIDemoWorkspace(t *testing.T) {
	c := setup(t)

	if code, _ := c.do(http.MethodGet, "/api/me", ""); code != 401 {
		t.Fatalf("/api/me sin sesión: %d, quiero 401", code)
	}
	// CSRF: a mutating request without the header is rejected.
	req := httptest.NewRequest(http.MethodPost, "/api/auth/dev", nil)
	resp, err := c.srv.App().Test(req, fiberTestConfig())
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Fatalf("POST sin X-Requested-With: %d, quiero 403", resp.StatusCode)
	}
	if code, b := c.do(http.MethodPost, "/api/auth/dev", ""); code != 200 {
		t.Fatalf("dev login: %d %s", code, b)
	}

	var repos struct {
		Repos []struct {
			Name      string `json:"name"`
			Workspace string `json:"workspace"`
		} `json:"repos"`
		Total int `json:"total"`
	}
	c.json("/api/repos", &repos)
	if repos.Total < 7 {
		t.Fatalf("repos: %d, quiero ≥ 7", repos.Total)
	}

	var ws struct {
		ResultID *int64 `json:"result_id"`
		Repos    []any  `json:"repos"`
	}
	c.json("/api/workspaces/acme", &ws)
	if ws.ResultID == nil || len(ws.Repos) != 7 {
		t.Fatalf("workspace acme: %+v", ws)
	}

	var topo struct {
		Nodes []struct {
			ID string `json:"id"`
		} `json:"nodes"`
		Edges []struct {
			Kind     string `json:"kind"`
			Evidence []any  `json:"evidence"`
		} `json:"edges"`
	}
	c.json("/api/workspaces/acme/topology", &topo)
	if len(topo.Nodes) < 7 || len(topo.Edges) < 5 {
		t.Fatalf("topología pobre: %d nodos, %d aristas", len(topo.Nodes), len(topo.Edges))
	}
	for _, e := range topo.Edges {
		if len(e.Evidence) == 0 {
			t.Fatalf("arista sin evidencia: %+v", e)
		}
	}

	var flows []struct {
		ID       string `json:"id"`
		Critical bool   `json:"critical"`
	}
	c.json("/api/workspaces/acme/flows", &flows)
	critical := ""
	for _, f := range flows {
		if f.Critical {
			critical = f.ID
		}
	}
	if critical == "" {
		t.Fatal("no hay flujo crítico")
	}
	var flow map[string]any
	c.json("/api/workspaces/acme/flows/"+critical, &flow)

	var machines []struct {
		ID string `json:"id"`
	}
	c.json("/api/workspaces/acme/state-machines", &machines)
	if len(machines) == 0 {
		t.Fatal("no hay máquinas de estado")
	}
	// Ids contain ':'; the frontend sends them URL-encoded.
	var machine map[string]any
	c.json("/api/workspaces/acme/state-machines/"+strings.ReplaceAll(machines[0].ID, ":", "%3A"), &machine)

	for _, p := range []string{"/api/workspaces/acme/use-cases", "/api/workspaces/acme/theory", "/api/workspaces/acme/metrics?period=90", "/api/repos/platform-monorepo/packages"} {
		var v any
		c.json(p, &v)
	}

	// Export: mermaid for the critical flow, SVG for the topology.
	code, b := c.do(http.MethodGet, "/api/export/sequence?workspace=acme&format=mermaid&id="+critical, "")
	if code != 200 || !strings.Contains(string(b), "sequenceDiagram") {
		t.Fatalf("export mermaid: %d %.200s", code, b)
	}
	code, b = c.do(http.MethodGet, "/api/export/topology?workspace=acme&format=svg", "")
	if code != 200 || !strings.HasPrefix(strings.TrimSpace(string(b)), "<svg") {
		t.Fatalf("export svg: %d %.200s", code, b)
	}

	// C4: the whole model for Structurizr, each level as Mermaid C4 or SVG.
	for q, want := range map[string]string{
		"format=structurizr":              "workspace",
		"format=mermaid&level=context":    "C4Context",
		"format=mermaid&level=containers": "C4Container",
		"format=svg&level=context":        "<svg",
		"format=svg&level=containers":     "<svg",
	} {
		code, b = c.do(http.MethodGet, "/api/export/c4?workspace=acme&"+q, "")
		if code != 200 || !strings.Contains(string(b), want) {
			t.Fatalf("c4 %s: %d %.120s", q, code, b)
		}
	}
	if code, _ = c.do(http.MethodGet, "/api/export/c4?workspace=acme&format=svg&level=components&container=nope", ""); code != 404 {
		t.Fatalf("c4 components of an unknown container: %d", code)
	}

	// Data model («Datos»): tables, relations and sensitive points with evidence.
	var dm struct {
		Databases []any `json:"databases"`
		Tables    []struct {
			ID      string `json:"id"`
			Columns []any  `json:"columns"`
		} `json:"tables"`
		Relations []any `json:"relations"`
		Queries   []any `json:"queries"`
		Sensitive []struct {
			Rule     string `json:"rule"`
			Evidence struct {
				Path string `json:"path"`
			} `json:"evidence"`
		} `json:"sensitive"`
	}
	c.json("/api/workspaces/acme/data-model", &dm)
	if len(dm.Tables) < 3 || len(dm.Relations) < 1 || len(dm.Sensitive) < 1 || len(dm.Queries) < 1 || len(dm.Databases) < 1 {
		t.Fatalf("modelo de datos pobre: %d tablas, %d relaciones, %d sensibles, %d consultas", len(dm.Tables), len(dm.Relations), len(dm.Sensitive), len(dm.Queries))
	}
	for _, s := range dm.Sensitive {
		if s.Evidence.Path == "" {
			t.Fatalf("punto sensible sin evidencia: %+v", s)
		}
	}
	// Without AI the data-model completion is unavailable (503 with {error}).
	code, b = c.do(http.MethodPost, "/api/workspaces/acme/data-model/ai", "")
	if code != 503 || !strings.Contains(string(b), "error") {
		t.Fatalf("data-model/ai sin IA: %d %.300s", code, b)
	}
	code, b = c.do(http.MethodGet, "/api/export/data?workspace=acme&format=mermaid", "")
	if code != 200 || !strings.Contains(string(b), "erDiagram") || !strings.Contains(string(b), "customers ||--o{ invoices") {
		t.Fatalf("export data mermaid: %d %.400s", code, b)
	}
	code, b = c.do(http.MethodGet, "/api/export/data?workspace=acme&format=svg", "")
	if code != 200 || !strings.HasPrefix(strings.TrimSpace(string(b)), "<svg") {
		t.Fatalf("export data svg: %d %.200s", code, b)
	}

	// Seguridad y Calidad: findings with evidence, never a secret value.
	for _, view := range []string{"security", "quality"} {
		code, b := c.do(http.MethodGet, "/api/workspaces/acme/"+view, "")
		if code != 200 {
			t.Fatalf("%s: %d %.300s", view, code, b)
		}
		if strings.Contains(string(b), "AKIA2DEMOFAKE7Q4X9ZB") {
			t.Fatalf("%s devuelve el valor de un secreto", view)
		}
		var in struct {
			Kind    string `json:"kind"`
			Summary struct {
				Total int  `json:"total"`
				Score *int `json:"score"`
			} `json:"summary"`
			Findings []struct {
				ID       string `json:"id"`
				Evidence struct {
					Repo string `json:"repo"`
					Path string `json:"path"`
					Line int    `json:"line"`
				} `json:"evidence"`
			} `json:"findings"`
			AttackSurface struct {
				PublicEntries   []any `json:"public_entries"`
				Unauthenticated []any `json:"unauthenticated"`
				Secrets         []any `json:"secrets"`
			} `json:"attack_surface"`
		}
		if err := json.Unmarshal(b, &in); err != nil {
			t.Fatal(err)
		}
		if in.Kind != view || len(in.Findings) < 3 || in.Summary.Total != len(in.Findings) || in.Summary.Score == nil {
			t.Fatalf("%s pobre: kind=%s %d hallazgos", view, in.Kind, len(in.Findings))
		}
		for _, f := range in.Findings {
			if f.Evidence.Repo == "" || f.Evidence.Path == "" || f.Evidence.Line == 0 {
				t.Fatalf("hallazgo sin evidencia: %+v", f)
			}
		}
		if in.AttackSurface.PublicEntries == nil || in.AttackSurface.Unauthenticated == nil || in.AttackSurface.Secrets == nil {
			t.Fatalf("%s: listas null en attack_surface", view)
		}
		if view == "security" {
			if len(in.AttackSurface.Unauthenticated) == 0 || len(in.AttackSurface.Secrets) == 0 {
				t.Fatalf("superficie de ataque vacía: %+v", in.AttackSurface)
			}
			// Without AI the fix suggestion is unavailable (503 with {error}).
			code, b = c.do(http.MethodPost, "/api/workspaces/acme/findings/fix", `{"id":"`+in.Findings[0].ID+`"}`)
			if code != 503 || !strings.Contains(string(b), "error") {
				t.Fatalf("fix sin IA: %d %.300s", code, b)
			}
			if code, _ := c.do(http.MethodPost, "/api/workspaces/acme/findings/fix", `{"id":"sec:nope"}`); code != 404 {
				t.Fatalf("fix de un hallazgo inexistente: %d", code)
			}
		}
	}
	code, b = c.do(http.MethodGet, "/api/export/security?workspace=acme&format=md", "")
	if code != 200 || !strings.Contains(string(b), "# Seguridad") || strings.Contains(string(b), "AKIA2DEMOFAKE7Q4X9ZB") {
		t.Fatalf("export security md: %d %.300s", code, b)
	}

	// Rule-based troubleshooting works without AI and always cites code.
	code, b = c.do(http.MethodPost, "/api/workspaces/acme/troubleshoot", `{"symptom":"las facturas se emiten pero no se cobran"}`)
	if code != 200 || !strings.Contains(string(b), "hypotheses") {
		t.Fatalf("troubleshoot: %d %.300s", code, b)
	}

	// Files: only analyzed files of allowed repos; path traversal rejected.
	if code, _ := c.do(http.MethodGet, "/api/files?repo=api-gateway&path=../../etc/passwd", ""); code == 200 {
		t.Fatal("path traversal aceptado")
	}

	// Unknown workspace → 404.
	if code, _ := c.do(http.MethodGet, "/api/workspaces/nope", ""); code != 404 {
		t.Fatalf("workspace inexistente: %d", code)
	}
}

package api_test

// Hardening session 2 (docs/HARDENING.md): secrets and data exposure.

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/arturoeanton/repo-atlas/internal/store"
)

// Planted fake secrets (shapes the redactor and the detector know).
var planted = []string{"AKIAQWERTYUIOPASDFGH", "ghp_0123456789abcdefghijABCDEFGHIJ012345", "hunter2hunter2"}

const plantedSource = "package cfg\n\nconst aws = \"AKIAQWERTYUIOPASDFGH\"\nconst gh = \"ghp_0123456789abcdefghijABCDEFGHIJ012345\"\nconst password = \"hunter2hunter2\"\n"

func assertNoPlanted(t *testing.T, where string, body []byte) {
	t.Helper()
	for _, s := range planted {
		if strings.Contains(string(body), s) {
			t.Errorf("%s filtra %q", where, s)
		}
	}
}

// tenantWithGateway gives the tenant a workspace result in which its own
// private repo plays "api-gateway" next to the demo repos, so revoking it
// must remove api-gateway from every view while the demo repos stay.
func tenantWithGateway(t *testing.T, c *client) *tenant {
	t.Helper()
	ctx := context.Background()
	st := c.srv.Store
	tn := newTenant(t, c, "v")
	var demoID int64
	if err := st.Pool.QueryRow(ctx, `SELECT id FROM repos WHERE is_demo AND name = 'api-gateway'`).Scan(&demoID); err != nil {
		t.Fatal(err)
	}
	var raw []byte
	var wsID int64
	if err := st.Pool.QueryRow(ctx, `SELECT wr.data, w.id FROM workspace_results wr JOIN workspaces w ON w.id = wr.workspace_id
		WHERE w.slug = $1 ORDER BY wr.id DESC LIMIT 1`, tn.ws).Scan(&raw, &wsID); err != nil {
		t.Fatal(err)
	}
	var data map[string]any
	if err := json.Unmarshal(raw, &data); err != nil {
		t.Fatal(err)
	}
	swapped := false
	for _, r := range data["repos"].([]any) {
		m := r.(map[string]any)
		if int64(m["repo_id"].(float64)) == demoID {
			m["repo_id"] = tn.repoID
			swapped = true
		}
	}
	if !swapped {
		t.Fatal("api-gateway no está en el resultado de acme")
	}
	b, _ := json.Marshal(data)
	if _, err := st.Pool.Exec(ctx, `INSERT INTO workspace_results (workspace_id, analysis_id, shas, data) VALUES ($1, $2, 'x', $3)`, wsID, tn.anaID, b); err != nil {
		t.Fatal(err)
	}
	return tn
}

// gatewayMarkers only come from api-gateway's own result.
var gatewayMarkers = []string{"repo:api-gateway", `"repo":"api-gateway"`, `"name":"api-gateway"`, `"api-gateway:`, "internal/routes/invoices.go", "internal/middleware/auth.go", "cmd/gateway/main.go"}

// TestRevokedRepoHiddenInEveryView: after GitHub revokes access to a repo,
// no view of the user's own workspace (nor its exports and report) shows
// anything of it, without a new analysis.
func TestRevokedRepoHiddenInEveryView(t *testing.T) {
	c := setup(t)
	tn := tenantWithGateway(t, c)
	if code, out := tn.c.do("GET", "/api/workspaces/"+tn.ws+"/topology", ""); code != 200 || !strings.Contains(string(out), "repo:api-gateway") {
		t.Fatalf("antes de revocar: %d %.200s", code, out)
	}
	// Ids of things that belong to api-gateway, to request them directly.
	var flows []struct {
		ID   string `json:"id"`
		Repo string `json:"repo"`
	}
	_, out := tn.c.do("GET", "/api/workspaces/"+tn.ws+"/flows", "")
	_ = json.Unmarshal(out, &flows)
	var machines []struct {
		ID   string `json:"id"`
		Repo string `json:"repo"`
	}
	_, out = tn.c.do("GET", "/api/workspaces/"+tn.ws+"/state-machines", "")
	_ = json.Unmarshal(out, &machines)
	gwFlow, gwMachine := "", ""
	for _, f := range flows {
		if f.Repo == "api-gateway" {
			gwFlow = f.ID
		}
	}
	for _, m := range machines {
		if m.Repo == "api-gateway" {
			gwMachine = m.ID
		}
	}

	if err := c.srv.Store.RevokeReposExcept(context.Background(), tn.user.ID, nil); err != nil {
		t.Fatal(err)
	}
	paths := []string{}
	for _, r := range apiRoutes(t, c.srv) {
		if r.method == http.MethodGet && strings.Contains(r.path, ":ws") && !strings.HasSuffix(r.path, ".pdf") {
			paths = append(paths, fill(r.path, tn.ws))
		}
	}
	ws := "/api/workspaces/" + tn.ws
	paths = append(paths,
		ws+"/people/file?repo=api-gateway&path=internal/routes/invoices.go",
		ws+"/people/line?repo=api-gateway&path=internal/routes/invoices.go&line=1",
		"/api/export/topology?workspace="+tn.ws+"&format=svg",
		"/api/export/topology?workspace="+tn.ws+"&format=mermaid",
		"/api/export/security?workspace="+tn.ws+"&format=md",
		"/api/export/quality?workspace="+tn.ws+"&format=md",
		"/api/export/data?workspace="+tn.ws+"&format=mermaid",
	)
	if gwFlow != "" {
		paths = append(paths, ws+"/flows/"+gwFlow, "/api/export/sequence?workspace="+tn.ws+"&id="+gwFlow+"&format=mermaid")
	}
	if gwMachine != "" {
		paths = append(paths, ws+"/state-machines/"+gwMachine, "/api/export/states?workspace="+tn.ws+"&id="+gwMachine+"&format=mermaid")
	}
	for _, p := range paths {
		code, out := tn.c.do("GET", p, "")
		if code >= 500 {
			t.Errorf("GET %s: %d %.200s", p, code, out)
		}
		for _, m := range gatewayMarkers {
			if strings.Contains(string(out), m) {
				t.Errorf("GET %s muestra %q después de revocar", p, m)
			}
		}
	}
	// The C4 model is built from the same restricted view: the revoked repo
	// is not a container, a component nor a relation in any of its forms.
	for _, q := range []string{"format=structurizr", "format=mermaid&level=context", "format=mermaid&level=containers", "format=svg&level=containers"} {
		code, out := tn.c.do("GET", "/api/export/c4?workspace="+tn.ws+"&"+q, "")
		if code != 200 || strings.Contains(string(out), "api-gateway") {
			t.Errorf("C4 %s después de revocar: %d, nombra el repo revocado: %v", q, code, strings.Contains(string(out), "api-gateway"))
		}
	}
	if code, out := tn.c.do("GET", ws+"/c4", ""); code != 200 || strings.Contains(string(out), "api-gateway") || !strings.Contains(string(out), "invoices-core") {
		t.Errorf("C4 después de revocar: %d %.200s", code, out)
	}
	// The other repos are still there.
	if code, out := tn.c.do("GET", ws+"/topology", ""); code != 200 || !strings.Contains(string(out), "repo:invoices-core") {
		t.Errorf("topología sin los repos visibles: %d %.200s", code, out)
	}
	if code, out := tn.c.do("GET", ws+"/report.md", ""); code != 200 || !strings.Contains(string(out), "invoices-core") {
		t.Errorf("informe: %d %.200s", code, out)
	}
}

// TestFileViewerMasksSecrets: /api/files masks secret-shaped values by
// default and returns the stored file with reveal=1 (decision in
// docs/DECISIONS.md).
func TestFileViewerMasksSecrets(t *testing.T) {
	c := setup(t)
	tn := newTenant(t, c, "f")
	ctx := context.Background()
	var sha string
	if err := c.srv.Store.Pool.QueryRow(ctx, `SELECT commit_sha FROM repo_results WHERE repo_id = $1 LIMIT 1`, tn.repoID).Scan(&sha); err != nil {
		t.Fatal(err)
	}
	if _, err := c.srv.Store.Pool.Exec(ctx, `INSERT INTO repo_files (repo_id, commit_sha, path, content) VALUES ($1, $2, 'cfg/planted.go', $3)`, tn.repoID, sha, plantedSource); err != nil {
		t.Fatal(err)
	}
	p := "/api/files?repo=" + strconv.FormatInt(tn.repoID, 10) + "&path=cfg/planted.go"
	code, out := tn.c.do("GET", p, "")
	if code != 200 {
		t.Fatalf("%d %s", code, out)
	}
	assertNoPlanted(t, "/api/files", out)
	var f struct {
		Masked int      `json:"masked"`
		Lines  []string `json:"lines"`
	}
	_ = json.Unmarshal(out, &f)
	if f.Masked != 3 || len(f.Lines) != 6 {
		t.Errorf("masked %d lines %d", f.Masked, len(f.Lines))
	}
	_, out = tn.c.do("GET", p+"&reveal=1", "")
	if !strings.Contains(string(out), "hunter2hunter2") {
		t.Errorf("reveal=1 no muestra el archivo: %s", out)
	}
}

// TestAICacheNeverStoresSecrets: whatever an AI answer carries, ai_cache
// holds it masked and serves it masked (also entries written before).
func TestAICacheNeverStoresSecrets(t *testing.T) {
	c := setup(t)
	ctx := context.Background()
	key := "test:secrets:" + strconv.FormatInt(int64(len(t.Name())), 10)
	t.Cleanup(func() {
		_, _ = c.srv.Store.Pool.Exec(context.Background(), `DELETE FROM ai_cache WHERE key LIKE 'test:secrets:%'`)
	})
	val, _ := json.Marshal(map[string]string{"answer": "la clave es AKIAQWERTYUIOPASDFGH y password=\"hunter2hunter2\""})
	c.srv.Agent.Cache.Put(ctx, key, "agent", val)
	var stored []byte
	if err := c.srv.Store.Pool.QueryRow(ctx, `SELECT value FROM ai_cache WHERE key = $1`, key).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	assertNoPlanted(t, "ai_cache", stored)
	// An entry stored raw (before the redaction) is masked when read.
	if _, err := c.srv.Store.Pool.Exec(ctx, `UPDATE ai_cache SET value = $2 WHERE key = $1`, key, val); err != nil {
		t.Fatal(err)
	}
	got, ok := c.srv.Agent.Cache.Get(ctx, key)
	if !ok {
		t.Fatal("no se leyó la caché")
	}
	assertNoPlanted(t, "ai_cache (lectura)", got)
}

// TestReportAndViewsMaskSecrets: repo-derived text with a secret shape is
// masked in JSON views and in the Markdown/HTML report. The workspace name
// stands in for any repo-derived string (it reaches both).
func TestReportAndViewsMaskSecrets(t *testing.T) {
	c := setup(t)
	tn := newTenant(t, c, "m")
	if _, err := c.srv.Store.Pool.Exec(context.Background(), `UPDATE workspaces SET name = $2 WHERE slug = $1`, tn.ws, "acme AKIAQWERTYUIOPASDFGH ghp_0123456789abcdefghijABCDEFGHIJ012345"); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"", "/report.md", "/report.html"} {
		code, out := tn.c.do("GET", "/api/workspaces/"+tn.ws+p, "")
		if code != 200 {
			t.Fatalf("GET %s: %d", p, code)
		}
		assertNoPlanted(t, "GET "+p, out)
		if !strings.Contains(string(out), "«redactado»") {
			t.Errorf("GET %s: no se ve la marca de redacción", p)
		}
	}
}

// TestRotateTokens: `api rotate-key` re-seals tokens (legacy and old-key)
// with the current key; a token sealed for another user does not open.
func TestRotateTokens(t *testing.T) {
	c := setup(t)
	ctx := context.Background()
	st := c.srv.Store
	tn := newTenant(t, c, "k")
	old, _ := store.NewSealer("clave vieja de prueba 0123456789abcdef")
	sealed, _ := old.Seal(store.TokenSubject(tn.user.GithubID.Int64), "ghp_rotate_me")
	if _, err := st.Pool.Exec(ctx, `UPDATE users SET token_enc = $2 WHERE id = $1`, tn.user.ID, sealed); err != nil {
		t.Fatal(err)
	}
	cur, _ := store.NewSealer("clave nueva de prueba 0123456789abcdef", "clave vieja de prueba 0123456789abcdef")
	if _, _, _, err := st.RotateTokens(ctx, cur); err != nil {
		t.Fatal(err)
	}
	var now []byte
	if err := st.Pool.QueryRow(ctx, `SELECT token_enc FROM users WHERE id = $1`, tn.user.ID).Scan(&now); err != nil {
		t.Fatal(err)
	}
	fresh, _ := store.NewSealer("clave nueva de prueba 0123456789abcdef")
	if got, err := fresh.Open(store.TokenSubject(tn.user.GithubID.Int64), now); err != nil || got != "ghp_rotate_me" {
		t.Fatalf("después de rotar: %q %v", got, err)
	}
	if _, err := fresh.Open(store.TokenSubject(tn.user.GithubID.Int64+1), now); err == nil {
		t.Fatal("el token abre para otro usuario")
	}
}

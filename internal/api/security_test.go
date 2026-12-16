package api_test

// Hardening session 1 (docs/HARDENING.md): authorization between users,
// sessions, OAuth, CSRF/CORS, headers and limits, against the real app.

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/arturoeanton/repo-atlas/internal/api"
	"github.com/arturoeanton/repo-atlas/internal/github"
	"github.com/arturoeanton/repo-atlas/internal/store/db"
)

// publicRoutes may answer without a session. Any other /api route must
// require one: a new route that forgets requireUser fails TestRoutesNeedAuth.
var publicRoutes = map[string]bool{
	"GET /api/health":               true,
	"GET /api/auth/config":          true,
	"GET /api/auth/github":          true,
	"GET /api/auth/github/callback": true,
	"POST /api/auth/token":          true,
	"POST /api/auth/dev":            true,
	"POST /api/auth/logout":         true,
	"GET /api/auth/ticket":          true,
}

type route struct{ method, path string }

func apiRoutes(t *testing.T, srv *api.Server) []route {
	t.Helper()
	seen := map[route]bool{}
	var out []route
	for _, r := range srv.App().GetRoutes(true) {
		if !strings.HasPrefix(r.Path, "/api") || r.Method == http.MethodHead || r.Method == http.MethodOptions || r.Method == "CONNECT" || r.Method == "TRACE" {
			continue
		}
		k := route{r.Method, r.Path}
		if !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	if len(out) < 20 {
		t.Fatalf("muy pocas rutas enumeradas: %d", len(out))
	}
	return out
}

// fill replaces path parameters with concrete values.
func fill(path, ws string) string {
	var parts []string
	for _, p := range strings.Split(path, "/") {
		switch {
		case p == ":ws":
			p = ws
		case p == ":view":
			p = "topology"
		case strings.HasPrefix(p, ":") || p == "*":
			p = "1"
		}
		parts = append(parts, p)
	}
	return strings.Join(parts, "/")
}

func TestRoutesNeedAuth(t *testing.T) {
	c := setup(t)
	anon := &client{t: t, srv: c.srv}
	for _, r := range apiRoutes(t, c.srv) {
		if publicRoutes[r.method+" "+r.path] {
			continue
		}
		body := ""
		if r.method != http.MethodGet {
			body = "{}"
		}
		code, b := anon.do(r.method, fill(r.path, "acme")+"?workspace=acme&repo=1&path=a", body)
		if code != http.StatusUnauthorized {
			t.Errorf("%s %s sin sesión: %d %.120s (quiero 401; si es pública, agrégala a publicRoutes)", r.method, r.path, code, b)
		}
	}
}

// tenant is a GitHub-like user with its own private repo and workspace.
type tenant struct {
	c      *client
	user   db.User
	repoID int64
	repo   string // repo name
	full   string // full name
	ws     string // workspace slug
	anaID  int64
}

func newTenant(t *testing.T, c *client, tag string) *tenant {
	t.Helper()
	ctx := context.Background()
	st := c.srv.Store
	n := time.Now().UnixNano() % 1_000_000_000
	login := fmt.Sprintf("sec-%s-%d", tag, n)
	u, err := st.UpsertGitHubUser(ctx, db.UpsertUserParams{GithubID: pgtype.Int8{Int64: 7_000_000_000 + n*10 + int64(len(tag)), Valid: true}, Login: login, Name: login})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := api.NewSessionToken(ctx, st, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	tn := &tenant{c: &client{t: t, srv: c.srv, cookie: "ra_session=" + raw}, user: u, ws: login + "-ws", repo: "secrepo", full: login + "/secrepo"}
	t.Cleanup(func() {
		ctx := context.Background()
		_, _ = st.Pool.Exec(ctx, `DELETE FROM workspaces WHERE slug = $1`, tn.ws)
		_, _ = st.Pool.Exec(ctx, `DELETE FROM repos WHERE full_name = $1`, tn.full)
		_, _ = st.Pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, u.ID)
	})
	// A private repo with the files and result of a demo repo.
	var demoID int64
	if err := st.Pool.QueryRow(ctx, `SELECT id FROM repos WHERE is_demo AND name = 'api-gateway'`).Scan(&demoID); err != nil {
		t.Fatal(err)
	}
	if err := st.Pool.QueryRow(ctx, `INSERT INTO repos (owner, name, full_name, private) VALUES ($1, $2, $3, true) RETURNING id`, login, tn.repo, tn.full).Scan(&tn.repoID); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO repo_results (repo_id, commit_sha, data) SELECT $1, commit_sha, data FROM repo_results WHERE repo_id = $2`,
		`INSERT INTO repo_files (repo_id, commit_sha, path, content) SELECT $1, commit_sha, path, content FROM repo_files WHERE repo_id = $2`,
	} {
		if _, err := st.Pool.Exec(ctx, q, tn.repoID, demoID); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.GrantRepo(ctx, db.GrantRepoParams{UserID: u.ID, RepoID: tn.repoID}); err != nil {
		t.Fatal(err)
	}
	// Its own workspace with a finished result (a copy of the demo one).
	var wsID int64
	if err := st.Pool.QueryRow(ctx, `INSERT INTO workspaces (slug, name, owner_id) VALUES ($1, $1, $2) RETURNING id`, tn.ws, u.ID).Scan(&wsID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Pool.Exec(ctx, `INSERT INTO workspace_repos (workspace_id, repo_id) VALUES ($1, $2)`, wsID, tn.repoID); err != nil {
		t.Fatal(err)
	}
	if err := st.Pool.QueryRow(ctx, `INSERT INTO analyses (workspace_id, created_by, status) VALUES ($1, $2, 'done') RETURNING id`, wsID, u.ID).Scan(&tn.anaID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Pool.Exec(ctx, `INSERT INTO workspace_results (workspace_id, analysis_id, shas, data)
		SELECT $1, $2, wr.shas, wr.data FROM workspace_results wr JOIN workspaces w ON w.id = wr.workspace_id
		WHERE w.slug = 'acme' ORDER BY wr.id DESC LIMIT 1`, wsID, tn.anaID); err != nil {
		t.Fatal(err)
	}
	return tn
}

func (tn *tenant) file(t *testing.T) string {
	t.Helper()
	var p string
	if err := tn.c.srv.Store.Pool.QueryRow(context.Background(), `SELECT path FROM repo_files WHERE repo_id = $1 ORDER BY path LIMIT 1`, tn.repoID).Scan(&p); err != nil {
		t.Fatal(err)
	}
	return p
}

// TestTwoUserIsolation: user B never sees anything of user A, and every
// workspace-scoped route answers B exactly like a missing workspace.
func TestTwoUserIsolation(t *testing.T) {
	c := setup(t)
	a, b := newTenant(t, c, "a"), newTenant(t, c, "b")
	const missing = "el workspace no existe"

	for _, r := range apiRoutes(t, c.srv) {
		if !strings.Contains(r.path, ":ws") {
			continue
		}
		body := ""
		if r.method != http.MethodGet {
			body = "{}"
		}
		p := fill(r.path, a.ws)
		code, out := b.c.do(r.method, p, body)
		if code != http.StatusNotFound || !strings.Contains(string(out), missing) {
			t.Errorf("B %s %s: %d %.160s (quiero 404 %q)", r.method, p, code, out, missing)
		}
		if strings.Contains(string(out), a.full) {
			t.Errorf("B %s %s filtra datos de A", r.method, p)
		}
		// The owner reaches the handler (whatever its own answer is).
		if code, out := a.c.do(r.method, p, body); code == http.StatusUnauthorized || strings.Contains(string(out), missing) {
			t.Errorf("A %s %s: %d %.160s", r.method, p, code, out)
		}
	}

	path := a.file(t)
	id := strconv.FormatInt(a.repoID, 10)
	checks := []struct {
		method, path, body string
	}{
		{"GET", "/api/analyses/" + strconv.FormatInt(a.anaID, 10), ""},
		{"GET", "/api/files?repo=" + id + "&path=" + path, ""},
		{"GET", "/api/files?repo=" + a.full + "&path=" + path, ""},
		{"GET", "/api/repos/" + id + "/packages", ""},
		{"GET", "/api/export/packages?id=" + id + "&format=mermaid", ""},
		{"GET", "/api/export/topology?workspace=" + a.ws + "&format=svg", ""},
		{"GET", "/api/export/security?workspace=" + a.ws + "&format=md", ""},
		{"GET", "/api/export/data?workspace=" + a.ws + "&format=mermaid", ""},
		{"POST", "/api/analyses", `{"workspace":"` + a.ws + `"}`},
		{"POST", "/api/analyses", `{"repo_ids":[` + id + `]}`},
	}
	for _, ch := range checks {
		code, out := b.c.do(ch.method, ch.path, ch.body)
		if code != http.StatusNotFound {
			t.Errorf("B %s %s: %d %.200s (quiero 404)", ch.method, ch.path, code, out)
		}
		if strings.Contains(string(out), a.full) || strings.Contains(string(out), a.user.Login) {
			t.Errorf("B %s %s revela el repo o el usuario de A: %.200s", ch.method, ch.path, out)
		}
	}
	// The owner can read them.
	for _, p := range []string{"/api/analyses/" + strconv.FormatInt(a.anaID, 10), "/api/files?repo=" + id + "&path=" + path, "/api/workspaces/" + a.ws} {
		if code, out := a.c.do("GET", p, ""); code != 200 {
			t.Errorf("A GET %s: %d %.200s", p, code, out)
		}
	}
	// B's listings never mention A.
	for _, p := range []string{"/api/repos", "/api/workspaces"} {
		_, out := b.c.do("GET", p, "")
		if strings.Contains(string(out), a.full) || strings.Contains(string(out), a.ws) {
			t.Errorf("B GET %s lista recursos de A", p)
		}
	}
	// The demo workspace is readable by every logged-in user.
	for _, x := range []*tenant{a, b} {
		if code, _ := x.c.do("GET", "/api/workspaces/acme", ""); code != 200 {
			t.Errorf("%s no ve el workspace de demo: %d", x.user.Login, code)
		}
	}
}

// A repo name shared by two tenants resolves to the caller's own repo.
func TestRepoNameResolvesToVisibleRepo(t *testing.T) {
	c := setup(t)
	a, b := newTenant(t, c, "na"), newTenant(t, c, "nb") // both own a "secrepo"
	path := a.file(t)
	for _, x := range []*tenant{a, b} {
		code, out := x.c.do("GET", "/api/files?repo=secrepo&path="+path, "")
		if code != 200 {
			t.Fatalf("%s GET /api/files?repo=secrepo: %d %.200s", x.user.Login, code, out)
		}
	}
}

func TestFileAccessValidation(t *testing.T) {
	c := setup(t)
	a := newTenant(t, c, "f")
	id := strconv.FormatInt(a.repoID, 10)
	for _, p := range []string{"../../etc/passwd", "/etc/passwd", "a/../../b", `a\..\b`, "a%00b", strings.Repeat("a/", 600)} {
		if code, _ := a.c.do("GET", "/api/files?repo="+id+"&path="+p, ""); code != 404 {
			t.Errorf("path %q: %d, quiero 404", p, code)
		}
	}
}

// rawResp is a response whose body was already read and closed.
type rawResp struct {
	StatusCode int
	Header     http.Header
	cookies    []*http.Cookie
}

func cookieOf(resp rawResp, name string) *http.Cookie {
	for _, ck := range resp.cookies {
		if ck.Name == name {
			return ck
		}
	}
	return nil
}

func raw(t *testing.T, srv *api.Server, method, path, cookie string, hdr map[string]string) rawResp {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	if method != http.MethodGet {
		req.Header.Set("X-Requested-With", "repoatlas")
	}
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := srv.App().Test(req, fiberTestConfig())
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	return rawResp{StatusCode: resp.StatusCode, Header: resp.Header, cookies: resp.Cookies()}
}

func TestSessionLifecycle(t *testing.T) {
	c := setup(t)
	resp := raw(t, c.srv, "POST", "/api/auth/dev", "", nil)
	ck := cookieOf(resp, "ra_session")
	if resp.StatusCode != 200 || ck == nil {
		t.Fatalf("dev login: %d", resp.StatusCode)
	}
	if !ck.HttpOnly || ck.SameSite != http.SameSiteLaxMode || ck.Secure {
		t.Fatalf("flags de la cookie (http): %+v", ck)
	}
	if len(ck.Value) < 43 { // 32 random bytes, base64url
		t.Fatalf("id de sesión corto: %d", len(ck.Value))
	}
	first := "ra_session=" + ck.Value
	// Logging in again with a session rotates it: the old id dies (fixation).
	resp = raw(t, c.srv, "POST", "/api/auth/dev", first, nil)
	second := cookieOf(resp, "ra_session")
	if second == nil || second.Value == ck.Value {
		t.Fatal("el login no rotó la sesión")
	}
	if r := raw(t, c.srv, "GET", "/api/me", first, nil); r.StatusCode != 401 {
		t.Fatalf("la sesión anterior sigue viva: %d", r.StatusCode)
	}
	cur := "ra_session=" + second.Value
	if r := raw(t, c.srv, "GET", "/api/me", cur, nil); r.StatusCode != 200 {
		t.Fatalf("sesión nueva: %d", r.StatusCode)
	}
	// Logout invalidates it on the server, not only in the browser.
	if r := raw(t, c.srv, "POST", "/api/auth/logout", cur, nil); r.StatusCode != 200 {
		t.Fatalf("logout: %d", r.StatusCode)
	}
	if r := raw(t, c.srv, "GET", "/api/me", cur, nil); r.StatusCode != 401 {
		t.Fatalf("la sesión sobrevive al logout: %d", r.StatusCode)
	}
	// Behind https the cookie is Secure.
	c.srv.Cfg.WebURL = "https://atlas.example.com"
	if ck := cookieOf(raw(t, c.srv, "POST", "/api/auth/dev", "", nil), "ra_session"); ck == nil || !ck.Secure {
		t.Fatalf("cookie sin Secure detrás de https: %+v", ck)
	}
}

func TestDevLoginDisabled(t *testing.T) {
	c := setup(t)
	c.srv.Cfg.DevLogin = false
	// GITHUB_TOKEN alone must not let anyone in as its owner.
	c.srv.Cfg.GitHubToken = "ghp_not_a_real_token"
	if r := raw(t, c.srv, "POST", "/api/auth/dev", "", nil); r.StatusCode != 403 || cookieOf(r, "ra_session") != nil {
		t.Fatalf("dev login desactivado: %d", r.StatusCode)
	}
	var cfg struct {
		DevToken bool `json:"dev_token"`
		Demo     bool `json:"demo"`
	}
	c.json("/api/auth/config", &cfg)
	if cfg.DevToken || cfg.Demo {
		t.Fatalf("auth/config anuncia el modo desarrollo: %+v", cfg)
	}
}

func TestTicketSingleUse(t *testing.T) {
	c := setup(t)
	a := newTenant(t, c, "t")
	rawTok, err := api.NewSessionToken(context.Background(), c.srv.Store, a.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	r := raw(t, c.srv, "GET", "/api/auth/ticket?t="+rawTok, "", nil)
	ck := cookieOf(r, "ra_session")
	if r.StatusCode/100 != 3 || ck == nil || ck.Value == rawTok || !strings.HasSuffix(r.Header.Get("Location"), "/repos") {
		t.Fatalf("ticket: %d %+v %s", r.StatusCode, ck, r.Header.Get("Location"))
	}
	if r := raw(t, c.srv, "GET", "/api/me", "ra_session="+ck.Value, nil); r.StatusCode != 200 {
		t.Fatalf("sesión del ticket: %d", r.StatusCode)
	}
	// Consumed: neither the link nor the raw token work again.
	if r := raw(t, c.srv, "GET", "/api/auth/ticket?t="+rawTok, "", nil); !strings.Contains(r.Header.Get("Location"), "error=ticket") {
		t.Fatalf("ticket reutilizable: %s", r.Header.Get("Location"))
	}
	if r := raw(t, c.srv, "GET", "/api/me", "ra_session="+rawTok, nil); r.StatusCode != 401 {
		t.Fatalf("el token del ticket sigue siendo una sesión: %d", r.StatusCode)
	}
}

func TestOAuthStateAndNext(t *testing.T) {
	c := setup(t)
	c.srv.OAuth = github.NewOAuth("client", "secret", "http://localhost:8080/api/auth/github/callback")
	// Raw query values (decoded once by the server) and values escaped as a
	// browser would send them.
	rawNext := []string{"%2F%2Fevil.com", "%2F%5Cevil.com", "/%09/evil.com", "%2F%0A%2Fevil.com"}
	for _, n := range []string{"//evil.com", "/\\evil.com", "%2F%2Fevil.com", "/%2F%2Fevil.com", "javascript:alert(1)", "https://evil.com", "/\t/evil.com", "/\\/evil.com", "evil.com"} {
		rawNext = append(rawNext, url.QueryEscape(n))
	}
	for _, next := range rawNext {
		r := raw(t, c.srv, "GET", "/api/auth/github?next="+next, "", nil)
		if ck := cookieOf(r, "ra_oauth_next"); ck != nil {
			t.Errorf("next=%q aceptado: %q", next, ck.Value)
		}
	}
	r := raw(t, c.srv, "GET", "/api/auth/github?next=/w/acme/topology", "", nil)
	state := cookieOf(r, "ra_oauth_state")
	if state == nil || len(state.Value) < 64 || !state.HttpOnly {
		t.Fatalf("state: %+v", state)
	}
	if n := cookieOf(r, "ra_oauth_next"); n == nil || n.Value != "/w/acme/topology" {
		t.Fatalf("next válido rechazado: %+v", n)
	}
	if !strings.Contains(r.Header.Get("Location"), "state="+state.Value) {
		t.Fatalf("el state no viaja a GitHub: %s", r.Header.Get("Location"))
	}
	// A mismatching state is rejected and the state cookie is cleared (single use).
	r = raw(t, c.srv, "GET", "/api/auth/github/callback?code=x&state=nope", "ra_oauth_state="+state.Value, nil)
	if !strings.Contains(r.Header.Get("Location"), "error=state") {
		t.Fatalf("state distinto aceptado: %s", r.Header.Get("Location"))
	}
	if ck := cookieOf(r, "ra_oauth_state"); ck == nil || ck.Value != "" {
		t.Fatalf("la cookie de state no se borra: %+v", ck)
	}
	r = raw(t, c.srv, "GET", "/api/auth/github/callback?code=x", "", nil)
	if !strings.Contains(r.Header.Get("Location"), "error=state") {
		t.Fatalf("callback sin state aceptado: %s", r.Header.Get("Location"))
	}
}

func TestSecurityHeadersAndCORS(t *testing.T) {
	c := setup(t)
	r := raw(t, c.srv, "GET", "/api/health", "", map[string]string{"Origin": "https://evil.com"})
	want := map[string]string{
		"X-Content-Type-Options": "nosniff",
		"X-Frame-Options":        "DENY",
		"Referrer-Policy":        "no-referrer",
	}
	for k, v := range want {
		if r.Header.Get(k) != v {
			t.Errorf("%s = %q, quiero %q", k, r.Header.Get(k), v)
		}
	}
	if csp := r.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "frame-ancestors 'none'") || !strings.Contains(csp, "default-src 'none'") {
		t.Errorf("CSP: %q", csp)
	}
	if r.Header.Get("Access-Control-Allow-Origin") != "" || r.Header.Get("Access-Control-Allow-Credentials") != "" {
		t.Errorf("CORS abierto: %v", r.Header)
	}
	if r.Header.Get("Server") != "" || r.Header.Get("X-Powered-By") != "" {
		t.Errorf("filtra la versión del servidor: %q", r.Header.Get("Server"))
	}
	// A cross-site form cannot add the CSRF header: rejected on every mutating route.
	for _, rt := range apiRoutes(t, c.srv) {
		if rt.method == http.MethodGet {
			continue
		}
		req := httptest.NewRequest(rt.method, fill(rt.path, "acme"), strings.NewReader("a=b"))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := c.srv.App().Test(req, fiberTestConfig())
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != 403 {
			t.Errorf("%s %s sin X-Requested-With: %d, quiero 403", rt.method, rt.path, resp.StatusCode)
		}
	}
}

func TestInputLimits(t *testing.T) {
	c := setup(t)
	if code, b := c.do("POST", "/api/auth/dev", ""); code != 200 {
		t.Fatalf("dev login: %d %s", code, b)
	}
	// Body over 1 MiB.
	// Body over 1 MiB: fasthttp rejects it before any handler (413, or the
	// connection is closed, which the test client reports as an error).
	big := `{"message":"` + strings.Repeat("a", 1<<20+10) + `"}`
	req := httptest.NewRequest("POST", "/api/workspaces/acme/agent", strings.NewReader(big))
	req.Header.Set("X-Requested-With", "repoatlas")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cookie", c.cookie)
	if resp, err := c.srv.App().Test(req, fiberTestConfig()); err == nil {
		_ = resp.Body.Close()
		if resp.StatusCode != 413 {
			t.Errorf("cuerpo de más de 1 MiB: %d, quiero 413", resp.StatusCode)
		}
	} else if !strings.Contains(err.Error(), "body size exceeds") {
		t.Errorf("cuerpo de más de 1 MiB: %v", err)
	}
	// Agent question over the cap.
	long := `{"message":"` + strings.Repeat("á", 4001) + `"}`
	if code, _ := c.do("POST", "/api/workspaces/acme/agent", long); code != 413 {
		t.Errorf("pregunta larga: %d, quiero 413", code)
	}
	// Too many repos in one analysis.
	ids := make([]string, 51)
	for i := range ids {
		ids[i] = strconv.Itoa(1_000_000 + i)
	}
	if code, _ := c.do("POST", "/api/analyses", `{"repo_ids":[`+strings.Join(ids, ",")+`]}`); code != 400 {
		t.Errorf("51 repos: %d, quiero 400", code)
	}
	// Malformed workspace slugs never reach the database.
	for _, ws := range []string{"..%2F..%2Fetc", strings.Repeat("a", 200), "ACME", "acme%27--"} {
		if code, _ := c.do("GET", "/api/workspaces/"+ws, ""); code != 404 {
			t.Errorf("slug %q: %d, quiero 404", ws, code)
		}
	}
	if code, _ := c.do("GET", "/api/workspaces/acme/metrics?repos="+strings.Repeat("x,", 60), ""); code != 400 {
		t.Errorf("filtro de 60 repos: %d, quiero 400", code)
	}
}

func TestRateLimitExpensiveEndpoints(t *testing.T) {
	c := setup(t)
	if code, b := c.do("POST", "/api/auth/dev", ""); code != 200 {
		t.Fatalf("dev login: %d %s", code, b)
	}
	got429 := false
	for i := 0; i < 8; i++ {
		code, _ := c.do("POST", "/api/analyses", `{}`)
		if code == 429 {
			got429 = true
			break
		}
	}
	if !got429 {
		t.Fatal("POST /api/analyses sin límite de frecuencia")
	}
	got429 = false
	for i := 0; i < 14; i++ {
		code, _ := c.do("POST", "/api/workspaces/acme/agent", `{}`)
		if code == 429 {
			got429 = true
			break
		}
	}
	if !got429 {
		t.Fatal("POST …/agent sin límite de frecuencia")
	}
}

// A GitHub account whose login matches the demo user must not inherit it.
func TestGitHubLoginCannotTakeOverDemoUser(t *testing.T) {
	c := setup(t)
	ctx := context.Background()
	demo, err := c.srv.Store.DemoUser(ctx)
	if err != nil {
		t.Fatal(err)
	}
	gid := 8_000_000_000 + time.Now().UnixNano()%1_000_000_000
	gh, err := c.srv.Store.UpsertGitHubUser(ctx, db.UpsertUserParams{GithubID: pgtype.Int8{Int64: gid, Valid: true}, Login: "demo", Name: "Impostor", TokenEnc: []byte("x")})
	if err != nil {
		t.Fatal(err)
	}
	if gh.ID == demo.ID || gh.IsDemo {
		t.Fatalf("la cuenta de GitHub «demo» tomó el usuario demo: %+v", gh)
	}
	again, err := c.srv.Store.DemoUser(ctx)
	if err != nil || again.ID != demo.ID || len(again.TokenEnc) != 0 {
		t.Fatalf("usuario demo alterado: %+v %v", again, err)
	}
	// Same GitHub id, new login (rename on GitHub): same row.
	gh2, err := c.srv.Store.UpsertGitHubUser(ctx, db.UpsertUserParams{GithubID: pgtype.Int8{Int64: gid, Valid: true}, Login: fmt.Sprintf("renamed-%d", gid), Name: "x"})
	if err != nil || gh2.ID != gh.ID || string(gh2.TokenEnc) != "x" {
		t.Fatalf("renombre: %+v %v", gh2, err)
	}
	_, _ = c.srv.Store.Pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, gh.ID)
}

// Access revoked on GitHub (repo missing from the next sync) is revoked here.
func TestRevokedRepoIsHidden(t *testing.T) {
	c := setup(t)
	a := newTenant(t, c, "r")
	p := "/api/files?repo=" + strconv.FormatInt(a.repoID, 10) + "&path=" + a.file(t)
	if code, _ := a.c.do("GET", p, ""); code != 200 {
		t.Fatalf("antes de revocar: %d", code)
	}
	if err := c.srv.Store.RevokeReposExcept(context.Background(), a.user.ID, nil); err != nil {
		t.Fatal(err)
	}
	if code, _ := a.c.do("GET", p, ""); code != 404 {
		t.Fatalf("después de revocar: %d, quiero 404", code)
	}
}

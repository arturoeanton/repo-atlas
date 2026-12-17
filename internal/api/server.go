// Package api is the REST + SSE API (Fiber v3).
package api

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/recover"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/riverqueue/river"

	"github.com/arturoeanton/repo-atlas/internal/ai"
	"github.com/arturoeanton/repo-atlas/internal/app"
	"github.com/arturoeanton/repo-atlas/internal/github"
	"github.com/arturoeanton/repo-atlas/internal/jobs"
	"github.com/arturoeanton/repo-atlas/internal/redact"
	"github.com/arturoeanton/repo-atlas/internal/store"
	"github.com/arturoeanton/repo-atlas/internal/store/db"
)

const sessionCookie = "ra_session"

// Server holds the API dependencies.
type Server struct {
	Cfg    app.Config
	Store  *store.Store
	Sealer *store.Sealer
	OAuth  *github.OAuth
	Jobs   *river.Client[pgx.Tx] // nil: analyses run in-process (tests, no worker)
	AI     *ai.Selector
	Agent  *ai.Agent
	Loader *Loader
	// RunInline executes analyses in a goroutine when there is no queue.
	RunInline func(ctx context.Context, analysisID int64)

	limiter *limiter // rate limits and SSE streams; shared by every App()
	// summaries runs the AI «Resumen» generations one at a time.
	summaries summaryQueue
	limOnce   sync.Once
	// bg runs work that outlives a request (bounded, cancellable, see background.go).
	bg       *background
	lastReap atomic.Int64
}

// New builds the server.
func New(cfg app.Config, st *store.Store, sealer *store.Sealer, jobsClient *river.Client[pgx.Tx]) *Server {
	sel := ai.NewSelector(cfg.AI)
	s := &Server{Cfg: cfg, Store: st, Sealer: sealer, Jobs: jobsClient, AI: sel,
		OAuth:  github.NewOAuth(cfg.GitHubClientID, cfg.GitHubSecret, cfg.APIURL+"/api/auth/github/callback"),
		Loader: NewLoader(st), limiter: newLimiter(), bg: newBackground(cfg.AIBackground)}
	s.Agent = &ai.Agent{Sel: sel, Cache: &dbCache{st}}
	if st != nil {
		// UI settings (ai_settings) override the environment, live.
		sel.SetSource(s.aiSource, aiSettingsPoll)
	}
	return s
}

// App returns the Fiber application with all routes.
func (s *Server) App() *fiber.App {
	a := fiber.New(fiber.Config{
		AppName:      "RepoAtlas",
		BodyLimit:    1 << 20,
		ErrorHandler: errorHandler,
		ReadTimeout:  30 * time.Second,
	})
	a.Use(recover.New())
	a.Use(securityHeaders)
	if s.cookieSecure() {
		// Served over https: browsers must never downgrade to http.
		a.Use(func(c fiber.Ctx) error {
			c.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
			return c.Next()
		})
	}
	a.Use(s.csrf)
	a.Use(s.loadUser)

	api := a.Group("/api")
	api.Get("/health", func(c fiber.Ctx) error { return c.JSON(fiber.Map{"ok": true}) })
	api.Get("/auth/config", s.authConfig)
	api.Get("/auth/github", s.oauthStart)
	api.Get("/auth/github/callback", s.oauthCallback)
	api.Post("/auth/token", s.rateLimit("login"), s.tokenLogin)
	api.Post("/auth/dev", s.rateLimit("login"), s.devLogin)
	api.Post("/auth/logout", s.logout)
	api.Get("/auth/ticket", s.rateLimit("login"), s.ticket)

	authed := api.Group("", s.requireUser)
	authed.Get("/me", s.me)
	// Provider checks reveal hosts and errors: only for logged-in users.
	authed.Get("/ai/status", s.aiStatus)
	authed.Get("/ai/settings", s.getAISettings)
	authed.Put("/ai/settings", s.requireAIAdmin, s.rateLimit("aiconfig"), s.putAISettings)
	authed.Delete("/ai/settings", s.requireAIAdmin, s.rateLimit("aiconfig"), s.deleteAISettings)
	authed.Post("/ai/models", s.requireAIAdmin, s.rateLimit("aiconfig"), s.aiModels)
	authed.Post("/ai/test", s.requireAIAdmin, s.rateLimit("ai"), s.aiTest)
	authed.Get("/repos", s.listRepos)
	authed.Post("/repos/sync", s.rateLimit("sync"), s.syncRepos)
	authed.Get("/repos/:id/packages", redactResponse, s.repoPackages)
	authed.Post("/analyses", s.rateLimit("analysis"), s.createAnalysis)
	authed.Get("/analyses/:id", s.getAnalysis)
	authed.Get("/workspaces", s.listWorkspaces)
	authed.Get("/files", s.getFile)
	authed.Get("/export/:view", redactResponse, s.export)

	// Views built from repo content: secret-shaped values are masked in the
	// response (redact.go). /api/files has its own masking with «Mostrar».
	ws := authed.Group("/workspaces/:ws", redactResponse, s.loadWorkspace)
	ws.Get("", s.workspaceInfo)
	ws.Get("/topology", s.topology)
	ws.Get("/c4", s.c4)
	ws.Put("/c4/edits", s.setC4Edit)
	ws.Put("/links", s.setLink)
	ws.Get("/mentions", s.mentions)
	ws.Get("/flows", s.flowList)
	ws.Get("/flows/ai", s.urlsAIStatus)
	ws.Post("/flows/ai", s.rateLimit("ai"), s.urlsAI)
	ws.Get("/flows/:id", s.flowDetail)
	ws.Get("/state-machines", s.machineList)
	ws.Get("/state-machines/ai", s.statesAIStatus)
	ws.Post("/state-machines/ai", s.rateLimit("ai"), s.statesAI)
	ws.Get("/state-machines/:id", s.machineDetail)
	ws.Get("/use-cases", s.useCases)
	ws.Get("/data-model", s.dataModel)
	ws.Get("/classes", s.classDiagram)
	ws.Post("/data-model/ai", s.rateLimit("ai"), s.dataModelAI)
	ws.Get("/data-model/explain", s.sqlExplainStatus)
	ws.Post("/data-model/explain", s.rateLimit("ai"), s.sqlExplain)
	ws.Get("/security", s.security)
	ws.Get("/quality", s.quality)
	ws.Post("/findings/fix", s.rateLimit("ai"), s.findingFix)
	ws.Get("/summary", s.summaryList)
	ws.Post("/summary/:repo/generate", s.rateLimit("ai"), s.summaryGenerate)
	ws.Get("/theory", s.theory)
	ws.Post("/theory/ai", s.rateLimit("ai"), s.theoryAI)
	ws.Get("/metrics", s.metrics)
	ws.Put("/coverage", s.setCoverage)
	ws.Get("/people", s.people)
	ws.Get("/people/line", s.peopleLine)
	ws.Get("/people/file", s.peopleFile)
	ws.Get("/report.md", s.reportMarkdown)
	ws.Get("/report.html", s.reportHTML)
	ws.Get("/report.pdf", s.rateLimit("report"), s.reportPDF)
	ws.Post("/troubleshoot", s.rateLimit("ai"), s.troubleshoot)
	ws.Post("/agent", s.rateLimit("ai"), s.agent)
	return a
}

// apiError is returned as {"error": message}.
type apiError struct {
	Status  int
	Message string
}

func (e apiError) Error() string { return e.Message }

func fail(status int, msg string) error { return apiError{status, msg} }

func errorHandler(c fiber.Ctx, err error) error {
	var ae apiError
	if errors.As(err, &ae) {
		return c.Status(ae.Status).JSON(fiber.Map{"error": ae.Message})
	}
	var fe *fiber.Error
	if errors.As(err, &fe) {
		if fe.Code < 500 {
			return c.Status(fe.Code).JSON(fiber.Map{"error": fe.Message})
		}
		slog.Error("error en la API", "method", c.Method(), "path", c.Path(), "err", err)
		return c.Status(fe.Code).JSON(fiber.Map{"error": "error interno"})
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "no encontrado"})
	}
	// Never echo internals (SQL, paths, provider errors): log, answer generic.
	slog.Error("error en la API", "method", c.Method(), "path", c.Path(), "err", err)
	return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "error interno"})
}

// csrf: mutating requests must carry X-Requested-With (set by the web app);
// browsers cannot send it cross-site without a CORS preflight we never allow.
func (s *Server) csrf(c fiber.Ctx) error {
	switch c.Method() {
	case fiber.MethodGet, fiber.MethodHead, fiber.MethodOptions:
		return c.Next()
	}
	if c.Get("X-Requested-With") != "repoatlas" {
		return fail(fiber.StatusForbidden, "falta la cabecera X-Requested-With")
	}
	return c.Next()
}

func hashSession(raw string) string {
	h := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(h[:])
}

func (s *Server) loadUser(c fiber.Ctx) error {
	raw := c.Cookies(sessionCookie)
	if raw == "" {
		return c.Next()
	}
	u, err := s.Store.GetSessionUser(c.Context(), hashSession(raw))
	if err == nil {
		c.Locals("user", u)
	}
	return c.Next()
}

func (s *Server) requireUser(c fiber.Ctx) error {
	if _, ok := c.Locals("user").(db.User); !ok {
		return fail(fiber.StatusUnauthorized, "inicia sesión para continuar")
	}
	return c.Next()
}

func user(c fiber.Ctx) db.User {
	u, _ := c.Locals("user").(db.User)
	return u
}

func (s *Server) startSession(c fiber.Ctx, u db.User) error {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return err
	}
	raw := base64.RawURLEncoding.EncodeToString(b)
	exp := time.Now().Add(sessionTTL)
	// Rotate: the session the browser had before logging in dies here.
	old := ""
	if prev := c.Cookies(sessionCookie); prev != "" {
		old = hashSession(prev)
	}
	if err := s.Store.RotateSession(c.Context(), old); err != nil {
		return err
	}
	if err := s.Store.CreateSession(c.Context(), db.CreateSessionParams{ID: hashSession(raw), UserID: u.ID, ExpiresAt: pgtype.Timestamptz{Time: exp, Valid: true}}); err != nil {
		return err
	}
	c.Cookie(&fiber.Cookie{Name: sessionCookie, Value: raw, Path: "/", Expires: exp, HTTPOnly: true, SameSite: "Lax", Secure: s.cookieSecure()})
	return nil
}

// sessionTTL is the absolute lifetime of a session (no sliding renewal).
const sessionTTL = 30 * 24 * time.Hour

// loginWithToken validates a GitHub token, stores it encrypted and opens a session.
func (s *Server) loginWithToken(c fiber.Ctx, token string) (db.User, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return db.User{}, fail(fiber.StatusBadRequest, "falta el token")
	}
	client, err := github.New(token)
	if err != nil {
		return db.User{}, err
	}
	me, err := client.Me(c.Context())
	if err != nil {
		if errors.Is(err, github.ErrUnauthorized) {
			return db.User{}, fail(fiber.StatusUnauthorized, err.Error())
		}
		return db.User{}, fail(fiber.StatusBadGateway, "no se pudo validar el token con GitHub")
	}
	sealed, err := s.Sealer.Seal(store.TokenSubject(me.ID), token)
	if err != nil {
		return db.User{}, err
	}
	u, err := s.Store.UpsertGitHubUser(c.Context(), db.UpsertUserParams{GithubID: pgtype.Int8{Int64: me.ID, Valid: true}, Login: me.Login, Name: me.Name, AvatarUrl: me.AvatarURL, TokenEnc: sealed, Scopes: me.Scopes})
	if err != nil {
		return db.User{}, err
	}
	if err := s.startSession(c, u); err != nil {
		return db.User{}, err
	}
	// First sync in the background so the repo list is ready.
	go func(u db.User, token string) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if _, err := s.sync(ctx, u, token); err != nil {
			slog.Warn("sincronización inicial falló", "user", u.Login, "err", err)
		}
	}(u, token)
	return u, nil
}

func (s *Server) authConfig(c fiber.Ctx) error {
	return c.JSON(fiber.Map{"oauth": s.OAuth != nil, "token_login": true, "dev_token": s.Cfg.DevLogin && s.Cfg.GitHubToken != "", "demo": s.Cfg.DevLogin})
}

func (s *Server) oauthStart(c fiber.Ctx) error {
	if s.OAuth == nil {
		return fail(fiber.StatusNotImplemented, "OAuth no está configurado (GITHUB_CLIENT_ID y GITHUB_CLIENT_SECRET)")
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return err
	}
	state := hex.EncodeToString(b)
	c.Cookie(&fiber.Cookie{Name: "ra_oauth_state", Value: state, Path: "/api/auth", MaxAge: 600, HTTPOnly: true, SameSite: "Lax", Secure: s.cookieSecure()})
	if next := safeNext(c.Query("next")); next != "" {
		c.Cookie(&fiber.Cookie{Name: "ra_oauth_next", Value: next, Path: "/api/auth", MaxAge: 600, HTTPOnly: true, SameSite: "Lax", Secure: s.cookieSecure()})
	}
	return c.Redirect().To(s.OAuth.AuthURL(state))
}

func (s *Server) oauthCallback(c fiber.Ctx) error {
	if s.OAuth == nil {
		return fail(fiber.StatusNotImplemented, "OAuth no está configurado")
	}
	// The state is single use: the cookie is cleared before anything else.
	st := c.Cookies("ra_oauth_state")
	c.Cookie(&fiber.Cookie{Name: "ra_oauth_state", Value: "", Path: "/api/auth", MaxAge: -1, Expires: time.Unix(1, 0), HTTPOnly: true, SameSite: "Lax", Secure: s.cookieSecure()})
	if st == "" || subtle.ConstantTimeCompare([]byte(st), []byte(c.Query("state"))) != 1 {
		return c.Redirect().To(s.Cfg.WebURL + "/login?error=state")
	}
	token, err := s.OAuth.Exchange(c.Context(), c.Query("code"))
	if err != nil {
		return c.Redirect().To(s.Cfg.WebURL + "/login?error=oauth")
	}
	if _, err := s.loginWithToken(c, token); err != nil {
		return c.Redirect().To(s.Cfg.WebURL + "/login?error=token")
	}
	next := safeNext(c.Cookies("ra_oauth_next"))
	if next == "" {
		next = "/repos"
	}
	c.Cookie(&fiber.Cookie{Name: "ra_oauth_next", Value: "", Path: "/api/auth", MaxAge: -1, Expires: time.Unix(1, 0), HTTPOnly: true, SameSite: "Lax", Secure: s.cookieSecure()})
	return c.Redirect().To(s.Cfg.WebURL + next)
}

// safeNext accepts only in-app paths ("/w/acme/topology"), never other hosts:
// no scheme, no "//" or "/\\" (protocol-relative), no control characters
// (browsers drop tabs/newlines, turning "/\t/evil" into "//evil"), no
// encoded slashes or backslashes that a later decode could turn into one.
func safeNext(v string) string {
	if len(v) > 512 || !strings.HasPrefix(v, "/") || strings.HasPrefix(v, "//") || strings.ContainsAny(v, "\\") {
		return ""
	}
	for _, r := range v {
		if r < 0x20 || r == 0x7f {
			return ""
		}
	}
	low := strings.ToLower(v)
	if strings.Contains(low, "%2f") || strings.Contains(low, "%5c") || strings.Contains(low, "%09") || strings.Contains(low, "%0a") || strings.Contains(low, "%0d") {
		return ""
	}
	u, err := url.Parse(v)
	if err != nil || u.Scheme != "" || u.Host != "" || u.User != nil {
		return ""
	}
	return v
}

func (s *Server) tokenLogin(c fiber.Ctx) error {
	var body struct {
		Token string `json:"token"`
	}
	if err := c.Bind().Body(&body); err != nil {
		return fail(fiber.StatusBadRequest, "cuerpo inválido")
	}
	u, err := s.loginWithToken(c, body.Token)
	if err != nil {
		return err
	}
	return c.JSON(meJSON(u))
}

// devLogin uses GITHUB_TOKEN when set; otherwise the demo user. Both need
// DEV_LOGIN (default only with APP_ENV=development): otherwise anyone could
// log in as the owner of GITHUB_TOKEN.
func (s *Server) devLogin(c fiber.Ctx) error {
	if !s.Cfg.DevLogin {
		return fail(fiber.StatusForbidden, "el modo desarrollo está desactivado")
	}
	if s.Cfg.GitHubToken != "" {
		u, err := s.loginWithToken(c, s.Cfg.GitHubToken)
		if err != nil {
			return err
		}
		return c.JSON(meJSON(u))
	}
	u, err := s.Store.DemoUser(c.Context())
	if err != nil {
		return err
	}
	if err := s.startSession(c, u); err != nil {
		return err
	}
	return c.JSON(meJSON(u))
}

func (s *Server) logout(c fiber.Ctx) error {
	if raw := c.Cookies(sessionCookie); raw != "" {
		_ = s.Store.DeleteSession(c.Context(), hashSession(raw))
	}
	c.Cookie(&fiber.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, Expires: time.Unix(1, 0), HTTPOnly: true, SameSite: "Lax", Secure: s.cookieSecure()})
	return c.JSON(fiber.Map{"ok": true})
}

func meJSON(u db.User) fiber.Map {
	return fiber.Map{"id": u.ID, "login": u.Login, "name": u.Name, "avatar_url": u.AvatarUrl, "demo": u.IsDemo, "has_token": len(u.TokenEnc) > 0, "scopes": u.Scopes}
}

func (s *Server) me(c fiber.Ctx) error { return c.JSON(meJSON(user(c))) }

func (s *Server) aiStatus(c fiber.Ctx) error { return c.JSON(s.AI.Status(c.Context())) }

// dbCache stores AI answers in ai_cache.
type dbCache struct{ s *store.Store }

// Values are redacted on the way in and out (entries written before the
// redaction existed are cleaned when read): ai_cache never holds, and the
// API never serves from it, a secret-shaped value.
func (d *dbCache) Get(ctx context.Context, key string) ([]byte, bool) {
	v, err := d.s.GetAICache(ctx, key)
	if err != nil {
		return nil, false
	}
	return redact.JSON(v), true
}

func (d *dbCache) Put(ctx context.Context, key, kind string, value []byte) {
	if err := d.s.PutAICache(ctx, db.PutAICacheParams{Key: key, Kind: kind, Value: redact.JSON(value)}); err != nil {
		slog.Warn("no se pudo guardar en la caché de IA", "err", err)
	}
}

// enqueueTx inserts the river job of an analysis in the transaction that
// creates it (nothing to do without a queue: see runInline).
func (s *Server) enqueueTx(ctx context.Context, tx pgx.Tx, analysisID int64) error {
	if s.Jobs != nil {
		_, err := s.Jobs.InsertTx(ctx, tx, jobs.AnalyzeArgs{AnalysisID: analysisID}, nil)
		return err
	}
	if s.RunInline == nil {
		return errors.New("no hay cola de trabajos configurada")
	}
	return nil
}

// runInline starts an analysis in this process when there is no queue
// (ANALYSIS_INLINE, tests). It runs on the background pool: Close cancels
// it (stored as failed) and waits for it.
func (s *Server) runInline(analysisID int64) {
	if s.Jobs != nil || s.RunInline == nil {
		return
	}
	run := s.RunInline
	if !s.bg.spawn(fmt.Sprintf("analysis:%d", analysisID), func(ctx context.Context) { run(ctx, analysisID) }) {
		slog.Warn("análisis no iniciado: el servidor se está deteniendo", "analysis", analysisID)
	}
}

// ticketTTL is how long a `repoatlas login` link stays valid.
const ticketTTL = 15 * time.Minute

// ticket turns a session created by `repoatlas login` into a browser cookie.
// The ticket travels in a URL (history, proxy logs), so it is single use and
// short-lived: it is consumed and a fresh session id is issued.
func (s *Server) ticket(c fiber.Ctx) error {
	raw := c.Query("t")
	if raw == "" || len(raw) > 128 {
		return c.Redirect().To(s.Cfg.WebURL + "/login?error=ticket")
	}
	u, err := s.Store.TakeTicketSession(c.Context(), hashSession(raw), int(ticketTTL/time.Second))
	if err != nil {
		return c.Redirect().To(s.Cfg.WebURL + "/login?error=ticket")
	}
	if err := s.startSession(c, u); err != nil {
		return err
	}
	return c.Redirect().To(s.Cfg.WebURL + "/repos")
}

// NewSessionToken creates a short-lived login ticket for a user and returns
// the raw token (used by the CLI login; exchanged once in GET /auth/ticket).
func NewSessionToken(ctx context.Context, st *store.Store, userID int64) (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	raw := base64.RawURLEncoding.EncodeToString(b)
	err := st.CreateSession(ctx, db.CreateSessionParams{ID: hashSession(raw), UserID: userID, ExpiresAt: pgtype.Timestamptz{Time: time.Now().Add(ticketTTL), Valid: true}})
	return raw, err
}

// openToken decrypts the user's GitHub token. The API needs it only to sync
// the repo list; analyses decrypt it in the worker.
func (s *Server) openToken(u db.User) (string, error) {
	return s.Sealer.Open(store.TokenSubject(u.GithubID.Int64), u.TokenEnc)
}

package main

import (
	"bufio"
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/arturoeanton/repo-atlas/internal/ai"
	"github.com/arturoeanton/repo-atlas/internal/api"
	"github.com/arturoeanton/repo-atlas/internal/app"
	"github.com/arturoeanton/repo-atlas/internal/github"
	"github.com/arturoeanton/repo-atlas/internal/jobs"
	"github.com/arturoeanton/repo-atlas/internal/store"
	"github.com/arturoeanton/repo-atlas/internal/store/db"
)

// seedDemo loads the "acme" demo workspace from testdata (no GitHub needed)
// and, when an AI provider is available, pre-generates its theory.
func seedDemo(ctx context.Context, cfg app.Config) error {
	st, sealer, err := openStore(ctx, cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	fmt.Println("Analizando los repos de demo del workspace acme…")
	wsID, err := jobs.SeedDemo(ctx, &jobs.Deps{Cfg: cfg, Store: st, Sealer: sealer})
	if err != nil {
		return err
	}
	fmt.Println("Listo: workspace acme cargado. Abre", cfg.WebURL, "y entra en modo desarrollo.")
	srv := api.New(cfg, st, sealer, nil)
	if s := srv.AI.Status(ctx); s.Enabled && os.Getenv("SEED_SKIP_AI") != "true" {
		fmt.Println("Generando la teoría del sistema con", s.Provider, "(puede tardar un par de minutos; SEED_SKIP_AI=true para omitir)…")
		srv.PregenerateTheory(ctx, wsID)
	}
	return nil
}

// cliLogin: `gh auth token | repoatlas login` stores the token (encrypted)
// and prints a one-time link that opens a browser session.
func cliLogin(ctx context.Context, cfg app.Config) error {
	token := os.Getenv("GITHUB_TOKEN")
	if token == "" {
		line, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if err != nil && line == "" {
			return fmt.Errorf("pasa el token por stdin: gh auth token | repoatlas login")
		}
		token = strings.TrimSpace(line)
	}
	st, sealer, err := openStore(ctx, cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	client, err := github.New(token)
	if err != nil {
		return err
	}
	me, err := client.Me(ctx)
	if err != nil {
		return err
	}
	sealed, err := sealer.Seal(store.TokenSubject(me.ID), token)
	if err != nil {
		return err
	}
	u, err := st.UpsertGitHubUser(ctx, db.UpsertUserParams{GithubID: pgtype.Int8{Int64: me.ID, Valid: true}, Login: me.Login, Name: me.Name, AvatarUrl: me.AvatarURL, TokenEnc: sealed, Scopes: me.Scopes})
	if err != nil {
		return err
	}
	raw, err := api.NewSessionToken(ctx, st, u.ID)
	if err != nil {
		return err
	}
	fmt.Printf("Hola %s. Abre este enlace para entrar (un solo uso, vence en 15 minutos; no lo compartas):\n%s/api/auth/ticket?t=%s\n", me.Login, cfg.WebURL, raw)
	return nil
}

// rotateKey re-seals every stored GitHub token with APP_SECRET_KEY (format
// v2). Old keys go in APP_SECRET_KEY_PREVIOUS (comma separated) for the run;
// afterwards they can be removed.
func rotateKey(ctx context.Context, cfg app.Config) error {
	st, sealer, err := openStore(ctx, cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	rotated, current, failed, err := st.RotateTokens(ctx, sealer)
	if err != nil {
		return err
	}
	fmt.Printf("tokens re-cifrados: %d, ya vigentes: %d, ilegibles: %d\n", rotated, current, failed)
	if failed > 0 {
		fmt.Println("los ilegibles no se abren con APP_SECRET_KEY ni APP_SECRET_KEY_PREVIOUS: esos usuarios tienen que volver a entrar")
	}
	return nil
}

// aiBridge runs on the host and lets containers use the host's agy login.
func aiBridge(ctx context.Context, cfg app.Config) error {
	addr := os.Getenv("AGY_BRIDGE_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8765"
	}
	mux := http.NewServeMux()
	mux.Handle("GET /health", bridgeGuard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := ai.AgyHealth(r.Context(), cfg.AI.AgyBin); err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("ok"))
	})))
	mux.Handle("GET /models", bridgeGuard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ms, err := ai.AgyModels(r.Context(), cfg.AI.AgyBin)
		if err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(ms)
	})))
	mux.Handle("POST /run", bridgeGuard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req ai.AgyRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<20)).Decode(&req); err != nil {
			http.Error(w, "cuerpo inválido", http.StatusBadRequest)
			return
		}
		model := req.Model
		if model == "" {
			model = cfg.AI.AgyModel
		}
		effort := req.Effort
		if effort == "" {
			effort = cfg.AI.AgyEffort
		}
		out, err := ai.RunAgy(r.Context(), cfg.AI.AgyBin, model, effort, cfg.AI.AgyTimeout, req.Prompt, req.Schema)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"response": out})
	})))
	srv := &http.Server{Addr: addr, Handler: mux, ReadHeaderTimeout: 10 * time.Second, BaseContext: func(net.Listener) context.Context { return ctx }}
	go func() {
		<-ctx.Done()
		_ = srv.Close()
	}()
	slog.Info("puente de agy escuchando", "addr", addr, "uso", "AGY_BRIDGE_URL=http://host.docker.internal:"+addr[strings.LastIndex(addr, ":")+1:])
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}

// bridgeGuard keeps browsers out of the agy bridge: a web page could POST a
// text/plain body to 127.0.0.1 (no CORS preflight) or reach it through DNS
// rebinding and spend the user's agy session. Requests with an Origin header
// or a Host that is not a loopback/Docker name are refused, /run requires
// application/json (which forces a preflight the bridge never answers), and
// AGY_BRIDGE_TOKEN, when set, must come as a Bearer token.
func bridgeGuard(next http.Handler) http.Handler {
	token := os.Getenv("AGY_BRIDGE_TOKEN")
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		host = strings.Trim(strings.ToLower(host), "[]")
		switch {
		case r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "":
			http.Error(w, "origen no permitido", http.StatusForbidden)
			return
		case host != "localhost" && host != "host.docker.internal" && net.ParseIP(host) == nil:
			http.Error(w, "host no permitido", http.StatusForbidden)
			return
		case r.Method == http.MethodPost && !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json"):
			http.Error(w, "se espera application/json", http.StatusUnsupportedMediaType)
			return
		case token != "" && subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) != 1:
			http.Error(w, "no autorizado", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// aiCheck reports provider status and runs a tiny prompt on the active one.
func aiCheck(ctx context.Context, cfg app.Config) error {
	sel := ai.NewSelector(cfg.AI)
	st := sel.Status(ctx)
	for _, c := range st.Checked {
		mark := "✗"
		if c.OK {
			mark = "✓"
		}
		fmt.Printf("%s %-10s %s\n", mark, c.Name, c.Error)
	}
	fmt.Println(st.Message)
	if !st.Enabled {
		return nil
	}
	p, _ := sel.Get(ctx)
	start := time.Now()
	raw, err := p.JSON(ctx, "Eres un verificador.", `Devuelve {"ok": true, "lang": "es"}`, map[string]any{"type": "object", "properties": map[string]any{"ok": map[string]any{"type": "boolean"}, "lang": map[string]any{"type": "string"}}, "required": []string{"ok"}})
	if err != nil {
		return fmt.Errorf("%s no respondió: %w", p.Name(), err)
	}
	fmt.Printf("respuesta de %s en %s: %s\n", p.Name(), time.Since(start).Round(time.Millisecond), raw)
	return nil
}

// sortedDirs lists testdata repos (used by eval-ai).
func sortedDirs(root string) ([]string, error) {
	ds, err := filepath.Glob(filepath.Join(root, "*"))
	if err != nil {
		return nil, err
	}
	var out []string
	for _, d := range ds {
		if fi, err := os.Stat(d); err == nil && fi.IsDir() {
			out = append(out, d)
		}
	}
	sort.Strings(out)
	return out, nil
}

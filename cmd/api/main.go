// Command api is the RepoAtlas HTTP API and its admin subcommands:
//
//	api [serve]     HTTP API (default)
//	api seed-demo   load the "acme" demo workspace from testdata (no GitHub)
//	api login       read a GitHub token from stdin (gh auth token | api login)
//	api rotate-key  re-seal stored tokens with APP_SECRET_KEY (old keys in APP_SECRET_KEY_PREVIOUS)
//	api ai-bridge   expose the host's agy CLI to containers (AGY_BRIDGE_URL)
//	api ai-check    check the AI providers (agy → LM Studio → Anthropic)
//	api eval-ai     evaluate the agent on testdata (15 questions)
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/arturoeanton/repo-atlas/internal/api"
	"github.com/arturoeanton/repo-atlas/internal/app"
	"github.com/arturoeanton/repo-atlas/internal/jobs"
	"github.com/arturoeanton/repo-atlas/internal/redact"
	"github.com/arturoeanton/repo-atlas/internal/store"
)

func main() {
	// Tokens, cookies, passwords and secret-shaped values never reach the log.
	slog.SetDefault(redact.NewTextLogger(os.Stderr, slog.LevelInfo))
	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cfg := app.Load()
	var err error
	switch cmd {
	case "serve":
		err = serve(ctx, cfg)
	case "seed-demo":
		err = seedDemo(ctx, cfg)
	case "login":
		err = cliLogin(ctx, cfg)
	case "rotate-key":
		err = rotateKey(ctx, cfg)
	case "ai-bridge":
		err = aiBridge(ctx, cfg)
	case "ai-check":
		err = aiCheck(ctx, cfg)
	case "eval-ai":
		err = evalAI(ctx, cfg)
	default:
		err = fmt.Errorf("subcomando desconocido %q (serve, seed-demo, login, rotate-key, ai-bridge, ai-check, eval-ai)", cmd)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", redact.Block(err.Error()))
		os.Exit(1)
	}
}

func openStore(ctx context.Context, cfg app.Config) (*store.Store, *store.Sealer, error) {
	if err := cfg.Validate(); err != nil {
		return nil, nil, err
	}
	sealer, err := store.NewSealer(cfg.SecretKey, cfg.PreviousSecretKeys...)
	if err != nil {
		return nil, nil, err
	}
	st, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return nil, nil, err
	}
	if err := st.Migrate(ctx); err != nil {
		st.Close()
		return nil, nil, err
	}
	return st, sealer, nil
}

func serve(ctx context.Context, cfg app.Config) error {
	st, sealer, err := openStore(ctx, cfg)
	if err != nil {
		return err
	}
	defer st.Close()
	// Insert-only river client: the worker process runs the jobs.
	rc, err := river.NewClient[pgx.Tx](riverpgxv5.New(st.Pool), &river.Config{})
	if err != nil {
		return err
	}
	srv := api.New(cfg, st, sealer, rc)
	if os.Getenv("ANALYSIS_INLINE") == "true" {
		// Single-process mode (no worker): run analyses in the API.
		srv.Jobs = nil
		if n := jobs.CleanStaleJobDirs(cfg.TmpDir, jobs.MaxAnalysisTime+time.Hour); n > 0 {
			slog.Info("directorios temporales huérfanos borrados", "n", n)
		}
		deps := &jobs.Deps{Cfg: cfg, Store: st, Sealer: sealer, OnDone: srv.AfterAnalysis}
		srv.RunInline = func(ctx context.Context, id int64) {
			if err := jobs.Execute(ctx, deps, id); err != nil {
				slog.Error("análisis falló", "analysis", id, "err", err)
			}
		}
	}
	a := srv.App()
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = a.ShutdownWithContext(sctx)
	}()
	jobs.ReapStale(ctx, st)
	st2 := srv.AI.Status(ctx)
	slog.Info("RepoAtlas API", "addr", cfg.Addr, "ia", st2.Message)
	err = a.Listen(cfg.Addr)
	// Background work (AI pre-generation, summaries, inline analyses) is
	// cancelled and awaited before the pool closes; an inline analysis cut
	// here is stored as failed.
	bctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if cerr := srv.Close(bctx); cerr != nil {
		slog.Warn("cierre", "err", cerr)
	}
	return err
}

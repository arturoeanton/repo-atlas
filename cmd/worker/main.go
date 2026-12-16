// Command worker consumes analysis jobs from the river queue.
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
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", redact.Block(err.Error()))
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cfg := app.Load()
	if cfg.BuildIndexers {
		slog.Warn("ANALYSIS_ENABLE_BUILD_INDEXERS=true: los indexadores SCIP que compilan no están incluidos en este MVP; se usa tree-sitter")
	}
	if err := cfg.Validate(); err != nil {
		return err
	}
	sealer, err := store.NewSealer(cfg.SecretKey, cfg.PreviousSecretKeys...)
	if err != nil {
		return err
	}
	st, err := store.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer st.Close()
	if err := st.Migrate(ctx); err != nil {
		return err
	}
	// Job directories left by a crashed worker (the deferred cleanup never ran).
	if n := jobs.CleanStaleJobDirs(cfg.TmpDir, jobs.MaxAnalysisTime+time.Hour); n > 0 {
		slog.Info("directorios temporales huérfanos borrados", "n", n)
	}
	srv := api.New(cfg, st, sealer, nil)
	// AI pre-generation after each analysis runs on the server's bounded,
	// cancellable background pool (AfterAnalysis returns at once).
	deps := &jobs.Deps{Cfg: cfg, Store: st, Sealer: sealer, OnDone: srv.AfterAnalysis}
	workers := river.NewWorkers()
	river.AddWorker(workers, &jobs.AnalyzeWorker{Deps: deps})
	client, err := river.NewClient[pgx.Tx](riverpgxv5.New(st.Pool), &river.Config{
		Queues:  map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: max(1, cfg.WorkerConcurrency)}},
		Workers: workers,
		// A job is "stuck" only after it could have finished: the default
		// (1 h) is shorter than an analysis may legitimately take (2 h) and
		// would rescue, and retry, a job that is still running.
		RescueStuckJobsAfter: jobs.MaxAnalysisTime + 15*time.Minute,
	})
	if err != nil {
		return err
	}
	if err := client.Start(ctx); err != nil {
		return err
	}
	slog.Info("RepoAtlas worker listo", "concurrencia", cfg.WorkerConcurrency)
	// Analyses of a worker that died (no heartbeat) are closed with a clear
	// message, so the UI stops waiting for them.
	reaper := time.NewTicker(time.Minute)
	defer reaper.Stop()
	jobs.ReapStale(ctx, st)
loop:
	for {
		select {
		case <-ctx.Done():
			break loop
		case <-reaper.C:
			jobs.ReapStale(ctx, st)
		}
	}
	// Graceful: stop fetching and give running jobs a moment; then cancel
	// them (an interrupted analysis goes back to the queue and is retried
	// on the next start, see jobs.ExecuteAttempt).
	sctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	stopErr := client.Stop(sctx)
	if stopErr != nil {
		cctx, ccancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer ccancel()
		stopErr = client.StopAndCancel(cctx)
	}
	bctx, bcancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer bcancel()
	if err := srv.Close(bctx); err != nil {
		slog.Warn("cierre", "err", err)
	}
	return stopErr
}

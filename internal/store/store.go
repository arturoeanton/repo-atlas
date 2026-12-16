// Package store owns the Postgres schema (goose migrations), the sqlc
// queries (package db) and the river job queue tables.
package store

import (
	"context"
	"embed"
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"

	"github.com/arturoeanton/repo-atlas/internal/store/db"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Store bundles the pool and the generated queries.
type Store struct {
	Pool *pgxpool.Pool
	*db.Queries
}

// Open connects to Postgres, retrying while the database starts.
func Open(ctx context.Context, url string) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("DATABASE_URL inválida: %w", err)
	}
	PoolSettings(cfg)
	var pool *pgxpool.Pool
	for attempt := 0; ; attempt++ {
		pool, err = pgxpool.NewWithConfig(ctx, cfg)
		if err == nil {
			if err = pool.Ping(ctx); err == nil {
				break
			}
			pool.Close()
		}
		if attempt >= 30 {
			return nil, fmt.Errorf("no se pudo conectar a Postgres: %w", err)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return &Store{Pool: pool, Queries: db.New(pool)}, nil
}

// PoolSettings applies the pool size and the server-side timeouts:
//
//	DB_MAX_CONNS                   pool size (default pgx: max(4, CPUs))
//	DB_STATEMENT_TIMEOUT           per statement (default 2m; 0 disables)
//	DB_IDLE_IN_TX_TIMEOUT          idle inside a transaction (default 5m)
//
// A runaway query or a transaction left open by a bug is cut by Postgres
// instead of holding locks and connections forever. Values already in the
// URL (?statement_timeout=…) win.
func PoolSettings(cfg *pgxpool.Config) {
	if n, err := strconv.Atoi(os.Getenv("DB_MAX_CONNS")); err == nil && n > 0 {
		cfg.MaxConns = int32(min(n, 1000)) //nolint:gosec // bounded
	}
	cfg.MaxConnIdleTime = 5 * time.Minute
	cfg.HealthCheckPeriod = 30 * time.Second
	rp := cfg.ConnConfig.RuntimeParams
	if _, ok := rp["statement_timeout"]; !ok {
		rp["statement_timeout"] = durMillis(os.Getenv("DB_STATEMENT_TIMEOUT"), 2*time.Minute)
	}
	if _, ok := rp["idle_in_transaction_session_timeout"]; !ok {
		rp["idle_in_transaction_session_timeout"] = durMillis(os.Getenv("DB_IDLE_IN_TX_TIMEOUT"), 5*time.Minute)
	}
}

func durMillis(v string, def time.Duration) string {
	d, err := time.ParseDuration(v)
	if err != nil || d < 0 {
		d = def
	}
	return strconv.FormatInt(d.Milliseconds(), 10)
}

// Migrate applies the app migrations (goose) and the river queue migrations.
func (s *Store) Migrate(ctx context.Context) error {
	// API and worker may start together: serialize with an advisory lock.
	conn, err := s.Pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	// Waiting for another process to finish migrating is not a runaway
	// statement: no statement timeout on this connection.
	if _, err := conn.Exec(ctx, "SET statement_timeout = 0"); err != nil {
		return err
	}
	defer conn.Exec(context.Background(), "RESET statement_timeout") //nolint:errcheck // best-effort, pooled connection
	if _, err := conn.Exec(ctx, "SELECT pg_advisory_lock(727274)"); err != nil {
		return err
	}
	defer conn.Exec(context.Background(), "SELECT pg_advisory_unlock(727274)") //nolint:errcheck // released with the session anyway
	goose.SetBaseFS(migrations)
	goose.SetLogger(goose.NopLogger())
	if err := goose.SetDialect("postgres"); err != nil {
		return err
	}
	sqlDB := stdlib.OpenDBFromPool(s.Pool)
	defer func() { _ = sqlDB.Close() }()
	if err := goose.UpContext(ctx, sqlDB, "migrations"); err != nil {
		return fmt.Errorf("migraciones: %w", err)
	}
	m, err := rivermigrate.New(riverpgxv5.New(s.Pool), nil)
	if err != nil {
		return err
	}
	if _, err := m.Migrate(ctx, rivermigrate.DirectionUp, nil); err != nil {
		return fmt.Errorf("migraciones de river: %w", err)
	}
	return nil
}

// Close releases the pool.
func (s *Store) Close() { s.Pool.Close() }

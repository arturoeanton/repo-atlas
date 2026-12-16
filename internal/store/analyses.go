package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/arturoeanton/repo-atlas/internal/store/db"
)

// Analysis lifecycle. An analysis is "active" while queued or running; the
// partial unique index analyses_one_active_idx allows one per workspace.
// Only CreateAnalysis makes a row active and nothing turns a finished row
// (done, failed) back into an active one, so the invariant holds without
// locks once the row exists.

const analysisCols = `id, workspace_id, created_by, status, stages, error, created_at, started_at, finished_at`

func scanAnalysis(row pgx.Row) (db.Analysis, error) {
	var a db.Analysis
	err := row.Scan(&a.ID, &a.WorkspaceID, &a.CreatedBy, &a.Status, &a.Stages, &a.Error, &a.CreatedAt, &a.StartedAt, &a.FinishedAt)
	return a, err
}

// ActiveAnalysis returns the queued or running analysis of a workspace.
func (s *Store) ActiveAnalysis(ctx context.Context, workspaceID int64) (db.Analysis, bool, error) {
	a, err := scanAnalysis(s.Pool.QueryRow(ctx, `SELECT `+analysisCols+` FROM analyses
		WHERE workspace_id = $1 AND status IN ('queued', 'running') ORDER BY id DESC LIMIT 1`, workspaceID))
	if errors.Is(err, pgx.ErrNoRows) {
		return a, false, nil
	}
	return a, err == nil, err
}

// StartAnalysis creates an analysis of a workspace unless one is already
// queued or running, in which case that one is returned with existing=true
// and nothing else happens (double click, two tabs, two users of the demo).
// The workspace row is locked for the whole transaction, so concurrent calls
// are serialized. prepare (e.g. replacing the workspace repos) and enqueue
// (river InsertTx) run in the same transaction: either the analysis exists
// with its job, or neither does.
func (s *Store) StartAnalysis(ctx context.Context, workspaceID int64, createdBy pgtype.Int8, stages []byte,
	prepare func(q *db.Queries) error, enqueue func(ctx context.Context, tx pgx.Tx, analysisID int64) error) (a db.Analysis, existing bool, err error) {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return a, false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT id FROM workspaces WHERE id = $1 FOR UPDATE`, workspaceID); err != nil {
		return a, false, err
	}
	a, err = scanAnalysis(tx.QueryRow(ctx, `SELECT `+analysisCols+` FROM analyses
		WHERE workspace_id = $1 AND status IN ('queued', 'running') ORDER BY id DESC LIMIT 1`, workspaceID))
	if err == nil {
		return a, true, tx.Commit(ctx)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return a, false, err
	}
	q := s.WithTx(tx)
	if prepare != nil {
		if err := prepare(q); err != nil {
			return a, false, err
		}
	}
	a, err = q.CreateAnalysis(ctx, db.CreateAnalysisParams{WorkspaceID: workspaceID, CreatedBy: createdBy, Stages: stages})
	if err != nil {
		return a, false, err
	}
	if enqueue != nil {
		if err := enqueue(ctx, tx, a.ID); err != nil {
			return a, false, err
		}
	}
	return a, false, tx.Commit(ctx)
}

// ClaimAnalysis marks an active analysis as running (and alive). It returns
// false when the analysis is no longer active (finished, failed or reaped):
// a retried or duplicated job must then do nothing.
func (s *Store) ClaimAnalysis(ctx context.Context, id int64) (bool, error) {
	tag, err := s.Pool.Exec(ctx, `UPDATE analyses SET status = 'running', error = '', heartbeat_at = now(),
		started_at = COALESCE(started_at, now()), finished_at = NULL
		WHERE id = $1 AND status IN ('queued', 'running')`, id)
	return tag.RowsAffected() == 1, err
}

// UpdateActiveAnalysis stores progress (or the final state) of an analysis
// that is still active. It returns false when the row is no longer active:
// the analysis was reaped or cancelled and the worker should stop.
func (s *Store) UpdateActiveAnalysis(ctx context.Context, id int64, status string, stages []byte, errMsg string) (bool, error) {
	tag, err := s.Pool.Exec(ctx, `UPDATE analyses SET status = $2, stages = $3, error = $4, heartbeat_at = now(),
		started_at = COALESCE(started_at, CASE WHEN $2 = 'running' THEN now() END),
		finished_at = CASE WHEN $2 IN ('done', 'failed') THEN now() ELSE NULL END
		WHERE id = $1 AND status IN ('queued', 'running')`, id, status, stages, errMsg)
	return tag.RowsAffected() == 1, err
}

// HeartbeatAnalysis refreshes the liveness of a running analysis; false
// when it is no longer running (reaped or cancelled).
func (s *Store) HeartbeatAnalysis(ctx context.Context, id int64) (bool, error) {
	tag, err := s.Pool.Exec(ctx, `UPDATE analyses SET heartbeat_at = now() WHERE id = $1 AND status = 'running'`, id)
	return tag.RowsAffected() == 1, err
}

// Messages stored in analyses.error by FailStaleAnalyses.
const (
	StaleRunningMsg = "el análisis se interrumpió: el proceso que lo ejecutaba dejó de responder (se reinició o se cayó). Volvé a analizar."
	StaleQueuedMsg  = "el análisis no empezó: no hay un worker disponible para ejecutarlo. Revisá que el worker esté corriendo y volvé a analizar."
)

// FailStaleAnalyses marks as failed, with a clear message, the running
// analyses without a heartbeat for runningAfter (crashed worker or API in
// ANALYSIS_INLINE mode) and the queued ones older than queuedAfter (no
// worker). Returns how many were closed.
func (s *Store) FailStaleAnalyses(ctx context.Context, runningAfter, queuedAfter time.Duration) (int64, error) {
	tag, err := s.Pool.Exec(ctx, `UPDATE analyses SET finished_at = now(),
		error = CASE WHEN status = 'running' THEN $3 ELSE $4 END,
		stages = COALESCE((SELECT jsonb_agg(CASE WHEN st->>'status' IN ('running', 'pending')
			THEN jsonb_set(st, '{status}', '"failed"') ELSE st END) FROM jsonb_array_elements(stages) st), '[]'::jsonb),
		status = 'failed'
		WHERE (status = 'running' AND COALESCE(heartbeat_at, started_at, created_at) < now() - make_interval(secs => $1))
		   OR (status = 'queued' AND COALESCE(heartbeat_at, created_at) < now() - make_interval(secs => $2))`,
		runningAfter.Seconds(), queuedAfter.Seconds(), StaleRunningMsg, StaleQueuedMsg)
	return tag.RowsAffected(), err
}

// PruneStats reports what PruneResults deleted.
type PruneStats struct {
	WorkspaceResults, RepoResults, RepoFiles int64
}

// PruneResults keeps the newest keep results of a workspace and deletes the
// per-repo results and stored sources of the given repos that no remaining
// workspace result references (old commits). Results of other workspaces
// that share a repo are respected: references are read from every
// workspace_results.shas ("<repo_id>@<sha>,…").
func (s *Store) PruneResults(ctx context.Context, workspaceID int64, repoIDs []int64, keep int) (PruneStats, error) {
	var st PruneStats
	if keep < 1 {
		return st, fmt.Errorf("keep debe ser ≥ 1")
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return st, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// Serialized with Save on the same repos (same advisory locks).
	if err := LockRepos(ctx, tx, repoIDs); err != nil {
		return st, err
	}
	tag, err := tx.Exec(ctx, `DELETE FROM workspace_results WHERE workspace_id = $1 AND id NOT IN (
		SELECT id FROM workspace_results WHERE workspace_id = $1 ORDER BY id DESC LIMIT $2)`, workspaceID, keep)
	if err != nil {
		return st, err
	}
	st.WorkspaceResults = tag.RowsAffected()
	const referenced = `(SELECT DISTINCT unnest(string_to_array(shas, ',')) FROM workspace_results)`
	tag, err = tx.Exec(ctx, `DELETE FROM repo_files WHERE repo_id = ANY($1::bigint[])
		AND (repo_id::text || '@' || commit_sha) NOT IN `+referenced, repoIDs)
	if err != nil {
		return st, err
	}
	st.RepoFiles = tag.RowsAffected()
	tag, err = tx.Exec(ctx, `DELETE FROM repo_results WHERE repo_id = ANY($1::bigint[])
		AND (repo_id::text || '@' || commit_sha) NOT IN `+referenced, repoIDs)
	if err != nil {
		return st, err
	}
	st.RepoResults = tag.RowsAffected()
	return st, tx.Commit(ctx)
}

// LockRepos takes, in a fixed order, the transaction-scoped advisory lock of
// each repo, so two transactions that write the same repos (two workspaces
// sharing a repo analyzed at once) queue instead of deadlocking.
func LockRepos(ctx context.Context, tx pgx.Tx, repoIDs []int64) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(727275, id::int) FROM (SELECT DISTINCT unnest($1::bigint[]) AS id ORDER BY 1) x`, repoIDs)
	return err
}

// CancelActiveAnalyses fails the queued or running analyses of a workspace
// with msg (a process running one sees it on its next heartbeat and stops).
func (s *Store) CancelActiveAnalyses(ctx context.Context, workspaceID int64, msg string) (int64, error) {
	tag, err := s.Pool.Exec(ctx, `UPDATE analyses SET status = 'failed', error = $2, finished_at = now()
		WHERE workspace_id = $1 AND status IN ('queued', 'running')`, workspaceID, msg)
	return tag.RowsAffected(), err
}

-- Concurrency and retention (hardening session 9). Every statement is
-- idempotent: re-running it on a database that already has it is a no-op.

-- +goose Up
-- Liveness of a running analysis: refreshed by the worker every 30 s, so a
-- crashed worker is detected in minutes instead of leaving the UI spinning.
ALTER TABLE analyses ADD COLUMN IF NOT EXISTS heartbeat_at TIMESTAMPTZ;

-- At most one queued or running analysis per workspace (double click, two
-- tabs, two users of the demo). Older duplicates are closed first.
UPDATE analyses a SET status = 'failed', finished_at = now(),
    error = 'reemplazado por un análisis más reciente del mismo workspace'
WHERE a.status IN ('queued', 'running') AND EXISTS (
    SELECT 1 FROM analyses b WHERE b.workspace_id = a.workspace_id
      AND b.status IN ('queued', 'running') AND b.id > a.id);
CREATE UNIQUE INDEX IF NOT EXISTS analyses_one_active_idx ON analyses (workspace_id)
    WHERE status IN ('queued', 'running');

-- Hot lookups not covered by a primary key: the latest result of a repo, the
-- workspaces of a repo, the users of a repo (revocation, cascades), the
-- sessions of a user (cascades, logout everywhere) and expired sessions.
CREATE INDEX IF NOT EXISTS repo_results_latest_idx ON repo_results (repo_id, created_at DESC);
CREATE INDEX IF NOT EXISTS workspace_repos_repo_idx ON workspace_repos (repo_id);
CREATE INDEX IF NOT EXISTS user_repos_repo_idx ON user_repos (repo_id);
CREATE INDEX IF NOT EXISTS sessions_user_idx ON sessions (user_id);
CREATE INDEX IF NOT EXISTS sessions_expires_idx ON sessions (expires_at);
CREATE INDEX IF NOT EXISTS workspaces_owner_idx ON workspaces (owner_id);

-- +goose Down
DROP INDEX IF EXISTS workspaces_owner_idx;
DROP INDEX IF EXISTS sessions_expires_idx;
DROP INDEX IF EXISTS sessions_user_idx;
DROP INDEX IF EXISTS user_repos_repo_idx;
DROP INDEX IF EXISTS workspace_repos_repo_idx;
DROP INDEX IF EXISTS repo_results_latest_idx;
DROP INDEX IF EXISTS analyses_one_active_idx;
ALTER TABLE analyses DROP COLUMN IF EXISTS heartbeat_at;

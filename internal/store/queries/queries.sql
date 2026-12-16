-- name: UpsertUser :one
INSERT INTO users (github_id, login, name, avatar_url, token_enc, scopes, is_demo)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (login) DO UPDATE SET
    github_id = EXCLUDED.github_id, name = EXCLUDED.name, avatar_url = EXCLUDED.avatar_url,
    token_enc = COALESCE(EXCLUDED.token_enc, users.token_enc), scopes = EXCLUDED.scopes, updated_at = now()
RETURNING *;

-- name: GetUser :one
SELECT * FROM users WHERE id = $1;

-- name: CreateSession :exec
INSERT INTO sessions (id, user_id, expires_at) VALUES ($1, $2, $3);

-- name: GetSessionUser :one
SELECT u.* FROM sessions s JOIN users u ON u.id = s.user_id
WHERE s.id = $1 AND s.expires_at > now();

-- name: DeleteSession :exec
DELETE FROM sessions WHERE id = $1;

-- name: UpsertRepo :one
INSERT INTO repos (github_id, owner, name, full_name, private, default_branch, description, languages, size_kb, pushed_at, html_url, clone_url, is_demo, local_path)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
ON CONFLICT (full_name) DO UPDATE SET
    github_id = EXCLUDED.github_id, owner = EXCLUDED.owner, name = EXCLUDED.name, private = EXCLUDED.private,
    default_branch = EXCLUDED.default_branch, description = EXCLUDED.description, languages = EXCLUDED.languages,
    size_kb = EXCLUDED.size_kb, pushed_at = EXCLUDED.pushed_at, html_url = EXCLUDED.html_url,
    clone_url = EXCLUDED.clone_url, is_demo = EXCLUDED.is_demo, local_path = EXCLUDED.local_path, updated_at = now()
RETURNING *;

-- name: GrantRepo :exec
INSERT INTO user_repos (user_id, repo_id) VALUES ($1, $2) ON CONFLICT DO NOTHING;

-- name: ListUserRepos :many
SELECT r.* FROM repos r
WHERE r.is_demo OR EXISTS (SELECT 1 FROM user_repos ur WHERE ur.repo_id = r.id AND ur.user_id = $1)
ORDER BY r.is_demo DESC, r.pushed_at DESC NULLS LAST, r.full_name;

-- name: GetRepo :one
SELECT * FROM repos WHERE id = $1;

-- name: CanSeeRepo :one
SELECT EXISTS (
    SELECT 1 FROM repos r WHERE r.id = $2 AND (r.is_demo OR EXISTS (SELECT 1 FROM user_repos ur WHERE ur.repo_id = r.id AND ur.user_id = $1))
);

-- name: GetReposByIDs :many
SELECT * FROM repos WHERE id = ANY(@ids::bigint[]) ORDER BY name;

-- name: UpsertWorkspace :one
INSERT INTO workspaces (slug, name, owner_id, is_demo) VALUES ($1, $2, $3, $4)
-- Only the owner's own row is renamed; another user's row is returned untouched.
ON CONFLICT (slug) DO UPDATE SET name = CASE WHEN workspaces.owner_id IS NOT DISTINCT FROM EXCLUDED.owner_id
  AND workspaces.is_demo = EXCLUDED.is_demo THEN EXCLUDED.name ELSE workspaces.name END
RETURNING *;

-- name: GetWorkspaceBySlug :one
SELECT * FROM workspaces WHERE slug = $1;

-- name: ListWorkspaces :many
SELECT * FROM workspaces WHERE is_demo OR owner_id = $1 ORDER BY is_demo DESC, created_at DESC;

-- name: ClearWorkspaceRepos :exec
DELETE FROM workspace_repos WHERE workspace_id = $1;

-- name: AddWorkspaceRepo :exec
INSERT INTO workspace_repos (workspace_id, repo_id) VALUES ($1, $2) ON CONFLICT DO NOTHING;

-- name: ListWorkspaceRepos :many
SELECT r.* FROM repos r JOIN workspace_repos wr ON wr.repo_id = r.id WHERE wr.workspace_id = $1 ORDER BY r.name;

-- name: CreateAnalysis :one
INSERT INTO analyses (workspace_id, created_by, stages) VALUES ($1, $2, $3) RETURNING *;

-- name: GetAnalysis :one
SELECT * FROM analyses WHERE id = $1;

-- name: LatestAnalysis :one
SELECT * FROM analyses WHERE workspace_id = $1 ORDER BY id DESC LIMIT 1;

-- name: UpdateAnalysisProgress :exec
UPDATE analyses SET status = $2, stages = $3, error = $4,
    started_at = COALESCE(started_at, CASE WHEN $2 = 'running' THEN now() END),
    finished_at = CASE WHEN $2 IN ('done', 'failed') THEN now() ELSE finished_at END
WHERE id = $1;

-- name: SaveRepoResult :exec
INSERT INTO repo_results (repo_id, commit_sha, analysis_id, data) VALUES ($1, $2, $3, $4)
ON CONFLICT (repo_id, commit_sha) DO UPDATE SET analysis_id = EXCLUDED.analysis_id, data = EXCLUDED.data, created_at = now();

-- name: LatestRepoResult :one
SELECT repo_id, commit_sha, analysis_id, data, created_at FROM repo_results WHERE repo_id = $1 ORDER BY created_at DESC LIMIT 1;

-- name: SaveWorkspaceResult :one
INSERT INTO workspace_results (workspace_id, analysis_id, shas, data) VALUES ($1, $2, $3, $4) RETURNING id;

-- name: LatestWorkspaceResult :one
SELECT * FROM workspace_results WHERE workspace_id = $1 ORDER BY id DESC LIMIT 1;

-- name: SaveRepoFile :exec
INSERT INTO repo_files (repo_id, commit_sha, path, content) VALUES ($1, $2, $3, $4)
ON CONFLICT (repo_id, commit_sha, path) DO UPDATE SET content = EXCLUDED.content;

-- name: GetRepoFile :one
SELECT content FROM repo_files WHERE repo_id = $1 AND commit_sha = $2 AND path = $3;

-- name: GetAICache :one
SELECT value FROM ai_cache WHERE key = $1;

-- name: PutAICache :exec
INSERT INTO ai_cache (key, kind, value) VALUES ($1, $2, $3)
ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, created_at = now();

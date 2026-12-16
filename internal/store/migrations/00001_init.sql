-- +goose Up
CREATE TABLE users (
    id           BIGSERIAL PRIMARY KEY,
    github_id    BIGINT UNIQUE,
    login        TEXT NOT NULL UNIQUE,
    name         TEXT NOT NULL DEFAULT '',
    avatar_url   TEXT NOT NULL DEFAULT '',
    -- GitHub token encrypted with APP_SECRET_KEY (AES-256-GCM). Never plain text.
    token_enc    BYTEA,
    scopes       TEXT NOT NULL DEFAULT '',
    is_demo      BOOLEAN NOT NULL DEFAULT false,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE sessions (
    -- sha256 of the cookie value; the raw value is never stored.
    id          TEXT PRIMARY KEY,
    user_id     BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    expires_at  TIMESTAMPTZ NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE repos (
    id              BIGSERIAL PRIMARY KEY,
    github_id       BIGINT UNIQUE,
    owner           TEXT NOT NULL,
    name            TEXT NOT NULL,
    full_name       TEXT NOT NULL UNIQUE,
    private         BOOLEAN NOT NULL DEFAULT false,
    default_branch  TEXT NOT NULL DEFAULT 'main',
    description     TEXT NOT NULL DEFAULT '',
    languages       JSONB NOT NULL DEFAULT '[]',
    size_kb         INTEGER NOT NULL DEFAULT 0,
    pushed_at       TIMESTAMPTZ,
    html_url        TEXT NOT NULL DEFAULT '',
    clone_url       TEXT NOT NULL DEFAULT '',
    -- Demo repos are read from testdata and never cloned.
    is_demo         BOOLEAN NOT NULL DEFAULT false,
    local_path      TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Which user can see which repo (validated on every read).
CREATE TABLE user_repos (
    user_id  BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    repo_id  BIGINT NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
    PRIMARY KEY (user_id, repo_id)
);

CREATE TABLE workspaces (
    id          BIGSERIAL PRIMARY KEY,
    slug        TEXT NOT NULL UNIQUE,
    name        TEXT NOT NULL,
    owner_id    BIGINT REFERENCES users(id) ON DELETE CASCADE,
    is_demo     BOOLEAN NOT NULL DEFAULT false,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE workspace_repos (
    workspace_id  BIGINT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    repo_id       BIGINT NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
    PRIMARY KEY (workspace_id, repo_id)
);

CREATE TABLE analyses (
    id            BIGSERIAL PRIMARY KEY,
    workspace_id  BIGINT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    created_by    BIGINT REFERENCES users(id) ON DELETE SET NULL,
    status        TEXT NOT NULL DEFAULT 'queued', -- queued | running | done | failed
    stages        JSONB NOT NULL DEFAULT '[]',
    error         TEXT NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    started_at    TIMESTAMPTZ,
    finished_at   TIMESTAMPTZ
);
CREATE INDEX analyses_workspace_idx ON analyses (workspace_id, id DESC);

-- Stage results, versioned by repo and commit.
CREATE TABLE repo_results (
    repo_id      BIGINT NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
    commit_sha   TEXT NOT NULL,
    analysis_id  BIGINT REFERENCES analyses(id) ON DELETE SET NULL,
    data         JSONB NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (repo_id, commit_sha)
);

CREATE TABLE workspace_results (
    id            BIGSERIAL PRIMARY KEY,
    workspace_id  BIGINT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    analysis_id   BIGINT REFERENCES analyses(id) ON DELETE SET NULL,
    shas          TEXT NOT NULL,
    data          JSONB NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX workspace_results_ws_idx ON workspace_results (workspace_id, id DESC);

-- Source of analyzed files, so citations and read_file never need a clone.
CREATE TABLE repo_files (
    repo_id     BIGINT NOT NULL REFERENCES repos(id) ON DELETE CASCADE,
    commit_sha  TEXT NOT NULL,
    path        TEXT NOT NULL,
    content     TEXT NOT NULL,
    PRIMARY KEY (repo_id, commit_sha, path)
);

CREATE TABLE ai_cache (
    key         TEXT PRIMARY KEY,
    kind        TEXT NOT NULL,
    value       JSONB NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE ai_cache;
DROP TABLE repo_files;
DROP TABLE workspace_results;
DROP TABLE repo_results;
DROP TABLE analyses;
DROP TABLE workspace_repos;
DROP TABLE workspaces;
DROP TABLE user_repos;
DROP TABLE repos;
DROP TABLE sessions;
DROP TABLE users;

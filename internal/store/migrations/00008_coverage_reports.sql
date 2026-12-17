-- Line coverage a person or a CI job hands to a workspace for one of its
-- repos, when the report is neither in the repo nor a GitHub artifact.

-- +goose Up
CREATE TABLE IF NOT EXISTS coverage_reports (
    workspace_id BIGINT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    repo         TEXT   NOT NULL,
    pct          DOUBLE PRECISION NOT NULL CHECK (pct >= 0 AND pct <= 100),
    format       TEXT   NOT NULL DEFAULT '',
    created_by   BIGINT REFERENCES users(id) ON DELETE SET NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, repo)
);

-- +goose Down
DROP TABLE IF EXISTS coverage_reports;

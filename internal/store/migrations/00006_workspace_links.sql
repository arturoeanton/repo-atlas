-- Links a person declares in a workspace: where a client from a package
-- (IRepositoryClient…) sends its calls, which the code cannot show.

-- +goose Up
CREATE TABLE IF NOT EXISTS workspace_links (
    workspace_id BIGINT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    from_repo    TEXT   NOT NULL,
    client_type  TEXT   NOT NULL,
    to_repo      TEXT   NOT NULL,
    created_by   BIGINT REFERENCES users(id) ON DELETE SET NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, from_repo, client_type)
);

-- +goose Down
DROP TABLE IF EXISTS workspace_links;

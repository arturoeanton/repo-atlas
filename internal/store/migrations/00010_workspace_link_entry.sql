-- The entry of the target repo a client's calls arrive at («POST
-- /data/{name}»), when a person says it: the sequence then goes on inside
-- that repo.

-- +goose Up
ALTER TABLE workspace_links ADD COLUMN IF NOT EXISTS to_entry TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE workspace_links DROP COLUMN IF EXISTS to_entry;

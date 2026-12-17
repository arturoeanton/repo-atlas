-- What a person corrects by hand in the C4 model of a workspace: the name of
-- an element, or a relation the code cannot show. Never mixed with what the
-- analysis reads: every edit is drawn with who made it.

-- +goose Up
CREATE TABLE IF NOT EXISTS workspace_c4_edits (
    workspace_id BIGINT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
    kind         TEXT   NOT NULL, -- name | rel
    target       TEXT   NOT NULL, -- the element; the source of a relation
    to_id        TEXT   NOT NULL DEFAULT '',
    text         TEXT   NOT NULL, -- the name, or the label of the relation
    created_by   BIGINT REFERENCES users(id) ON DELETE SET NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, kind, target, to_id)
);

-- +goose Down
DROP TABLE IF EXISTS workspace_c4_edits;

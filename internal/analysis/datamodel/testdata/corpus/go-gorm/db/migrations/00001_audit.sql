-- +goose Up
-- +goose StatementBegin
CREATE TABLE IF NOT EXISTS public.audit_log (
    id         BIGSERIAL PRIMARY KEY,
    user_id    BIGINT REFERENCES users (id),
    action     TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE TABLE legacy_sessions (
    token TEXT,
    user_id BIGINT
);
-- +goose StatementEnd

-- +goose Down
DROP TABLE audit_log;
DROP TABLE legacy_sessions;

-- AI configuration editable from the UI (provider priority, models, LM Studio
-- URL, Anthropic key). One row; when absent, the environment rules.

-- +goose Up
CREATE TABLE IF NOT EXISTS ai_settings (
    id            SMALLINT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    data          JSONB NOT NULL,
    -- Sealed with APP_SECRET_KEY (AES-GCM, subject "ai:anthropic"); never returned.
    anthropic_key BYTEA,
    updated_by    BIGINT REFERENCES users(id) ON DELETE SET NULL,
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE IF EXISTS ai_settings;

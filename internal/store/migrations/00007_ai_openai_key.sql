-- API key of the OpenAI-compatible provider (a company's own AI gateway),
-- editable from the AI settings like the other keys.

-- +goose Up
-- Sealed with APP_SECRET_KEY (AES-GCM, subject "ai:openai"); never returned.
ALTER TABLE ai_settings ADD COLUMN IF NOT EXISTS openai_key BYTEA;

-- +goose Down
ALTER TABLE ai_settings DROP COLUMN IF EXISTS openai_key;

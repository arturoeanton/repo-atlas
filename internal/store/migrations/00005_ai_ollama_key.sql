-- Ollama Cloud API key, editable from the AI settings (like the Anthropic one).

-- +goose Up
-- Sealed with APP_SECRET_KEY (AES-GCM, subject "ai:ollama"); never returned.
ALTER TABLE ai_settings ADD COLUMN IF NOT EXISTS ollama_key BYTEA;

-- +goose Down
ALTER TABLE ai_settings DROP COLUMN IF EXISTS ollama_key;

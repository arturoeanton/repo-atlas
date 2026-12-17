package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// AISettingsRow is the stored AI configuration (data is ai.Settings JSON).
type AISettingsRow struct {
	Data         []byte
	AnthropicKey []byte // sealed
	OllamaKey    []byte // sealed
	OpenAIKey    []byte // sealed
	UpdatedBy    string // login, "" when unknown
	UpdatedAt    time.Time
}

// GetAISettings returns the row, or ok=false when the environment rules.
func (s *Store) GetAISettings(ctx context.Context) (AISettingsRow, bool, error) {
	var r AISettingsRow
	var by *string
	err := s.Pool.QueryRow(ctx, `SELECT a.data, a.anthropic_key, a.ollama_key, a.openai_key, u.login, a.updated_at
		FROM ai_settings a LEFT JOIN users u ON u.id = a.updated_by WHERE a.id = 1`).Scan(&r.Data, &r.AnthropicKey, &r.OllamaKey, &r.OpenAIKey, &by, &r.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, false, nil
	}
	if by != nil {
		r.UpdatedBy = *by
	}
	return r, err == nil, err
}

// AISettingsVersion is cheap: what the selectors poll to notice a change.
func (s *Store) AISettingsVersion(ctx context.Context) (string, error) {
	var t time.Time
	err := s.Pool.QueryRow(ctx, `SELECT updated_at FROM ai_settings WHERE id = 1`).Scan(&t)
	if errors.Is(err, pgx.ErrNoRows) {
		return "env", nil
	}
	if err != nil {
		return "", err
	}
	return t.UTC().Format(time.RFC3339Nano), nil
}

// KeyChange says what to do with one stored key: Mode "keep" leaves it,
// "set" replaces it with Sealed, "clear" removes it.
type KeyChange struct {
	Mode   string
	Sealed []byte
}

// SaveAISettings stores the settings and applies the key changes.
func (s *Store) SaveAISettings(ctx context.Context, data []byte, anthropic, ollama, openai KeyChange, userID int64) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO ai_settings (id, data, anthropic_key, ollama_key, openai_key, updated_by, updated_at)
		VALUES (1, $1, CASE WHEN $2 = 'set' THEN $3::bytea END, CASE WHEN $5 = 'set' THEN $6::bytea END, CASE WHEN $7 = 'set' THEN $8::bytea END, $4, clock_timestamp())
		ON CONFLICT (id) DO UPDATE SET data = EXCLUDED.data,
			anthropic_key = CASE $2 WHEN 'set' THEN $3::bytea WHEN 'clear' THEN NULL ELSE ai_settings.anthropic_key END,
			ollama_key = CASE $5 WHEN 'set' THEN $6::bytea WHEN 'clear' THEN NULL ELSE ai_settings.ollama_key END,
			openai_key = CASE $7 WHEN 'set' THEN $8::bytea WHEN 'clear' THEN NULL ELSE ai_settings.openai_key END,
			updated_by = EXCLUDED.updated_by, updated_at = clock_timestamp()`,
		data, anthropic.Mode, anthropic.Sealed, userID, ollama.Mode, ollama.Sealed, openai.Mode, openai.Sealed)
	return err
}

// ResetAISettings goes back to the environment configuration.
func (s *Store) ResetAISettings(ctx context.Context) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM ai_settings WHERE id = 1`)
	return err
}

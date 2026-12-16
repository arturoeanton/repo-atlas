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
	UpdatedBy    string // login, "" when unknown
	UpdatedAt    time.Time
}

// GetAISettings returns the row, or ok=false when the environment rules.
func (s *Store) GetAISettings(ctx context.Context) (AISettingsRow, bool, error) {
	var r AISettingsRow
	var by *string
	err := s.Pool.QueryRow(ctx, `SELECT a.data, a.anthropic_key, u.login, a.updated_at
		FROM ai_settings a LEFT JOIN users u ON u.id = a.updated_by WHERE a.id = 1`).Scan(&r.Data, &r.AnthropicKey, &by, &r.UpdatedAt)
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

// SaveAISettings stores the settings. keyMode: "keep" leaves the stored key,
// "set" replaces it with sealedKey, "clear" removes it.
func (s *Store) SaveAISettings(ctx context.Context, data []byte, keyMode string, sealedKey []byte, userID int64) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO ai_settings (id, data, anthropic_key, updated_by, updated_at)
		VALUES (1, $1, CASE WHEN $2 = 'set' THEN $3::bytea END, $4, clock_timestamp())
		ON CONFLICT (id) DO UPDATE SET data = EXCLUDED.data,
			anthropic_key = CASE $2 WHEN 'set' THEN $3::bytea WHEN 'clear' THEN NULL ELSE ai_settings.anthropic_key END,
			updated_by = EXCLUDED.updated_by, updated_at = clock_timestamp()`, data, keyMode, sealedKey, userID)
	return err
}

// ResetAISettings goes back to the environment configuration.
func (s *Store) ResetAISettings(ctx context.Context) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM ai_settings WHERE id = 1`)
	return err
}

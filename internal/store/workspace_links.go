package store

import (
	"context"
	"time"
)

// WorkspaceLink is a client target a person declared in a workspace.
type WorkspaceLink struct {
	FromRepo   string
	ClientType string
	ToRepo     string
	ToEntry    string // the entry of ToRepo the calls arrive at, "" when nobody said
	By         string // login, "" when unknown
	At         time.Time
}

// WorkspaceLinks returns the declared links of a workspace.
func (s *Store) WorkspaceLinks(ctx context.Context, workspaceID int64) ([]WorkspaceLink, error) {
	rows, err := s.Pool.Query(ctx, `SELECT l.from_repo, l.client_type, l.to_repo, l.to_entry, COALESCE(u.login, ''), l.created_at
		FROM workspace_links l LEFT JOIN users u ON u.id = l.created_by
		WHERE l.workspace_id = $1 ORDER BY l.from_repo, l.client_type`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []WorkspaceLink
	for rows.Next() {
		var l WorkspaceLink
		if err := rows.Scan(&l.FromRepo, &l.ClientType, &l.ToRepo, &l.ToEntry, &l.By, &l.At); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// SetWorkspaceLink declares (or replaces) where a client goes.
func (s *Store) SetWorkspaceLink(ctx context.Context, workspaceID int64, from, client, to, entry string, userID int64) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO workspace_links (workspace_id, from_repo, client_type, to_repo, to_entry, created_by, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, clock_timestamp())
		ON CONFLICT (workspace_id, from_repo, client_type) DO UPDATE SET to_repo = EXCLUDED.to_repo, to_entry = EXCLUDED.to_entry,
			created_by = EXCLUDED.created_by, created_at = EXCLUDED.created_at`, workspaceID, from, client, to, entry, userID)
	return err
}

// DeleteWorkspaceLink removes a declared link.
func (s *Store) DeleteWorkspaceLink(ctx context.Context, workspaceID int64, from, client string) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM workspace_links WHERE workspace_id = $1 AND from_repo = $2 AND client_type = $3`, workspaceID, from, client)
	return err
}

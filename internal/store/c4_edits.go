package store

import "context"

// C4Edit is a correction a person made to the C4 model of a workspace.
type C4Edit struct {
	Kind   string // name | rel
	Target string
	To     string
	Text   string
	By     string // login, "" when unknown
}

// C4Edits returns the corrections of a workspace.
func (s *Store) C4Edits(ctx context.Context, workspaceID int64) ([]C4Edit, error) {
	rows, err := s.Pool.Query(ctx, `SELECT e.kind, e.target, e.to_id, e.text, COALESCE(u.login, '')
		FROM workspace_c4_edits e LEFT JOIN users u ON u.id = e.created_by
		WHERE e.workspace_id = $1 ORDER BY e.kind, e.target, e.to_id`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []C4Edit
	for rows.Next() {
		var e C4Edit
		if err := rows.Scan(&e.Kind, &e.Target, &e.To, &e.Text, &e.By); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// SetC4Edit stores (or replaces) a correction.
func (s *Store) SetC4Edit(ctx context.Context, workspaceID int64, e C4Edit, userID int64) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO workspace_c4_edits (workspace_id, kind, target, to_id, text, created_by, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, clock_timestamp())
		ON CONFLICT (workspace_id, kind, target, to_id) DO UPDATE SET text = EXCLUDED.text,
			created_by = EXCLUDED.created_by, created_at = EXCLUDED.created_at`, workspaceID, e.Kind, e.Target, e.To, e.Text, userID)
	return err
}

// DeleteC4Edit removes a correction.
func (s *Store) DeleteC4Edit(ctx context.Context, workspaceID int64, kind, target, to string) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM workspace_c4_edits WHERE workspace_id = $1 AND kind = $2 AND target = $3 AND to_id = $4`, workspaceID, kind, target, to)
	return err
}

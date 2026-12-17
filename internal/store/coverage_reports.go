package store

import (
	"context"
	"time"
)

// CoverageReport is the line coverage handed to a workspace for a repo.
type CoverageReport struct {
	Repo   string    `json:"repo"`
	Pct    float64   `json:"pct"`
	Format string    `json:"format,omitempty"`
	By     string    `json:"by,omitempty"`
	At     time.Time `json:"at"`
}

// CoverageReports lists the reports of a workspace, by repo.
func (s *Store) CoverageReports(ctx context.Context, workspaceID int64) (map[string]CoverageReport, error) {
	rows, err := s.Pool.Query(ctx, `SELECT c.repo, c.pct, c.format, COALESCE(u.login, ''), c.created_at
		FROM coverage_reports c LEFT JOIN users u ON u.id = c.created_by WHERE c.workspace_id = $1`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]CoverageReport{}
	for rows.Next() {
		var r CoverageReport
		if err := rows.Scan(&r.Repo, &r.Pct, &r.Format, &r.By, &r.At); err != nil {
			return nil, err
		}
		out[r.Repo] = r
	}
	return out, rows.Err()
}

// SetCoverageReport stores (or replaces) the report of a repo.
func (s *Store) SetCoverageReport(ctx context.Context, workspaceID int64, repo string, pct float64, format string, userID int64) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO coverage_reports (workspace_id, repo, pct, format, created_by, created_at)
		VALUES ($1, $2, $3, $4, $5, clock_timestamp())
		ON CONFLICT (workspace_id, repo) DO UPDATE SET pct = EXCLUDED.pct, format = EXCLUDED.format,
			created_by = EXCLUDED.created_by, created_at = EXCLUDED.created_at`, workspaceID, repo, pct, format, userID)
	return err
}

// DeleteCoverageReport removes the report of a repo.
func (s *Store) DeleteCoverageReport(ctx context.Context, workspaceID int64, repo string) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM coverage_reports WHERE workspace_id = $1 AND repo = $2`, workspaceID, repo)
	return err
}

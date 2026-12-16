package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	"github.com/arturoeanton/repo-atlas/internal/store/db"
)

const userCols = `id, github_id, login, name, avatar_url, token_enc, scopes, is_demo, created_at, updated_at`

func scanUser(row pgx.Row) (db.User, error) {
	var u db.User
	err := row.Scan(&u.ID, &u.GithubID, &u.Login, &u.Name, &u.AvatarUrl, &u.TokenEnc, &u.Scopes, &u.IsDemo, &u.CreatedAt, &u.UpdatedAt)
	return u, err
}

// UpsertGitHubUser stores a GitHub user keyed by its immutable github_id.
//
// The generated UpsertUser resolves conflicts by login, which lets a GitHub
// account named like an existing row (the "demo" user, or a login freed by a
// rename) take over that row with its workspaces and sessions. Here a row that
// holds the login but belongs to another identity is renamed out of the way
// first, so the new account never inherits it.
func (s *Store) UpsertGitHubUser(ctx context.Context, p db.UpsertUserParams) (db.User, error) {
	if !p.GithubID.Valid {
		return db.User{}, errors.New("falta el id de GitHub")
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return db.User{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `UPDATE users SET login = login || '~' || id::text, updated_at = now()
		WHERE login = $1 AND github_id IS DISTINCT FROM $2`, p.Login, p.GithubID); err != nil {
		return db.User{}, err
	}
	u, err := scanUser(tx.QueryRow(ctx, `INSERT INTO users (github_id, login, name, avatar_url, token_enc, scopes, is_demo)
		VALUES ($1, $2, $3, $4, $5, $6, false)
		ON CONFLICT (github_id) DO UPDATE SET
		    login = EXCLUDED.login, name = EXCLUDED.name, avatar_url = EXCLUDED.avatar_url,
		    token_enc = COALESCE(EXCLUDED.token_enc, users.token_enc), scopes = EXCLUDED.scopes, updated_at = now()
		RETURNING `+userCols, p.GithubID, p.Login, p.Name, p.AvatarUrl, p.TokenEnc, p.Scopes))
	if err != nil {
		return db.User{}, err
	}
	return u, tx.Commit(ctx)
}

// DemoUser returns the demo user (no GitHub identity, no token), creating it
// when missing. It never returns a GitHub-backed row.
func (s *Store) DemoUser(ctx context.Context) (db.User, error) {
	u, err := scanUser(s.Pool.QueryRow(ctx, `SELECT `+userCols+` FROM users WHERE is_demo AND github_id IS NULL ORDER BY id LIMIT 1`))
	if err == nil {
		return u, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return db.User{}, err
	}
	// "demo" may be taken by a GitHub account: fall back to a login GitHub
	// cannot issue ("~" is not allowed in GitHub logins).
	for _, login := range []string{"demo", "demo~local"} {
		u, err = scanUser(s.Pool.QueryRow(ctx, `INSERT INTO users (login, name, is_demo) VALUES ($1, 'Usuario demo', true)
			ON CONFLICT (login) DO NOTHING RETURNING `+userCols, login))
		if err == nil || !errors.Is(err, pgx.ErrNoRows) {
			return u, err
		}
	}
	return db.User{}, errors.New("no se pudo crear el usuario demo")
}

// RotateSession deletes a session (by its hash) so a new login never keeps a
// previous session id alive (session fixation), and purges expired sessions.
func (s *Store) RotateSession(ctx context.Context, oldHash string) error {
	if oldHash != "" {
		if err := s.DeleteSession(ctx, oldHash); err != nil {
			return err
		}
	}
	_, err := s.Pool.Exec(ctx, `DELETE FROM sessions WHERE expires_at < now()`)
	return err
}

// TakeTicketSession consumes a CLI login session created less than maxAgeSec
// seconds ago: the row is deleted (single use) and its user returned.
func (s *Store) TakeTicketSession(ctx context.Context, hash string, maxAgeSec int) (db.User, error) {
	var uid int64
	if err := s.Pool.QueryRow(ctx, `DELETE FROM sessions WHERE id = $1 AND expires_at > now()
		AND created_at > now() - make_interval(secs => $2) RETURNING user_id`, hash, float64(maxAgeSec)).Scan(&uid); err != nil {
		return db.User{}, err
	}
	return scanUser(s.Pool.QueryRow(ctx, `SELECT `+userCols+` FROM users WHERE id = $1`, uid))
}

// RevokeReposExcept drops the user's repo grants not in keep (repos the
// GitHub token no longer sees).
func (s *Store) RevokeReposExcept(ctx context.Context, userID int64, keep []int64) error {
	if keep == nil {
		keep = []int64{}
	}
	_, err := s.Pool.Exec(ctx, `DELETE FROM user_repos WHERE user_id = $1 AND NOT (repo_id = ANY($2::bigint[]))`, userID, keep)
	return err
}

// SealedToken is a user's encrypted GitHub token (for key rotation).
type SealedToken struct {
	UserID   int64
	GithubID int64
	Sealed   []byte
}

// SealedTokens lists every stored token.
func (s *Store) SealedTokens(ctx context.Context) ([]SealedToken, error) {
	rows, err := s.Pool.Query(ctx, `SELECT id, COALESCE(github_id, 0), token_enc FROM users WHERE token_enc IS NOT NULL ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SealedToken
	for rows.Next() {
		var t SealedToken
		if err := rows.Scan(&t.UserID, &t.GithubID, &t.Sealed); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ReplaceSealedToken stores a re-sealed token only if the row still holds
// the old ciphertext (a login in between wins).
func (s *Store) ReplaceSealedToken(ctx context.Context, userID int64, old, sealed []byte) (bool, error) {
	tag, err := s.Pool.Exec(ctx, `UPDATE users SET token_enc = $3 WHERE id = $1 AND token_enc = $2`, userID, old, sealed)
	return tag.RowsAffected() == 1, err
}

// RotateTokens re-seals every token with the sealer's current key and
// format. Tokens no configured key opens are counted as failed and left
// as they are (the user logs in again).
func (s *Store) RotateTokens(ctx context.Context, sealer *Sealer) (rotated, current, failed int, err error) {
	toks, err := s.SealedTokens(ctx)
	if err != nil {
		return 0, 0, 0, err
	}
	for _, t := range toks {
		sub := TokenSubject(t.GithubID)
		if sealer.Current(sub, t.Sealed) {
			current++
			continue
		}
		pt, err := sealer.Open(sub, t.Sealed)
		if err != nil {
			failed++
			continue
		}
		re, err := sealer.Seal(sub, pt)
		if err != nil {
			return rotated, current, failed, err
		}
		ok, err := s.ReplaceSealedToken(ctx, t.UserID, t.Sealed, re)
		if err != nil {
			return rotated, current, failed, err
		}
		if ok {
			rotated++
		}
	}
	return rotated, current, failed, nil
}

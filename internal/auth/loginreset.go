package auth

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
)

// LoginProtection is what the admin list shows about an account's login.
type LoginProtection struct {
	TwoFactor bool `json:"twoFactor"`
	Passkeys  int  `json:"passkeys"`
}

// LoginProtections returns the protection of every account that has any.
func (s *Service) LoginProtections(ctx context.Context) (map[int64]LoginProtection, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT u.id,
		       EXISTS (SELECT 1 FROM user_two_factor t WHERE t.user_id = u.id AND t.enabled_at IS NOT NULL),
		       (SELECT count(*) FROM user_passkeys p WHERE p.user_id = u.id)
		  FROM users u`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]LoginProtection{}
	for rows.Next() {
		var id int64
		var p LoginProtection
		if err := rows.Scan(&id, &p.TwoFactor, &p.Passkeys); err != nil {
			return nil, err
		}
		out[id] = p
	}
	return out, rows.Err()
}

// ResetLoginSecurity is the way back for somebody who lost their second
// factor: it removes two-factor sign-in, recovery codes and passkeys and signs
// the person out everywhere. The password and app passwords stay.
func (s *Service) ResetLoginSecurity(ctx context.Context, id int64) (User, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	u, err := scanUser(tx.QueryRow(ctx, `SELECT `+userCols+` FROM users WHERE id = $1 FOR UPDATE`, id))
	if err != nil {
		return User{}, err
	}
	// Passkeys before sessions: a passkey login in progress locks its passkey,
	// so its session exists by the time the sessions are deleted.
	for _, table := range []string{"user_passkeys", "user_two_factor", "user_recovery_codes", "sessions"} {
		if _, err := tx.Exec(ctx, `DELETE FROM `+table+` WHERE user_id = $1`, id); err != nil {
			return User{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return User{}, err
	}
	s.invalidate()
	return u, nil
}

// ResetLoginSecurityByName is ResetLoginSecurity for the command line.
func (s *Service) ResetLoginSecurityByName(ctx context.Context, username string) (User, error) {
	var id int64
	err := s.pool.QueryRow(ctx, `SELECT id FROM users WHERE username_key = $1`, strings.ToLower(strings.TrimSpace(username))).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNotFound
	}
	if err != nil {
		return User{}, err
	}
	return s.ResetLoginSecurity(ctx, id)
}

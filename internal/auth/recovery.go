package auth

import (
	"context"
	"crypto/rand"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Recovery codes replace the authenticator app when it is gone. Each works
// once. 12 characters of 5 bits are 60 bits of randomness, plenty behind the
// login limits, so a fast hash is enough to store them.
const (
	recoveryCodeCount  = 10
	recoveryCodeLength = 12
)

// newRecoveryCode returns a code in the form xxxx-xxxx-xxxx.
func newRecoveryCode() (string, error) {
	b := make([]byte, recoveryCodeLength)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	var out strings.Builder
	for i, c := range b {
		if i > 0 && i%4 == 0 {
			out.WriteByte('-')
		}
		out.WriteByte(secretAlphabet[c&31])
	}
	return out.String(), nil
}

// hashRecoveryCode hashes a code as typed: case, spaces and dashes don't matter.
func hashRecoveryCode(code string) []byte {
	code = strings.ReplaceAll(strings.ToLower(stripSpaces(code)), "-", "")
	return hashSecret(code)
}

// replaceRecoveryCodes makes a new set and drops the old one.
func replaceRecoveryCodes(ctx context.Context, tx pgx.Tx, userID int64) ([]string, error) {
	if _, err := tx.Exec(ctx, `DELETE FROM user_recovery_codes WHERE user_id = $1`, userID); err != nil {
		return nil, err
	}
	codes := make([]string, 0, recoveryCodeCount)
	for range recoveryCodeCount {
		code, err := newRecoveryCode()
		if err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO user_recovery_codes (user_id, code_hash) VALUES ($1, $2)`, userID, hashRecoveryCode(code)); err != nil {
			return nil, err
		}
		codes = append(codes, code)
	}
	return codes, nil
}

// redeemRecoveryCode uses a code up. Deleting is the check, so that only one
// of several parallel requests with the same code gets in.
func (s *Security) redeemRecoveryCode(ctx context.Context, userID int64, code string) error {
	tag, err := s.svc.pool.Exec(ctx, `DELETE FROM user_recovery_codes WHERE user_id = $1 AND code_hash = $2`, userID, hashRecoveryCode(code))
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrTwoFactorInvalid
	}
	s.log.Info("a recovery code was used", "user_id", userID)
	return nil
}

// RegenerateRecoveryCodes replaces all recovery codes of a person.
func (s *Security) RegenerateRecoveryCodes(ctx context.Context, userID int64, password, code, clientIP string) ([]string, error) {
	var codes []string
	err := s.reauthenticate(ctx, userID, password, clientIP, func() error {
		if err := s.requireCode(ctx, userID, code); err != nil {
			return err
		}
		tx, err := s.svc.pool.Begin(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
		// Locking the row serializes this with switching the second factor off.
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM user_two_factor WHERE user_id = $1 FOR UPDATE`, userID).Scan(&one); err != nil {
			return err
		}
		if codes, err = replaceRecoveryCodes(ctx, tx, userID); err != nil {
			return err
		}
		return tx.Commit(ctx)
	})
	return codes, err
}

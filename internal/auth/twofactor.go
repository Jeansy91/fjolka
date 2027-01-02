package auth

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
)

var (
	ErrTwoFactorRequired   = errors.New("enter the code from your authenticator app or a recovery code")
	ErrTwoFactorInvalid    = errors.New("the code is not valid")
	ErrTwoFactorEnabled    = errors.New("two-factor sign-in is already on")
	ErrTwoFactorNotEnabled = errors.New("two-factor sign-in is off")
	ErrTwoFactorNoSetup    = errors.New("start the two-factor setup first")
)

const totpIssuer = "Fjolka"

var base32NoPad = base32.StdEncoding.WithPadding(base32.NoPadding)

// TwoFactorSetup is what an authenticator app needs: the secret to type, or
// the same as a link for a QR code.
type TwoFactorSetup struct {
	Secret string `json:"secret"`
	URI    string `json:"uri"`
}

// TwoFactorStatus says whether somebody signs in with a second factor.
type TwoFactorStatus struct {
	Enabled           bool       `json:"enabled"`
	EnabledAt         *time.Time `json:"enabledAt"`
	RecoveryCodesLeft int        `json:"recoveryCodesLeft"`
}

// TwoFactor returns the state of a person's second factor.
func (s *Security) TwoFactor(ctx context.Context, userID int64) (TwoFactorStatus, error) {
	var st TwoFactorStatus
	err := s.svc.pool.QueryRow(ctx, `SELECT
		(SELECT enabled_at FROM user_two_factor WHERE user_id = $1),
		(SELECT count(*) FROM user_recovery_codes WHERE user_id = $1)`, userID).
		Scan(&st.EnabledAt, &st.RecoveryCodesLeft)
	st.Enabled = st.EnabledAt != nil
	return st, err
}

func (s *Security) twoFactorEnabled(ctx context.Context, userID int64) (bool, error) {
	var on bool
	err := s.svc.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM user_two_factor WHERE user_id = $1 AND enabled_at IS NOT NULL)`, userID).Scan(&on)
	return on, err
}

// SetupTwoFactor makes a new secret. It changes nothing about the login until
// EnableTwoFactor proves that the person's app has it; asking again replaces
// an unconfirmed secret.
func (s *Security) SetupTwoFactor(ctx context.Context, u User, password, clientIP string) (TwoFactorSetup, error) {
	var out TwoFactorSetup
	err := s.reauthenticate(ctx, u.ID, password, clientIP, func() error {
		secret := make([]byte, totpSecretLength)
		if _, err := rand.Read(secret); err != nil {
			return err
		}
		enc, err := s.keys.Seal(secret)
		if err != nil {
			return err
		}
		tag, err := s.svc.pool.Exec(ctx, `
			INSERT INTO user_two_factor (user_id, secret_enc, key_id) VALUES ($1, $2, $3)
			ON CONFLICT (user_id) DO UPDATE SET secret_enc = excluded.secret_enc, key_id = excluded.key_id, last_step = 0, created_at = now()
			 WHERE user_two_factor.enabled_at IS NULL`, u.ID, enc, s.keys.ID())
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrTwoFactorEnabled
		}
		out.Secret = base32NoPad.EncodeToString(secret)
		out.URI = otpauthURI(u.Username, out.Secret)
		return nil
	})
	return out, err
}

func otpauthURI(username, secret string) string {
	// PathEscape leaves ':' alone, which would split the label in the wrong place.
	label := totpIssuer + ":" + strings.ReplaceAll(url.PathEscape(username), ":", "%3A")
	return "otpauth://totp/" + label + "?secret=" + secret + "&issuer=" + url.QueryEscape(totpIssuer)
}

// EnableTwoFactor switches the second factor on once the person shows a code
// of the secret from SetupTwoFactor, and returns the recovery codes.
func (s *Security) EnableTwoFactor(ctx context.Context, userID int64, code, clientIP string) ([]string, error) {
	var enc []byte
	var keyID string
	var enabled bool
	err := s.svc.pool.QueryRow(ctx, `SELECT secret_enc, key_id, enabled_at IS NOT NULL FROM user_two_factor WHERE user_id = $1`, userID).
		Scan(&enc, &keyID, &enabled)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrTwoFactorNoSetup
	}
	if err != nil {
		return nil, err
	}
	if enabled {
		return nil, ErrTwoFactorEnabled
	}
	code = stripSpaces(code)
	if code == "" {
		return nil, ErrTwoFactorRequired
	}
	pairKey, ipKey, userKey := passwordKeys(clientIP, userID)
	if _, allowed := s.svc.web.reserve(pairKey, ipKey, userKey); !allowed {
		return nil, ErrTooManyAttempts
	}
	codeKey := strconv.FormatInt(userID, 10)
	if !s.codes.reserve(codeKey) {
		s.svc.web.giveBack(pairKey, ipKey, userKey)
		return nil, ErrTooManyAttempts
	}
	secret, err := s.keys.Open(enc, keyID)
	if err != nil {
		s.log.Error("cannot open a two-factor secret, was FJOLKA_SECRET_KEY changed?", "user_id", userID, "err", err)
		return nil, ErrTwoFactorInvalid
	}
	step, ok := matchTOTP(secret, code, s.now())
	if !ok {
		return nil, ErrTwoFactorInvalid
	}
	tx, err := s.svc.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	// The secret in the condition: a new setup in the meantime must not be
	// switched on by a code of the old one.
	tag, err := tx.Exec(ctx, `UPDATE user_two_factor SET enabled_at = now(), last_step = $3
		WHERE user_id = $1 AND secret_enc = $2 AND enabled_at IS NULL`, userID, enc, step)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() != 1 {
		return nil, ErrTwoFactorNoSetup
	}
	codes, err := replaceRecoveryCodes(ctx, tx, userID)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	s.codes.release(codeKey)
	s.svc.web.giveBack(pairKey, ipKey, userKey)
	return codes, nil
}

// DisableTwoFactor removes the second factor and the recovery codes.
func (s *Security) DisableTwoFactor(ctx context.Context, userID int64, password, code, clientIP string) error {
	return s.reauthenticate(ctx, userID, password, clientIP, func() error {
		if err := s.requireCode(ctx, userID, code); err != nil {
			return err
		}
		tx, err := s.svc.pool.Begin(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
		if _, err := tx.Exec(ctx, `DELETE FROM user_two_factor WHERE user_id = $1`, userID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM user_recovery_codes WHERE user_id = $1`, userID); err != nil {
			return err
		}
		return tx.Commit(ctx)
	})
}

// requireCode is verifyCode for an account that must have a second factor.
func (s *Security) requireCode(ctx context.Context, userID int64, code string) error {
	on, err := s.twoFactorEnabled(ctx, userID)
	if err != nil {
		return err
	}
	if !on {
		return ErrTwoFactorNotEnabled
	}
	return s.verifyCode(ctx, userID, code)
}

// stripSpaces removes the spaces apps and people put into codes.
func stripSpaces(code string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, code)
}

func isTOTPCode(code string) bool {
	return len(code) == totpDigits && strings.Trim(code, "0123456789") == ""
}

// verifyCode checks a TOTP or recovery code of an account with a second
// factor, and uses it up. The caller limits attempts per address; six-digit
// codes are also limited per account here. Recovery codes are too long to be
// guessed, so a locked account can still get in with one.
func (s *Security) verifyCode(ctx context.Context, userID int64, code string) error {
	code = stripSpaces(code)
	if code == "" {
		return ErrTwoFactorRequired
	}
	if !isTOTPCode(code) {
		return s.redeemRecoveryCode(ctx, userID, code)
	}
	key := strconv.FormatInt(userID, 10)
	// Counted before the check, so parallel guesses can't overshoot.
	if !s.codes.reserve(key) {
		return ErrTooManyAttempts
	}
	err := s.useTOTP(ctx, userID, code)
	if !errors.Is(err, ErrTwoFactorInvalid) {
		s.codes.release(key)
	}
	return err
}

// useTOTP accepts a code once: the step of an accepted code is kept, and only
// later steps count from then on.
func (s *Security) useTOTP(ctx context.Context, userID int64, code string) error {
	var enc []byte
	var keyID string
	err := s.svc.pool.QueryRow(ctx, `SELECT secret_enc, key_id FROM user_two_factor WHERE user_id = $1 AND enabled_at IS NOT NULL`, userID).
		Scan(&enc, &keyID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrTwoFactorInvalid
	}
	if err != nil {
		return err
	}
	secret, err := s.keys.Open(enc, keyID)
	if err != nil {
		// Recovery codes don't depend on the key and keep working.
		s.log.Error("cannot open a two-factor secret, was FJOLKA_SECRET_KEY changed?", "user_id", userID, "err", err)
		return ErrTwoFactorInvalid
	}
	step, ok := matchTOTP(secret, code, s.now())
	if !ok {
		return ErrTwoFactorInvalid
	}
	tag, err := s.svc.pool.Exec(ctx, `UPDATE user_two_factor SET last_step = $2 WHERE user_id = $1 AND last_step < $2`, userID, step)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrTwoFactorInvalid
	}
	return nil
}

// Reencrypt re-encrypts TOTP secrets that were sealed with another key than
// the current one. Secrets whose key is unknown are left alone: their codes
// don't work until the old key is back, recovery codes do.
func (s *Security) Reencrypt(ctx context.Context) error {
	rows, err := s.svc.pool.Query(ctx, `SELECT user_id, secret_enc, key_id FROM user_two_factor WHERE key_id <> $1`, s.keys.ID())
	if err != nil {
		return err
	}
	type row struct {
		UserID int64
		Enc    []byte
		KeyID  string
	}
	todo, err := pgx.CollectRows(rows, pgx.RowToStructByPos[row])
	if err != nil {
		return err
	}
	moved, unreadable := 0, 0
	for _, r := range todo {
		plain, err := s.keys.Open(r.Enc, r.KeyID)
		if err != nil {
			unreadable++
			continue
		}
		enc, err := s.keys.Seal(plain)
		if err != nil {
			return err
		}
		// The key id in the condition keeps a concurrent change from being overwritten.
		if _, err := s.svc.pool.Exec(ctx, `UPDATE user_two_factor SET secret_enc = $2, key_id = $3 WHERE user_id = $1 AND key_id = $4`,
			r.UserID, enc, s.keys.ID(), r.KeyID); err != nil {
			return err
		}
		moved++
	}
	if moved > 0 {
		s.log.Info("re-encrypted two-factor secrets with the current key", "count", moved)
	}
	if unreadable > 0 {
		s.log.Warn("some two-factor secrets were encrypted with a key this server does not have; "+
			"those people need a recovery code or the old FJOLKA_SECRET_KEY to sign in", "count", unreadable)
	}
	return nil
}

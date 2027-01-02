package auth

import (
	"context"
	"errors"
	"log/slog"
	"time"
)

// codeFailLimit is how many wrong six-digit codes one account may see per
// window, from all addresses together: a code is only one of a million.
const codeFailLimit = 10

// Security manages what protects a login besides the password: two-factor
// sign-in with recovery codes, and passkeys.
type Security struct {
	svc  *Service
	keys *Keys
	log  *slog.Logger
	// codes limits guesses of six-digit codes per account.
	codes      *limiter
	ceremonies *ceremonies
	now        func() time.Time
}

// NewSecurity creates the manager and makes logins of svc check second
// factors with it. Call it before the server starts.
func NewSecurity(svc *Service, keys *Keys, log *slog.Logger) *Security {
	s := &Security{svc: svc, keys: keys, log: log, codes: newLimiter(codeFailLimit, limitWindow), ceremonies: newCeremonies(), now: time.Now}
	svc.security = s
	return s
}

// reauthenticate checks the password of a signed-in person before their login
// protection changes, so that a stolen session alone can't do that. then runs
// after a right password and may ask for the second factor. Wrong passwords
// and codes count against the same limits as in ChangePassword; a success only
// gives its own count back.
func (s *Security) reauthenticate(ctx context.Context, userID int64, password, clientIP string, then func() error) error {
	pairKey, ipKey, userKey := passwordKeys(clientIP, userID)
	if _, allowed := s.svc.web.reserve(pairKey, ipKey, userKey); !allowed {
		return ErrTooManyAttempts
	}
	err := s.checkOwnPassword(ctx, userID, password)
	if err == nil && then != nil {
		err = then()
	}
	if err == nil || errors.Is(err, ErrTwoFactorRequired) || errors.Is(err, ErrTwoFactorEnabled) ||
		errors.Is(err, ErrTwoFactorNotEnabled) || errors.Is(err, ErrTooManyAttempts) {
		s.svc.web.giveBack(pairKey, ipKey, userKey)
	}
	return err
}

func (s *Security) checkOwnPassword(ctx context.Context, userID int64, password string) error {
	var hash string
	if err := s.svc.pool.QueryRow(ctx, `SELECT password_hash FROM users WHERE id = $1`, userID).Scan(&hash); err != nil {
		return err
	}
	match, err := CheckPasswordContext(ctx, hash, password)
	if err != nil {
		return err
	}
	if !match {
		return ErrInvalidCredentials
	}
	return nil
}

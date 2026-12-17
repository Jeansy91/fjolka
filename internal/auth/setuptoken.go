package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"errors"
	"strings"
	"sync"
	"time"
)

// ErrSetupToken means the setup token is missing or wrong.
var ErrSetupToken = errors.New("invalid setup token")

// MinSetupTokenLen is the shortest accepted FJOLKA_SETUP_TOKEN, after
// normalization.
const MinSetupTokenLen = 16

// SetupToken is the one-time secret that first-run setup requires. It lives in
// memory only: the server prints it to its log, so only people with access to
// the log (or the environment) can create the first admin.
type SetupToken struct {
	mu      sync.Mutex
	hash    [32]byte
	active  bool
	limiter *limiter
}

func normalizeSetupToken(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '-' || r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			return -1
		}
		return r
	}, s)
	return strings.ToUpper(s)
}

func newSetupToken(normalized string) *SetupToken {
	return &SetupToken{hash: sha256.Sum256([]byte(normalized)), active: true, limiter: newLimiter(10, 15*time.Minute)}
}

// NewSetupToken creates a random token with 160 bits. display is the grouped
// form to show to the person doing the setup.
func NewSetupToken() (t *SetupToken, display string, err error) {
	var b [20]byte
	if _, err := rand.Read(b[:]); err != nil {
		return nil, "", err
	}
	raw := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b[:])
	groups := make([]string, 0, len(raw)/4)
	for i := 0; i < len(raw); i += 4 {
		groups = append(groups, raw[i:min(i+4, len(raw))])
	}
	return newSetupToken(raw), strings.Join(groups, "-"), nil
}

// SetupTokenFrom uses a token chosen by the operator (FJOLKA_SETUP_TOKEN).
func SetupTokenFrom(configured string) (*SetupToken, error) {
	n := normalizeSetupToken(configured)
	if len(n) < MinSetupTokenLen {
		return nil, errors.New("must have at least 16 characters")
	}
	return newSetupToken(n), nil
}

// Check compares a token from a client in constant time. Failed attempts
// count per client address; ErrTooManyAttempts is returned when it is too
// many. A nil or invalidated token never matches.
func (t *SetupToken) Check(clientIP, given string) error {
	if t == nil {
		return ErrSetupToken
	}
	if !t.limiter.reserve(clientIP) {
		return ErrTooManyAttempts
	}
	t.mu.Lock()
	active, want := t.active, t.hash
	t.mu.Unlock()
	got := sha256.Sum256([]byte(normalizeSetupToken(given)))
	if subtle.ConstantTimeCompare(got[:], want[:]) != 1 || !active {
		return ErrSetupToken
	}
	t.limiter.release(clientIP)
	return nil
}

// Invalidate makes the token unusable. It is called after a successful setup.
func (t *SetupToken) Invalidate() {
	if t == nil {
		return
	}
	t.mu.Lock()
	t.active = false
	t.mu.Unlock()
}

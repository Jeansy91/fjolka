package auth

import (
	"context"
	"crypto/md5" //nolint:gosec // the Subsonic token scheme is defined as md5(password + salt)
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

// MaxAppPasswords is how many app passwords one person can have.
const MaxAppPasswords = 20

var (
	ErrInvalidAppName      = errors.New("name must be 1–64 characters")
	ErrTooManyAppPasswords = errors.New("too many app passwords, revoke one first")
	ErrInvalidAPIKey       = errors.New("invalid API key")
)

// secretAlphabet has 32 characters (no 0, o, 1 or l), so a random byte maps
// to one without bias and the secret is easy to read and type.
const secretAlphabet = "abcdefghijkmnpqrstuvwxyz23456789" // gitleaks:allow (character set, not a secret)

// secretLength characters of 5 bits each are 100 bits of randomness.
const secretLength = 20

// touchEvery is how often last_used_at of one app password is written.
const touchEvery = 5 * time.Minute

// AppPassword is an app password without its secret.
type AppPassword struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"createdAt"`
	LastUsedAt *time.Time `json:"lastUsedAt"`
}

// AppPasswords manages the per-app secrets used by the Subsonic API and
// checks the three ways a Subsonic client can prove it knows one: the
// password itself, a token (md5 of password and salt) and an API key.
type AppPasswords struct {
	svc  *Service
	keys *Keys
	log  *slog.Logger

	mu    sync.Mutex
	cache map[[32]byte]cachedApp
	// touched remembers when last_used_at of an app password was written.
	touched map[int64]time.Time
}

type cachedApp struct {
	user    User
	appID   int64
	checked time.Time
}

// NewAppPasswords creates the manager. Changes to accounts (password reset,
// role change, deletion) drop its cache, like the session cache.
func NewAppPasswords(svc *Service, keys *Keys, log *slog.Logger) *AppPasswords {
	a := &AppPasswords{svc: svc, keys: keys, log: log, cache: map[[32]byte]cachedApp{}, touched: map[int64]time.Time{}}
	svc.onChange = append(svc.onChange, a.invalidate)
	return a
}

func (a *AppPasswords) invalidate() {
	a.mu.Lock()
	clear(a.cache)
	a.mu.Unlock()
}

func newSecret() (string, error) {
	b := make([]byte, secretLength)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	for i := range b {
		b[i] = secretAlphabet[b[i]&31]
	}
	return string(b), nil
}

func hashSecret(secret string) []byte {
	h := sha256.Sum256([]byte(secret))
	return h[:]
}

// List returns a person's app passwords, newest first.
func (a *AppPasswords) List(ctx context.Context, userID int64) ([]AppPassword, error) {
	rows, err := a.svc.pool.Query(ctx, `
		SELECT id, name, created_at, last_used_at FROM subsonic_app_passwords
		 WHERE user_id = $1 ORDER BY created_at DESC, id DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AppPassword{}
	for rows.Next() {
		var p AppPassword
		if err := rows.Scan(&p.ID, &p.Name, &p.CreatedAt, &p.LastUsedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Create makes a new app password and returns its secret. The secret is not
// stored in a readable form and can never be shown again.
func (a *AppPasswords) Create(ctx context.Context, userID int64, name string) (AppPassword, string, error) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n < 1 || n > 64 {
		return AppPassword{}, "", ErrInvalidAppName
	}
	secret, err := newSecret()
	if err != nil {
		return AppPassword{}, "", err
	}
	enc, err := a.keys.Seal([]byte(secret))
	if err != nil {
		return AppPassword{}, "", err
	}
	tx, err := a.svc.pool.Begin(ctx)
	if err != nil {
		return AppPassword{}, "", err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	// Locking the user serializes concurrent creates, so the limit holds.
	if _, err := scanUser(tx.QueryRow(ctx, `SELECT `+userCols+` FROM users WHERE id = $1 FOR UPDATE`, userID)); err != nil {
		return AppPassword{}, "", err
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM subsonic_app_passwords WHERE user_id = $1`, userID).Scan(&n); err != nil {
		return AppPassword{}, "", err
	}
	if n >= MaxAppPasswords {
		return AppPassword{}, "", ErrTooManyAppPasswords
	}
	var p AppPassword
	err = tx.QueryRow(ctx, `
		INSERT INTO subsonic_app_passwords (user_id, name, secret_enc, key_id, secret_hash)
		VALUES ($1, $2, $3, $4, $5) RETURNING id, name, created_at, last_used_at`,
		userID, name, enc, a.keys.ID(), hashSecret(secret)).Scan(&p.ID, &p.Name, &p.CreatedAt, &p.LastUsedAt)
	if err != nil {
		return AppPassword{}, "", err
	}
	return p, secret, tx.Commit(ctx)
}

// Revoke deletes one of a person's app passwords. Apps using it are signed
// out immediately.
func (a *AppPasswords) Revoke(ctx context.Context, userID, id int64) error {
	tag, err := a.svc.pool.Exec(ctx, `DELETE FROM subsonic_app_passwords WHERE id = $1 AND user_id = $2`, id, userID)
	if err != nil {
		return err
	}
	a.invalidate()
	a.mu.Lock()
	delete(a.touched, id)
	a.mu.Unlock()
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// Reencrypt re-encrypts app passwords that were sealed with another key than
// the current one, for example after FJOLKA_SECRET_KEY was set. Values whose
// key is unknown are left alone (token logins fail for them; the other two
// ways keep working, and the old key can be put back). The key stored in the
// database is not removed here, other secrets (download clients, Prowlarr)
// may still use it; see Keys.RemoveDBKeyIfUnused.
func (a *AppPasswords) Reencrypt(ctx context.Context) error {
	rows, err := a.svc.pool.Query(ctx, `SELECT id, secret_enc, key_id FROM subsonic_app_passwords WHERE key_id <> $1`, a.keys.ID())
	if err != nil {
		return err
	}
	type row struct {
		id    int64
		enc   []byte
		keyID string
	}
	var todo []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.enc, &r.keyID); err != nil {
			rows.Close()
			return err
		}
		todo = append(todo, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	moved, unreadable := 0, 0
	for _, r := range todo {
		plain, err := a.keys.Open(r.enc, r.keyID)
		if err != nil {
			unreadable++
			continue
		}
		enc, err := a.keys.Seal(plain)
		if err != nil {
			return err
		}
		// The key id in the condition keeps a concurrent change from being overwritten.
		if _, err := a.svc.pool.Exec(ctx, `UPDATE subsonic_app_passwords SET secret_enc = $2, key_id = $3 WHERE id = $1 AND key_id = $4`,
			r.id, enc, a.keys.ID(), r.keyID); err != nil {
			return err
		}
		moved++
	}
	if moved > 0 {
		a.log.Info("re-encrypted app passwords with the current key", "count", moved)
	}
	if unreadable > 0 {
		a.log.Warn("some app passwords were encrypted with a key this server does not have; "+
			"they still work as plain password or API key, token logins need the old FJOLKA_SECRET_KEY", "count", unreadable)
	}
	return nil
}

// Credentials are what a Subsonic request sends. Exactly one of Password,
// Token (with Salt) or APIKey is set; Username goes with the first two.
type Credentials struct {
	Username string
	Password string
	Token    string
	Salt     string
	APIKey   string
}

// Authenticate checks Subsonic credentials and returns the person. Failures
// are counted per client address and username, per address overall and per
// username across addresses (separate from the web login's counters); successes
// give their count back, so a client that sends a fresh salt with every request
// doesn't use up its budget. Too many failures make later
// attempts fail with ErrTooManyAttempts until the window passes.
func (a *AppPasswords) Authenticate(ctx context.Context, c Credentials, clientIP string) (User, error) {
	userKey := ""
	if c.APIKey == "" {
		// Names that can't exist are rejected before any limiter entry.
		var valid bool
		if userKey, valid = loginName(c.Username); !valid {
			return User{}, ErrInvalidCredentials
		}
	}
	var ck [32]byte
	switch {
	case c.APIKey != "":
		ck = sha256.Sum256([]byte("k\x00" + c.APIKey))
	case c.Token != "":
		ck = sha256.Sum256([]byte("t\x00" + userKey + "\x00" + c.Token + "\x00" + c.Salt))
	default:
		ck = sha256.Sum256([]byte("p\x00" + userKey + "\x00" + c.Password))
	}
	a.mu.Lock()
	hit, ok := a.cache[ck]
	a.mu.Unlock()
	if ok && time.Since(hit.checked) < cacheTTL {
		a.touch(ctx, hit.appID)
		return hit.user, nil
	}

	// The attempt is counted before the lookup, so parallel guesses can't
	// overshoot the limit. API keys have no username: only the address counts.
	// The Subsonic API has its own limiters, apart from the web login's.
	pairKey := "sub:" + clientIP + "\x00" + userKey
	limitUser := "s:" + userKey
	if c.APIKey != "" {
		pairKey, limitUser = "subkey:"+clientIP, ""
	}
	done, allowed := a.svc.sub.reserve(pairKey, clientIP, limitUser)
	if !allowed {
		return User{}, ErrTooManyAttempts
	}
	u, appID, err := a.lookup(ctx, c, userKey)
	if err != nil {
		// Only wrong credentials keep their count (not, say, database errors).
		done(!errors.Is(err, ErrInvalidCredentials) && !errors.Is(err, ErrInvalidAPIKey))
		return User{}, err
	}
	done(true)
	a.mu.Lock()
	if len(a.cache) > 10000 {
		clear(a.cache)
	}
	a.cache[ck] = cachedApp{user: u, appID: appID, checked: time.Now()}
	a.mu.Unlock()
	a.touch(ctx, appID)
	return u, nil
}

func (a *AppPasswords) lookup(ctx context.Context, c Credentials, userKey string) (User, int64, error) {
	var u User
	switch {
	case c.APIKey != "":
		want := hashSecret(c.APIKey)
		var got []byte
		var id int64
		err := a.svc.pool.QueryRow(ctx, `
			SELECT u.id, u.username, u.display_name, u.role, u.created_at, u.last_login_at, u.discovery_range, u.discovery_fetch, u.playlist_blend, u.avatar_rev, ap.id, ap.secret_hash
			  FROM subsonic_app_passwords ap JOIN users u ON u.id = ap.user_id
			 WHERE ap.secret_hash = $1`, want).
			Scan(&u.ID, &u.Username, &u.DisplayName, &u.Role, &u.CreatedAt, &u.LastLoginAt, &u.DiscoveryRange, &u.DiscoveryFetch, &u.PlaylistBlend, &u.AvatarRev, &id, &got)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && subtle.ConstantTimeCompare(got, want) != 1) {
			return User{}, 0, ErrInvalidAPIKey
		}
		return u, id, err

	case c.Token != "":
		rows, err := a.svc.pool.Query(ctx, `
			SELECT u.id, u.username, u.display_name, u.role, u.created_at, u.last_login_at, u.discovery_range, u.discovery_fetch, u.playlist_blend, u.avatar_rev, ap.id, ap.secret_enc, ap.key_id
			  FROM subsonic_app_passwords ap JOIN users u ON u.id = ap.user_id
			 WHERE u.username_key = $1`, userKey)
		if err != nil {
			return User{}, 0, err
		}
		defer rows.Close()
		token := []byte(strings.ToLower(c.Token))
		var found bool
		var foundID int64
		for rows.Next() {
			var cand User
			var id int64
			var enc []byte
			var keyID string
			if err := rows.Scan(&cand.ID, &cand.Username, &cand.DisplayName, &cand.Role, &cand.CreatedAt, &cand.LastLoginAt, &cand.DiscoveryRange, &cand.DiscoveryFetch, &cand.PlaylistBlend, &cand.AvatarRev, &id, &enc, &keyID); err != nil {
				return User{}, 0, err
			}
			secret, err := a.keys.Open(enc, keyID)
			if err != nil {
				continue // sealed with a key we don't have; the other logins still work
			}
			sum := md5.Sum(append(secret, c.Salt...)) //nolint:gosec // see import
			want := []byte(hex.EncodeToString(sum[:]))
			// Every candidate is compared, so the time doesn't tell which one matched.
			if subtle.ConstantTimeCompare(token, want) == 1 && !found {
				found, foundID, u = true, id, cand
			}
		}
		if err := rows.Err(); err != nil {
			return User{}, 0, err
		}
		if !found {
			return User{}, 0, ErrInvalidCredentials
		}
		return u, foundID, nil

	default:
		want := hashSecret(c.Password)
		var got []byte
		var id int64
		err := a.svc.pool.QueryRow(ctx, `
			SELECT u.id, u.username, u.display_name, u.role, u.created_at, u.last_login_at, u.discovery_range, u.discovery_fetch, u.playlist_blend, u.avatar_rev, ap.id, ap.secret_hash
			  FROM subsonic_app_passwords ap JOIN users u ON u.id = ap.user_id
			 WHERE u.username_key = $1 AND ap.secret_hash = $2`, userKey, want).
			Scan(&u.ID, &u.Username, &u.DisplayName, &u.Role, &u.CreatedAt, &u.LastLoginAt, &u.DiscoveryRange, &u.DiscoveryFetch, &u.PlaylistBlend, &u.AvatarRev, &id, &got)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && subtle.ConstantTimeCompare(got, want) != 1) {
			return User{}, 0, ErrInvalidCredentials
		}
		return u, id, err
	}
}

// touch writes last_used_at of an app password at most every few minutes.
func (a *AppPasswords) touch(ctx context.Context, id int64) {
	a.mu.Lock()
	if time.Since(a.touched[id]) < touchEvery {
		a.mu.Unlock()
		return
	}
	if len(a.touched) > 10000 {
		clear(a.touched)
	}
	a.touched[id] = time.Now()
	a.mu.Unlock()
	if _, err := a.svc.pool.Exec(ctx, `UPDATE subsonic_app_passwords SET last_used_at = now() WHERE id = $1`, id); err != nil {
		a.log.Warn("update app password usage", "err", err)
	}
}

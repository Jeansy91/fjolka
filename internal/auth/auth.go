// Package auth manages local user accounts and login sessions.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Role string

const (
	RoleAdmin Role = "admin"
	RoleUser  Role = "user"
)

// SessionTTL is how long a session lives without use. Active sessions are
// extended automatically.
const SessionTTL = 30 * 24 * time.Hour

var (
	ErrInvalidCredentials = errors.New("invalid username or password")
	ErrTooManyAttempts    = errors.New("too many failed logins, try again later")
	ErrUsernameTaken      = errors.New("username already taken")
	ErrInvalidUsername    = errors.New("username must be 1–64 characters: letters, digits, . _ - @")
	ErrWeakPassword       = errors.New("password must be at least 8 characters")
	ErrSetupDone          = errors.New("setup has already been completed")
	ErrLastAdmin          = errors.New("cannot remove the last admin")
	ErrNotFound           = errors.New("user not found")
	ErrNoSession          = errors.New("not logged in")
	ErrInvalidRange       = errors.New("discovery range must be 0 to 4")
	ErrInvalidBlend       = errors.New("playlist suggestions must be 0 to 3")
)

type User struct {
	ID          int64      `json:"id"`
	Username    string     `json:"username"`
	DisplayName string     `json:"displayName"`
	Role        Role       `json:"role"`
	CreatedAt   time.Time  `json:"createdAt"`
	LastLoginAt *time.Time `json:"lastLoginAt"`
	// DiscoveryRange is the person's range for radios and mixes, 0..4.
	DiscoveryRange int `json:"discoveryRange"`
	// DiscoveryFetch is the person's switch for loading new music for their
	// mixes automatically; it only takes effect without request limits.
	DiscoveryFetch bool `json:"discoveryFetch"`
	// PlaylistBlend is how many suggestions get mixed into playlists, 0 (off)
	// to 3 (many).
	PlaylistBlend int `json:"playlistBlend"`
	// AvatarRev is 0 without a profile picture, else a value that changes
	// with every upload.
	AvatarRev int64 `json:"avatarRev"`
}

func (u User) IsAdmin() bool { return u.Role == RoleAdmin }

type Service struct {
	pool *pgxpool.Pool
	// web limits the login form and password changes, sub the Subsonic API.
	// Each has its own counters, so a busy Subsonic client can't lock out the
	// web login of the same address (and the other way round).
	web, sub limits

	// Sessions are looked up on every request (streams and covers too),
	// so recent lookups are cached for a short time.
	mu    sync.Mutex
	cache map[[32]byte]cachedSession
	// security checks second factors; NewSecurity sets it before the server
	// starts. Without it nobody with two-factor sign-in gets in.
	security *Security
	// onChange functions run when accounts change (see invalidate); they are
	// set up before the server starts.
	onChange []func()
}

// limits are the three failure limits of one entry point: per client address
// and username (pair), per address across usernames (ip), and per username
// across all addresses (user).
//
// The per-username limit does not depend on the address, so an attacker who
// spoofs X-Forwarded-For (or comes from many addresses) can't get unlimited
// guesses at one account. The price: somebody who keeps failing for a name
// locks that user out of logging in for up to the window (15 minutes after the
// last counted failure). That is deliberate and fixes itself.
type limits struct {
	pair, ip, user *limiter
}

const (
	// userFailLimit is how many failed logins one username may see per window.
	userFailLimit = 50
	limitWindow   = 15 * time.Minute
)

type cachedSession struct {
	user    User
	checked time.Time
}

const cacheTTL = time.Minute

func New(pool *pgxpool.Pool) *Service {
	return &Service{
		pool:  pool,
		web:   limits{pair: newLimiter(10, limitWindow), ip: newLimiter(30, limitWindow), user: newLimiter(userFailLimit, limitWindow)},
		sub:   limits{pair: newLimiter(10, limitWindow), ip: newLimiter(30, limitWindow), user: newLimiter(userFailLimit, limitWindow)},
		cache: map[[32]byte]cachedSession{},
	}
}

var usernameRe = regexp.MustCompile(`^[\p{L}\p{N}._@-]{1,64}$`)

func normalizeUsername(name string) (string, string, error) {
	name = strings.TrimSpace(name)
	if !usernameRe.MatchString(name) {
		return "", "", ErrInvalidUsername
	}
	return name, strings.ToLower(name), nil
}

func checkPassword(pw string) error {
	if utf8.RuneCountInString(pw) < 8 || len(pw) > 1024 {
		return ErrWeakPassword
	}
	return nil
}

func cleanDisplayName(display, fallback string) string {
	display = strings.TrimSpace(display)
	if display == "" {
		return fallback
	}
	if utf8.RuneCountInString(display) > 64 {
		display = string([]rune(display)[:64])
	}
	return display
}

const userCols = `id, username, display_name, role, created_at, last_login_at, discovery_range, discovery_fetch, playlist_blend, avatar_rev`

func scanUser(row pgx.Row) (User, error) {
	var u User
	err := row.Scan(&u.ID, &u.Username, &u.DisplayName, &u.Role, &u.CreatedAt, &u.LastLoginAt, &u.DiscoveryRange, &u.DiscoveryFetch, &u.PlaylistBlend, &u.AvatarRev)
	if errors.Is(err, pgx.ErrNoRows) {
		return u, ErrNotFound
	}
	return u, err
}

// SetupRequired reports whether no account exists yet.
func (s *Service) SetupRequired(ctx context.Context) (bool, error) {
	var exists bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users)`).Scan(&exists)
	return !exists, err
}

// Setup creates the first account as admin. It fails once any account exists.
func (s *Service) Setup(ctx context.Context, username, displayName, password string) (User, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	// Serialize concurrent setup attempts.
	if _, err := tx.Exec(ctx, `LOCK TABLE users IN EXCLUSIVE MODE`); err != nil {
		return User{}, err
	}
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users)`).Scan(&exists); err != nil {
		return User{}, err
	}
	if exists {
		return User{}, ErrSetupDone
	}
	u, err := createUser(ctx, tx, username, displayName, password, RoleAdmin)
	if err != nil {
		return User{}, err
	}
	return u, tx.Commit(ctx)
}

// EnsureAdmin creates an admin account if there are no accounts yet.
// It is used for FJOLKA_ADMIN_USER / FJOLKA_ADMIN_PASSWORD.
func (s *Service) EnsureAdmin(ctx context.Context, username, password string) (bool, error) {
	_, err := s.Setup(ctx, username, "", password)
	if errors.Is(err, ErrSetupDone) {
		return false, nil
	}
	return err == nil, err
}

func (s *Service) CreateUser(ctx context.Context, username, displayName, password string, role Role) (User, error) {
	return createUser(ctx, s.pool, username, displayName, password, role)
}

type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func createUser(ctx context.Context, q querier, username, displayName, password string, role Role) (User, error) {
	name, key, err := normalizeUsername(username)
	if err != nil {
		return User{}, err
	}
	if err := checkPassword(password); err != nil {
		return User{}, err
	}
	if role != RoleAdmin && role != RoleUser {
		return User{}, fmt.Errorf("invalid role %q", role)
	}
	hash, err := HashPasswordContext(ctx, password)
	if err != nil {
		return User{}, err
	}
	u, err := scanUser(q.QueryRow(ctx, `
		INSERT INTO users (username, username_key, display_name, password_hash, role)
		VALUES ($1, $2, $3, $4, $5)
		RETURNING `+userCols, name, key, cleanDisplayName(displayName, name), hash, role))
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return User{}, ErrUsernameTaken
	}
	return u, err
}

// attemptKeys are the limiter keys of a login attempt: failures count per
// client address and username, so somebody guessing from one address can't lock
// the real user out from another, plus a looser limit per address.
func attemptKeys(prefix, clientIP, userKey string) (pair, ip string) {
	return prefix + clientIP + "\x00" + userKey, clientIP
}

// passwordKeys are the limiter keys for a signed-in person proving who they
// are. The account key doesn't depend on the address, like userKey of a login.
func passwordKeys(clientIP string, userID int64) (pair, ip, user string) {
	id := strconv.FormatInt(userID, 10)
	pair, ip = attemptKeys("pw:", clientIP, id)
	return pair, ip, "pw:" + id
}

// reserve counts an attempt before the password is checked, so parallel
// guesses can't overshoot the limit. done(true) takes the count back after a
// success, so only failures use up the budget. userKey may be empty (no
// per-username limit).
func (l limits) reserve(pairKey, ipKey, userKey string) (done func(ok bool), allowed bool) {
	if !l.pair.reserve(pairKey) {
		return nil, false
	}
	if !l.ip.reserve(ipKey) {
		l.pair.release(pairKey)
		return nil, false
	}
	if userKey != "" && !l.user.reserve(userKey) {
		l.pair.release(pairKey)
		l.ip.release(ipKey)
		return nil, false
	}
	return func(ok bool) {
		if ok {
			l.pair.reset(pairKey)
			l.ip.release(ipKey)
			if userKey != "" {
				l.user.release(userKey)
			}
		}
	}, true
}

// giveBack takes the counts of one reserve back without resetting anything:
// for an attempt that was neither a failure nor a full success.
func (l limits) giveBack(pairKey, ipKey, userKey string) {
	l.pair.release(pairKey)
	l.ip.release(ipKey)
	if userKey != "" {
		l.user.release(userKey)
	}
}

// maxUsernameLen is the longest username (in characters) that is looked at.
const maxUsernameLen = 64

// loginName returns the lowercase limiter key of a username, or false when the
// name can't be an account (too long, bad characters). Such attempts are
// rejected before any limiter entry or password hashing.
func loginName(username string) (string, bool) {
	name := strings.TrimSpace(username)
	if utf8.RuneCountInString(name) > maxUsernameLen || !usernameRe.MatchString(name) {
		return "", false
	}
	return strings.ToLower(name), true
}

// truncate shortens text for log lines.
func truncate(text string, n int) string {
	if utf8.RuneCountInString(text) <= n {
		return text
	}
	return string([]rune(text)[:n])
}

// TruncateForLog shortens a user-supplied name for log lines.
func TruncateForLog(text string) string { return truncate(text, maxUsernameLen) }

// Login checks the credentials and creates a session. The returned token
// goes into the session cookie.
func (s *Service) Login(ctx context.Context, username, password, clientIP, userAgent string) (string, User, error) {
	return s.LoginWithCode(ctx, username, password, "", clientIP, userAgent)
}

// LoginWithCode is Login with a code of the second factor (TOTP or recovery
// code), which is only looked at for accounts that have two-factor sign-in.
// The password is checked first, so a wrong password never tells whether the
// account has a second factor.
func (s *Service) LoginWithCode(ctx context.Context, username, password, code, clientIP, userAgent string) (string, User, error) {
	// Names that can't exist are rejected before the limiter and the password
	// hash are touched, with the same answer as a wrong password.
	key, valid := loginName(username)
	if !valid {
		return "", User{}, ErrInvalidCredentials
	}
	pairKey, ipKey := attemptKeys("u:", clientIP, key)
	done, allowed := s.web.reserve(pairKey, ipKey, "u:"+key)
	if !allowed {
		return "", User{}, ErrTooManyAttempts
	}
	ok := false
	defer func() { done(ok) }()
	var u User
	var hash string
	var twoFactor bool
	err := s.pool.QueryRow(ctx, `SELECT `+userCols+`, password_hash,
		EXISTS (SELECT 1 FROM user_two_factor t WHERE t.user_id = users.id AND t.enabled_at IS NOT NULL)
		FROM users WHERE username_key = $1`, key).
		Scan(&u.ID, &u.Username, &u.DisplayName, &u.Role, &u.CreatedAt, &u.LastLoginAt, &u.DiscoveryRange, &u.DiscoveryFetch, &u.PlaylistBlend, &u.AvatarRev, &hash, &twoFactor)
	if errors.Is(err, pgx.ErrNoRows) {
		// Spend the same time as a real check so usernames can't be probed by timing.
		_, _ = CheckPasswordContext(ctx, dummyHash, password)
		return "", User{}, ErrInvalidCredentials
	}
	if err != nil {
		return "", User{}, err
	}
	match, err := CheckPasswordContext(ctx, hash, password)
	if err != nil {
		return "", User{}, err
	}
	if !match {
		return "", User{}, ErrInvalidCredentials
	}
	if twoFactor {
		if s.security == nil {
			return "", User{}, errors.New("two-factor sign-in cannot be checked on this server")
		}
		if err := s.security.verifyCode(ctx, u.ID, code); err != nil {
			// Nothing was guessed: only give this attempt's own count back.
			// Resetting the counters, as a success does, would let somebody
			// who knows the password alternate between asking without a code
			// and guessing codes without limit.
			if errors.Is(err, ErrTwoFactorRequired) || errors.Is(err, ErrTooManyAttempts) {
				s.web.giveBack(pairKey, ipKey, "u:"+key)
			}
			return "", User{}, err
		}
	}
	ok = true

	token, err := createSession(ctx, s.pool, &u, userAgent)
	if err != nil {
		return "", User{}, err
	}
	return token, u, nil
}

type execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// createSession signs a person in, however they proved who they are, and
// notes the time on the account and in u.
func createSession(ctx context.Context, q execer, u *User, userAgent string) (string, error) {
	token, err := newToken()
	if err != nil {
		return "", err
	}
	th := hashToken(token)
	if len(userAgent) > 256 {
		userAgent = userAgent[:256]
	}
	if _, err := q.Exec(ctx, `
		INSERT INTO sessions (token_hash, user_id, expires_at, user_agent) VALUES ($1, $2, $3, $4)`,
		th[:], u.ID, time.Now().Add(SessionTTL), userAgent); err != nil {
		return "", err
	}
	now := time.Now()
	u.LastLoginAt = &now
	if _, err := q.Exec(ctx, `UPDATE users SET last_login_at = now() WHERE id = $1`, u.ID); err != nil {
		return "", err
	}
	return token, nil
}

// dummyHash is checked against when a username doesn't exist.
var dummyHash = func() string {
	h, err := HashPassword("not a real password")
	if err != nil {
		panic(err)
	}
	return h
}()

func newToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func hashToken(token string) [32]byte { return sha256.Sum256([]byte(token)) }

// Authenticate returns the user of a session token. refreshed is true when
// the session's lifetime was extended, so the caller can renew the cookie.
func (s *Service) Authenticate(ctx context.Context, token string) (u User, refreshed bool, err error) {
	if token == "" || len(token) > 128 {
		return User{}, false, ErrNoSession
	}
	th := hashToken(token)
	s.mu.Lock()
	c, ok := s.cache[th]
	s.mu.Unlock()
	if ok && time.Since(c.checked) < cacheTTL {
		return c.user, false, nil
	}

	var expires time.Time
	err = s.pool.QueryRow(ctx, `
		SELECT u.id, u.username, u.display_name, u.role, u.created_at, u.last_login_at, u.discovery_range, u.discovery_fetch, u.playlist_blend, u.avatar_rev, s.expires_at
		  FROM sessions s JOIN users u ON u.id = s.user_id
		 WHERE s.token_hash = $1 AND s.expires_at > now()`, th[:]).
		Scan(&u.ID, &u.Username, &u.DisplayName, &u.Role, &u.CreatedAt, &u.LastLoginAt, &u.DiscoveryRange, &u.DiscoveryFetch, &u.PlaylistBlend, &u.AvatarRev, &expires)
	if errors.Is(err, pgx.ErrNoRows) {
		s.mu.Lock()
		delete(s.cache, th)
		s.mu.Unlock()
		return User{}, false, ErrNoSession
	}
	if err != nil {
		return User{}, false, err
	}
	// Extend sessions that have used up more than a day of their lifetime.
	if time.Until(expires) < SessionTTL-24*time.Hour {
		if _, err := s.pool.Exec(ctx, `UPDATE sessions SET expires_at = $2 WHERE token_hash = $1`,
			th[:], time.Now().Add(SessionTTL)); err != nil {
			return User{}, false, err
		}
		refreshed = true
	}
	s.mu.Lock()
	if len(s.cache) > 10000 {
		clear(s.cache)
	}
	s.cache[th] = cachedSession{user: u, checked: time.Now()}
	s.mu.Unlock()
	return u, refreshed, nil
}

// SessionAlive reports whether the session of a token still exists. It asks
// the database, not the cache, and does not extend the session, so long-lived
// responses can check it without taking away the renewal of the cookie.
func (s *Service) SessionAlive(ctx context.Context, token string) (bool, error) {
	th := hashToken(token)
	var alive bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM sessions WHERE token_hash = $1 AND expires_at > now())`, th[:]).Scan(&alive)
	return alive, err
}

func (s *Service) Logout(ctx context.Context, token string) error {
	th := hashToken(token)
	s.mu.Lock()
	delete(s.cache, th)
	s.mu.Unlock()
	_, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE token_hash = $1`, th[:])
	return err
}

// invalidate drops cached sessions so changes to users apply immediately.
func (s *Service) invalidate() {
	s.mu.Lock()
	clear(s.cache)
	s.mu.Unlock()
	for _, f := range s.onChange {
		f()
	}
}

// DeleteExpiredSessions removes sessions past their expiry.
func (s *Service) DeleteExpiredSessions(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE expires_at <= now()`)
	return err
}

// UserByID returns one account, or ErrNotFound.
func (s *Service) UserByID(ctx context.Context, id int64) (User, error) {
	return scanUser(s.pool.QueryRow(ctx, `SELECT `+userCols+` FROM users WHERE id = $1`, id))
}

func (s *Service) Users(ctx context.Context) ([]User, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+userCols+` FROM users ORDER BY username_key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []User{}
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// UserUpdate holds optional changes; nil fields stay as they are.
type UserUpdate struct {
	DisplayName *string `json:"displayName"`
	Role        *Role   `json:"role"`
	Password    *string `json:"password"`
	// DiscoveryRange is 0..4.
	DiscoveryRange *int `json:"discoveryRange"`
	// DiscoveryFetch switches the automatic loading of new music for mixes.
	DiscoveryFetch *bool `json:"discoveryFetch"`
	// PlaylistBlend is 0..3.
	PlaylistBlend *int `json:"playlistBlend"`
}

// UpdateUser applies admin changes to an account. Changing the password
// signs the user out everywhere and revokes all app passwords.
func (s *Service) UpdateUser(ctx context.Context, id int64, upd UserUpdate) (User, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	u, err := scanUser(tx.QueryRow(ctx, `SELECT `+userCols+` FROM users WHERE id = $1 FOR UPDATE`, id))
	if err != nil {
		return User{}, err
	}
	if upd.DisplayName != nil {
		u.DisplayName = cleanDisplayName(*upd.DisplayName, u.Username)
	}
	if upd.DiscoveryRange != nil {
		if *upd.DiscoveryRange < 0 || *upd.DiscoveryRange > 4 {
			return User{}, ErrInvalidRange
		}
		u.DiscoveryRange = *upd.DiscoveryRange
	}
	if upd.DiscoveryFetch != nil {
		u.DiscoveryFetch = *upd.DiscoveryFetch
	}
	if upd.PlaylistBlend != nil {
		if *upd.PlaylistBlend < 0 || *upd.PlaylistBlend > 3 {
			return User{}, ErrInvalidBlend
		}
		u.PlaylistBlend = *upd.PlaylistBlend
	}
	if upd.Role != nil && *upd.Role != u.Role {
		if *upd.Role != RoleAdmin && *upd.Role != RoleUser {
			return User{}, fmt.Errorf("invalid role %q", *upd.Role)
		}
		if u.Role == RoleAdmin {
			// Lock all admins (like DeleteUser) so two concurrent demotions
			// can't remove the last two.
			if _, err := tx.Exec(ctx, `SELECT 1 FROM users WHERE role = 'admin' FOR UPDATE`); err != nil {
				return User{}, err
			}
			if err := ensureOtherAdmin(ctx, tx, u.ID); err != nil {
				return User{}, err
			}
		}
		u.Role = *upd.Role
	}
	if _, err := tx.Exec(ctx, `UPDATE users SET display_name = $2, role = $3, discovery_range = $4, discovery_fetch = $5, playlist_blend = $6 WHERE id = $1`, u.ID, u.DisplayName, u.Role, u.DiscoveryRange, u.DiscoveryFetch, u.PlaylistBlend); err != nil {
		return User{}, err
	}
	if upd.Password != nil {
		if err := setPassword(ctx, tx, u.ID, *upd.Password); err != nil {
			return User{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return User{}, err
	}
	s.invalidate()
	return u, nil
}

// ChangePassword lets users change their own password. Other sessions of
// the user are signed out; keepToken stays valid. All app passwords and the Home Assistant key are revoked. Wrong current passwords
// count against limits like those of logins: per client address and account,
// per address, and per account across all addresses.
func (s *Service) ChangePassword(ctx context.Context, id int64, current, next, keepToken, clientIP string) error {
	pairKey, ipKey, userKey := passwordKeys(clientIP, id)
	done, allowed := s.web.reserve(pairKey, ipKey, userKey)
	if !allowed {
		return ErrTooManyAttempts
	}
	ok := false
	defer func() { done(ok) }()
	var hash string
	if err := s.pool.QueryRow(ctx, `SELECT password_hash FROM users WHERE id = $1`, id).Scan(&hash); err != nil {
		return err
	}
	match, err := CheckPasswordContext(ctx, hash, current)
	if err != nil {
		return err
	}
	if !match {
		return ErrInvalidCredentials
	}
	ok = true
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	if err := setPassword(ctx, tx, id, next); err != nil {
		return err
	}
	if keepToken != "" {
		th := hashToken(keepToken)
		if _, err := tx.Exec(ctx, `INSERT INTO sessions (token_hash, user_id, expires_at)
			VALUES ($1, $2, $3)`, th[:], id, time.Now().Add(SessionTTL)); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.invalidate()
	return nil
}

func setPassword(ctx context.Context, tx pgx.Tx, id int64, password string) error {
	if err := checkPassword(password); err != nil {
		return err
	}
	hash, err := HashPasswordContext(ctx, password)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE users SET password_hash = $2 WHERE id = $1`, id, hash); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1`, id); err != nil {
		return err
	}
	// App passwords and the Home Assistant key are credentials too: a changed
	// password (for example after a leak) must not leave them working.
	if _, err := tx.Exec(ctx, `DELETE FROM subsonic_app_passwords WHERE user_id = $1`, id); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `DELETE FROM home_assistant_keys WHERE user_id = $1`, id)
	return err
}

func ensureOtherAdmin(ctx context.Context, tx pgx.Tx, id int64) error {
	var others int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM users WHERE role = 'admin' AND id <> $1`, id).Scan(&others); err != nil {
		return err
	}
	if others == 0 {
		return ErrLastAdmin
	}
	return nil
}

func (s *Service) DeleteUser(ctx context.Context, id int64) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	// Lock all admins so two concurrent deletes can't remove the last two.
	if _, err := tx.Exec(ctx, `SELECT 1 FROM users WHERE role = 'admin' FOR UPDATE`); err != nil {
		return err
	}
	u, err := scanUser(tx.QueryRow(ctx, `SELECT `+userCols+` FROM users WHERE id = $1`, id))
	if err != nil {
		return err
	}
	if u.IsAdmin() {
		if err := ensureOtherAdmin(ctx, tx, id); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM users WHERE id = $1`, id); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.invalidate()
	return nil
}

// maxLimiterKeys bounds the memory of one limiter under a flood of distinct keys.
const maxLimiterKeys = 100000

// limiter counts failed logins per key in a sliding window.
type limiter struct {
	mu      sync.Mutex
	max     int
	window  time.Duration
	maxKeys int
	fails   map[string][]time.Time
}

func newLimiter(limit int, window time.Duration) *limiter {
	return &limiter{max: limit, window: window, maxKeys: maxLimiterKeys, fails: map[string][]time.Time{}}
}

func (l *limiter) recent(key string, now time.Time) []time.Time {
	ts := l.fails[key]
	i := 0
	for i < len(ts) && now.Sub(ts[i]) > l.window {
		i++
	}
	ts = ts[i:]
	if len(ts) == 0 {
		delete(l.fails, key)
	} else {
		l.fails[key] = ts
	}
	return ts
}

// prune makes room when there are too many keys. Expired windows go first;
// if that isn't enough, the keys whose latest failure is oldest are dropped
// down to 90% of the limit. Live counters of recent failures stay, so a flood
// of new keys can't reset them wholesale. The caller holds the lock.
func (l *limiter) prune(now time.Time) {
	if len(l.fails) < l.maxKeys {
		return
	}
	for k, ts := range l.fails {
		if len(ts) == 0 || now.Sub(ts[len(ts)-1]) > l.window {
			delete(l.fails, k)
		}
	}
	target := l.maxKeys - l.maxKeys/10
	if len(l.fails) < target {
		return
	}
	type entry struct {
		key  string
		last time.Time
	}
	all := make([]entry, 0, len(l.fails))
	for k, ts := range l.fails {
		all = append(all, entry{k, ts[len(ts)-1]})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].last.Before(all[j].last) })
	for _, e := range all[:len(all)-target+1] {
		delete(l.fails, e.key)
	}
}

// reserve counts an attempt right away if the key is below the limit. It
// reports false, without counting, when the limit is reached.
func (l *limiter) reserve(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	ts := l.recent(key, now)
	if len(ts) >= l.max {
		return false
	}
	if len(ts) == 0 {
		l.prune(now)
	}
	l.fails[key] = append(ts, now)
	return true
}

// release takes back the most recent count of the key.
func (l *limiter) release(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if ts := l.fails[key]; len(ts) > 1 {
		l.fails[key] = ts[:len(ts)-1]
	} else {
		delete(l.fails, key)
	}
}

func (l *limiter) reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.fails, key)
}

func (l *limiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.recent(key, time.Now())) < l.max
}

func (l *limiter) fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	ts := l.recent(key, now)
	if len(ts) == 0 {
		l.prune(now)
	}
	l.fails[key] = append(ts, now)
}

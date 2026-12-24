// Package spotifyaccount connects a person's own Spotify account, so their
// private playlists and Liked Songs can be read through the Web API.
//
// Every person brings their own Spotify developer app (only the Client ID is
// needed: the flow is Authorization Code with PKCE) and connects their own
// account to it. Spotify's Development Mode lets the owner of an app read the
// playlists they own, which is exactly what an import needs.
//
// The flow: Connect makes the authorize address (state and PKCE verifier are
// kept in the database, bound to the person, for 15 minutes, usable once). The
// person approves in Spotify, which redirects to the redirect address (by
// default http://127.0.0.1:8888/callback, which does not load; they paste the
// address from the browser bar back into Fjolka). Complete trades the code
// for tokens and seals them with the server key. Access tokens are refreshed
// when they run out (Spotify may rotate the refresh token; the new one is
// kept) and a call that answers 401 refreshes once and tries again.
//
// The package only ever talks to the two configured hosts (accounts and API)
// and never follows redirects. Tokens are never logged.
package spotifyaccount

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/logsafe"
	"github.com/jeansy91/fjolka/internal/safehttp"
)

// Defaults for the two Spotify hosts and the redirect address.
const (
	DefaultAccountsURL = "https://accounts.spotify.com"
	DefaultAPIURL      = "https://api.spotify.com"
	// DefaultRedirectURI is the address Spotify sends the person to. Spotify
	// allows http only on a loopback IP (not "localhost"); with PKCE any port is accepted.
	DefaultRedirectURI = "http://127.0.0.1:8888/callback"
	// Scopes are what the import needs: own (and collaborative) playlists and Liked Songs.
	Scopes = "playlist-read-private playlist-read-collaborative user-library-read"
	// StateTTL is how long a started connection can be finished.
	StateTTL = 15 * time.Minute
)

// Errors with a meaning for the person.
var (
	// ErrNoApp means the person has not entered a Client ID.
	ErrNoApp = errors.New("no Spotify app (Client ID) set")
	// ErrNotConnected means the person has no (working) connection.
	ErrNotConnected = errors.New("spotify account not connected")
	// ErrDenied means the person declined in Spotify (error=access_denied).
	ErrDenied = errors.New("access was denied in Spotify")
	// ErrBadState means the state is unknown, expired, used or from someone else.
	ErrBadState = errors.New("unknown or expired connection attempt")
	// ErrBadCallback means the pasted address holds no code.
	ErrBadCallback = errors.New("the address holds no authorization code")
	// ErrCodeRejected means Spotify refused the code.
	ErrCodeRejected = errors.New("spotify did not accept the code")
	// ErrBadClientID rejects a Client ID.
	ErrBadClientID = errors.New("invalid Client ID")
	// ErrBadRedirect rejects a redirect address.
	ErrBadRedirect = errors.New("invalid redirect address: use https, or http://127.0.0.1:PORT/path")
	// ErrNotFound means the API does not show the thing (403 or 404).
	ErrNotFound = errors.New("not found or not accessible")
	// ErrRateLimited means Spotify wants us to wait longer than we do.
	ErrRateLimited = errors.New("spotify is rate limiting us")
	// ErrUnreachable means Spotify did not answer or answered nonsense.
	ErrUnreachable = errors.New("spotify is not reachable")
	// ErrNoKey means there is no secret key to seal tokens with.
	ErrNoKey = errors.New("no secret key to encrypt with")
)

// Sealer encrypts the tokens (auth.Keys).
type Sealer interface {
	ID() string
	Seal(plain []byte) ([]byte, error)
	Open(enc []byte, keyID string) ([]byte, error)
}

// Options configure a Service.
type Options struct {
	Pool *pgxpool.Pool
	Keys Sealer
	// AccountsURL and APIURL default to the real hosts (mirrors, tests).
	AccountsURL, APIURL string
	Log                 *slog.Logger
	Now                 func() time.Time
	// Sleep waits for Retry-After; tests replace it.
	Sleep func(ctx context.Context, d time.Duration) error
	// Version is shown in the User-Agent.
	Version string
}

// Service is safe for concurrent use.
type Service struct {
	pool     *pgxpool.Pool
	keys     Sealer
	accounts string
	api      string
	log      *slog.Logger
	now      func() time.Time
	sleep    func(ctx context.Context, d time.Duration) error
	version  string
	client   *http.Client

	mu    sync.Mutex
	locks map[int64]*sync.Mutex
}

// New returns the service.
func New(o Options) *Service {
	if o.Log == nil {
		o.Log = slog.Default()
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Sleep == nil {
		o.Sleep = sleepCtx
	}
	s := &Service{
		pool: o.Pool, keys: o.Keys, log: o.Log, now: o.Now, sleep: o.Sleep, version: o.Version,
		accounts: strings.TrimRight(o.AccountsURL, "/"), api: strings.TrimRight(o.APIURL, "/"),
		locks: map[int64]*sync.Mutex{},
	}
	if s.accounts == "" {
		s.accounts = DefaultAccountsURL
	}
	if s.api == "" {
		s.api = DefaultAPIURL
	}
	// The two hosts are fixed: no redirect is ever followed.
	s.client = safehttp.New(30*time.Second, func(*http.Request, []*http.Request) error {
		return errors.New("redirects are not followed")
	})
	return s
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func (s *Service) lock(userID int64) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.locks[userID]
	if m == nil {
		m = &sync.Mutex{}
		s.locks[userID] = m
	}
	return m
}

// App is the person's Spotify developer app.
type App struct {
	ClientID string `json:"clientId"`
	// RedirectURI is the override; empty means the default.
	RedirectURI string `json:"redirectUri"`
}

// Redirect is the redirect address in effect.
func (a App) Redirect() string {
	if a.RedirectURI != "" {
		return a.RedirectURI
	}
	return DefaultRedirectURI
}

var clientIDRe = regexp.MustCompile(`^[0-9A-Za-z]{8,64}$`)

// ValidRedirect checks a redirect address the way Spotify does: https, or http
// on a loopback IP with an explicit port (never "localhost").
func ValidRedirect(raw string) error {
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 512 || u.User != nil || u.Fragment != "" || u.RawQuery != "" || u.Host == "" {
		return ErrBadRedirect
	}
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		h := u.Hostname()
		if (h == "127.0.0.1" || h == "::1") && u.Port() != "" {
			return nil
		}
	}
	return ErrBadRedirect
}

// SetApp stores the person's Client ID (empty removes the app) and optional redirect address.
func (s *Service) SetApp(ctx context.Context, userID int64, a App) error {
	a.ClientID, a.RedirectURI = strings.TrimSpace(a.ClientID), strings.TrimSpace(a.RedirectURI)
	if a.ClientID == "" {
		_, err := s.pool.Exec(ctx, `DELETE FROM spotify_apps WHERE user_id = $1`, userID)
		return err
	}
	if !clientIDRe.MatchString(a.ClientID) {
		return ErrBadClientID
	}
	if err := ValidRedirect(a.RedirectURI); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO spotify_apps (user_id, client_id, redirect_uri) VALUES ($1, $2, $3)
		ON CONFLICT (user_id) DO UPDATE SET client_id = excluded.client_id, redirect_uri = excluded.redirect_uri, updated_at = now()`,
		userID, a.ClientID, a.RedirectURI)
	return err
}

// App returns the person's app; the zero App if none is set.
func (s *Service) App(ctx context.Context, userID int64) (App, error) {
	var a App
	err := s.pool.QueryRow(ctx, `SELECT client_id, redirect_uri FROM spotify_apps WHERE user_id = $1`, userID).Scan(&a.ClientID, &a.RedirectURI)
	if errors.Is(err, pgx.ErrNoRows) {
		return App{}, nil
	}
	return a, err
}

// Account is a connected Spotify account, without tokens.
type Account struct {
	SpotifyUserID string
	DisplayName   string
	ClientID      string
	ConnectedAt   time.Time
}

// Account returns the person's connection, ErrNotConnected if there is none.
func (s *Service) Account(ctx context.Context, userID int64) (Account, error) {
	var a Account
	err := s.pool.QueryRow(ctx, `SELECT spotify_user_id, display_name, client_id, connected_at FROM spotify_accounts WHERE user_id = $1`, userID).
		Scan(&a.SpotifyUserID, &a.DisplayName, &a.ClientID, &a.ConnectedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Account{}, ErrNotConnected
	}
	return a, err
}

// Disconnect forgets the tokens (Spotify has no endpoint to revoke them; the
// person can remove the app's access in their Spotify account).
func (s *Service) Disconnect(ctx context.Context, userID int64) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM spotify_accounts WHERE user_id = $1`, userID)
	return err
}

func randomString(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// Connect starts a connection and returns the address the person opens in
// Spotify and the redirect address it leads to afterwards.
func (s *Service) Connect(ctx context.Context, userID int64) (authorizeURL, redirectURI string, err error) {
	app, err := s.App(ctx, userID)
	if err != nil {
		return "", "", err
	}
	if app.ClientID == "" {
		return "", "", ErrNoApp
	}
	verifier, err := randomString(48)
	if err != nil {
		return "", "", err
	}
	state, err := randomString(24)
	if err != nil {
		return "", "", err
	}
	redirect := app.Redirect()
	now := s.now()
	// One attempt at a time per person; old ones go.
	if _, err := s.pool.Exec(ctx, `DELETE FROM spotify_auth_states WHERE user_id = $1 OR expires_at < $2`, userID, now); err != nil {
		return "", "", err
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO spotify_auth_states (state, user_id, client_id, verifier, redirect_uri, expires_at) VALUES ($1, $2, $3, $4, $5, $6)`,
		state, userID, app.ClientID, verifier, redirect, now.Add(StateTTL)); err != nil {
		return "", "", err
	}
	sum := sha256.Sum256([]byte(verifier))
	q := url.Values{
		"response_type":         {"code"},
		"client_id":             {app.ClientID},
		"redirect_uri":          {redirect},
		"scope":                 {Scopes},
		"state":                 {state},
		"code_challenge_method": {"S256"},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(sum[:])},
	}
	return s.accounts + "/authorize?" + q.Encode(), redirect, nil
}

// ParseCallback reads what Spotify sent back from the pasted address (or just
// its query part). A refusal (error=access_denied) is ErrDenied.
func ParseCallback(raw string) (code, state string, err error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 4096 {
		return "", "", ErrBadCallback
	}
	query := raw
	if i := strings.IndexByte(raw, '?'); i >= 0 {
		query = raw[i+1:]
	} else if strings.Contains(raw, "://") || !strings.Contains(raw, "=") {
		return "", "", ErrBadCallback
	}
	if i := strings.IndexByte(query, '#'); i >= 0 {
		query = query[:i]
	}
	q, perr := url.ParseQuery(query)
	if perr != nil {
		return "", "", ErrBadCallback
	}
	if e := q.Get("error"); e != "" {
		return "", q.Get("state"), fmt.Errorf("%w (%s)", ErrDenied, logsafe.Clean(e))
	}
	code, state = q.Get("code"), q.Get("state")
	if code == "" || state == "" {
		return "", "", ErrBadCallback
	}
	return code, state, nil
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int    `json:"expires_in"`
	Scope        string `json:"scope"`
}

// errRejected is a 4xx of the token endpoint (invalid_grant and friends).
var errRejected = errors.New("token request rejected")

func (s *Service) tokenCall(ctx context.Context, form url.Values) (tokenResponse, error) {
	var tr tokenResponse
	for attempt := 0; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.accounts+"/api/token", strings.NewReader(form.Encode()))
		if err != nil {
			return tr, err
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", s.userAgent())
		body, res, err := s.send(req)
		if err != nil {
			return tr, err
		}
		switch {
		case res.StatusCode == http.StatusTooManyRequests:
			if attempt >= maxRetries {
				return tr, ErrRateLimited
			}
			if err := s.waitRetry(ctx, res); err != nil {
				return tr, err
			}
			continue
		case res.StatusCode >= 200 && res.StatusCode < 300:
			if err := json.Unmarshal(body, &tr); err != nil || tr.AccessToken == "" {
				return tr, fmt.Errorf("%w: unreadable token answer", ErrUnreachable)
			}
			return tr, nil
		case res.StatusCode >= 400 && res.StatusCode < 500:
			return tr, errRejected
		}
		return tr, fmt.Errorf("%w: HTTP %d", ErrUnreachable, res.StatusCode)
	}
}

func (s *Service) userAgent() string {
	if s.version == "" {
		return "Fjolka"
	}
	return "Fjolka/" + s.version
}

// maxBody bounds an answer of Spotify.
const maxBody = 16 << 20

// answer is what is kept of a response: its body was read and closed already.
type answer struct {
	StatusCode int
	Header     http.Header
}

func (s *Service) send(req *http.Request) ([]byte, answer, error) {
	res, err := s.client.Do(req)
	if err != nil {
		if req.Context().Err() != nil {
			return nil, answer{}, req.Context().Err()
		}
		return nil, answer{}, fmt.Errorf("%w: %s", ErrUnreachable, logsafe.Err(urlErrorOnly(err)))
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, maxBody+1))
	if err != nil || len(body) > maxBody {
		return nil, answer{}, fmt.Errorf("%w: read answer", ErrUnreachable)
	}
	return body, answer{res.StatusCode, res.Header}, nil
}

func urlErrorOnly(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Err
	}
	return err
}

const (
	maxRetries = 3
	// maxWait is the longest Retry-After we wait for; longer is ErrRateLimited.
	maxWait = 60 * time.Second
)

// waitRetry sleeps for the Retry-After of a 429 answer.
func (s *Service) waitRetry(ctx context.Context, res answer) error {
	secs, err := strconv.Atoi(strings.TrimSpace(res.Header.Get("Retry-After")))
	if err != nil || secs < 0 {
		secs = 1
	}
	d := time.Duration(secs) * time.Second
	// A wait that would outlast the deadline of the request is pointless.
	if until, ok := ctx.Deadline(); d > maxWait || (ok && d > time.Until(until)) {
		return ErrRateLimited
	}
	return s.sleep(ctx, d)
}

// Complete finishes a connection with the code and state Spotify sent to the
// redirect address. The state must belong to this person and be fresh.
func (s *Service) Complete(ctx context.Context, userID int64, code, state string) (Account, error) {
	if code == "" || state == "" {
		return Account{}, ErrBadCallback
	}
	if s.keys == nil {
		return Account{}, ErrNoKey
	}
	var clientID, verifier, redirect string
	// Used once; only the owner's, unexpired state matches (a foreign state is left alone).
	err := s.pool.QueryRow(ctx, `
		DELETE FROM spotify_auth_states WHERE state = $1 AND user_id = $2 AND expires_at > $3
		RETURNING client_id, verifier, redirect_uri`, state, userID, s.now()).Scan(&clientID, &verifier, &redirect)
	if errors.Is(err, pgx.ErrNoRows) {
		return Account{}, ErrBadState
	}
	if err != nil {
		return Account{}, err
	}
	tr, err := s.tokenCall(ctx, url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirect},
		"client_id":     {clientID},
		"code_verifier": {verifier},
	})
	if errors.Is(err, errRejected) {
		return Account{}, ErrCodeRejected
	}
	if err != nil {
		return Account{}, err
	}
	if tr.RefreshToken == "" {
		return Account{}, fmt.Errorf("%w: no refresh token", ErrUnreachable)
	}
	var me struct {
		ID          string `json:"id"`
		DisplayName string `json:"display_name"`
	}
	if err := s.apiGet(ctx, tr.AccessToken, "/v1/me", nil, &me); err != nil {
		return Account{}, err
	}
	if me.ID == "" {
		return Account{}, fmt.Errorf("%w: no user id", ErrUnreachable)
	}
	if me.DisplayName == "" {
		me.DisplayName = me.ID
	}
	if err := s.store(ctx, userID, me.ID, me.DisplayName, clientID, tr); err != nil {
		return Account{}, err
	}
	return Account{SpotifyUserID: me.ID, DisplayName: me.DisplayName, ClientID: clientID, ConnectedAt: s.now()}, nil
}

// store seals and saves the tokens of a new connection.
func (s *Service) store(ctx context.Context, userID int64, spotifyID, name, clientID string, tr tokenResponse) error {
	rt, err := s.keys.Seal([]byte(tr.RefreshToken))
	if err != nil {
		return err
	}
	at, err := s.keys.Seal([]byte(tr.AccessToken))
	if err != nil {
		return err
	}
	exp := s.now().Add(time.Duration(tr.ExpiresIn) * time.Second)
	_, err = s.pool.Exec(ctx, `
		INSERT INTO spotify_accounts (user_id, spotify_user_id, display_name, client_id, refresh_token_enc, access_token_enc, key_id, expires_at, scopes, connected_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (user_id) DO UPDATE SET spotify_user_id = excluded.spotify_user_id, display_name = excluded.display_name,
		  client_id = excluded.client_id, refresh_token_enc = excluded.refresh_token_enc, access_token_enc = excluded.access_token_enc,
		  key_id = excluded.key_id, expires_at = excluded.expires_at, scopes = excluded.scopes, connected_at = excluded.connected_at`,
		userID, spotifyID, name, clientID, rt, at, s.keys.ID(), exp, tr.Scope, s.now())
	return err
}

type storedAccount struct {
	clientID string
	refresh  string
	access   string
	expires  time.Time
}

func (s *Service) load(ctx context.Context, userID int64) (storedAccount, error) {
	var a storedAccount
	var rt, at []byte
	var keyID string
	var exp *time.Time
	err := s.pool.QueryRow(ctx, `SELECT client_id, refresh_token_enc, access_token_enc, key_id, expires_at FROM spotify_accounts WHERE user_id = $1`, userID).
		Scan(&a.clientID, &rt, &at, &keyID, &exp)
	if errors.Is(err, pgx.ErrNoRows) {
		return a, ErrNotConnected
	}
	if err != nil {
		return a, err
	}
	if s.keys == nil {
		return a, ErrNoKey
	}
	b, err := s.keys.Open(rt, keyID)
	if err != nil {
		// A key we no longer have: the person has to connect again.
		s.log.Warn("cannot decrypt a Spotify token, connect again", "user", userID)
		return a, ErrNotConnected
	}
	a.refresh = string(b)
	if len(at) > 0 && exp != nil {
		if b, err := s.keys.Open(at, keyID); err == nil {
			a.access, a.expires = string(b), *exp
		}
	}
	return a, nil
}

// accessToken returns a token that is valid for at least a minute. stale, if
// not empty, is a token that just got 401: it is not returned again.
func (s *Service) accessToken(ctx context.Context, userID int64, stale string) (string, error) {
	l := s.lock(userID)
	l.Lock()
	defer l.Unlock()
	a, err := s.load(ctx, userID)
	if err != nil {
		return "", err
	}
	if a.access != "" && a.access != stale && s.now().Add(time.Minute).Before(a.expires) {
		return a.access, nil
	}
	tr, err := s.tokenCall(ctx, url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {a.refresh},
		"client_id":     {a.clientID},
	})
	if errors.Is(err, errRejected) {
		// Revoked or the app was removed: the connection is gone.
		_ = s.Disconnect(context.WithoutCancel(ctx), userID)
		return "", ErrNotConnected
	}
	if err != nil {
		return "", err
	}
	if tr.RefreshToken == "" {
		tr.RefreshToken = a.refresh // Spotify only sends a new one when it rotates
	}
	if err := s.refreshStore(ctx, userID, tr); err != nil {
		return "", err
	}
	return tr.AccessToken, nil
}

func (s *Service) refreshStore(ctx context.Context, userID int64, tr tokenResponse) error {
	rt, err := s.keys.Seal([]byte(tr.RefreshToken))
	if err != nil {
		return err
	}
	at, err := s.keys.Seal([]byte(tr.AccessToken))
	if err != nil {
		return err
	}
	// Spotify may have replaced the refresh token: it is kept even if the
	// request that asked for it has run out of time meanwhile.
	_, err = s.pool.Exec(context.WithoutCancel(ctx), `
		UPDATE spotify_accounts SET refresh_token_enc = $2, access_token_enc = $3, key_id = $4, expires_at = $5,
		       scopes = coalesce(nullif($6, ''), scopes)
		 WHERE user_id = $1`,
		userID, rt, at, s.keys.ID(), s.now().Add(time.Duration(tr.ExpiresIn)*time.Second), tr.Scope)
	return err
}

// ReencryptSecrets seals the tokens again with the current key, after
// FJOLKA_SECRET_KEY replaced the key kept in the database. Tokens sealed with
// a key this server doesn't have are left alone (the person connects again).
func (s *Service) ReencryptSecrets(ctx context.Context) error {
	if s.keys == nil {
		return nil
	}
	rows, err := s.pool.Query(ctx, `SELECT user_id, refresh_token_enc, key_id FROM spotify_accounts WHERE key_id <> $1`, s.keys.ID())
	if err != nil {
		return err
	}
	type item struct {
		user int64
		rt   []byte
		key  string
	}
	var items []item
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.user, &it.rt, &it.key); err != nil {
			rows.Close()
			return err
		}
		items = append(items, it)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, it := range items {
		rt, err := s.keys.Open(it.rt, it.key)
		if err != nil {
			s.log.Warn("cannot decrypt a stored Spotify token, connect again", "user", it.user)
			continue
		}
		newRT, err := s.keys.Seal(rt)
		if err != nil {
			return err
		}
		// The access token is short-lived: drop it, the next call refreshes.
		if _, err := s.pool.Exec(ctx, `
			UPDATE spotify_accounts SET refresh_token_enc = $2, access_token_enc = NULL, expires_at = NULL, key_id = $3
			 WHERE user_id = $1 AND key_id = $4`, it.user, newRT, s.keys.ID(), it.key); err != nil {
			return err
		}
	}
	return nil
}

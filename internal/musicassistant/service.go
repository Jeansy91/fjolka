package musicassistant

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/auth"
	"github.com/jeansy91/fjolka/internal/cast"
)

// appName names the app password Music Assistant signs in with.
const appName = "Music Assistant"

const (
	sourceDomain  = "opensubsonic"
	statusTimeout = 5 * time.Second
	// failedFor is how long a silent server isn't asked again for the device list.
	failedFor = 30 * time.Second
	flowPoll  = 500 * time.Millisecond
)

// Codes of a failed Connect.
const (
	CodeURL         = "invalid_url"
	CodeFjolkaURL   = "invalid_fjolka_url"
	CodeUnreachable = "unreachable"
	CodeToken       = "token_invalid"
	CodeRights      = "token_rights"
	CodeTooOld      = "too_old"
	CodeSource      = "source_failed"
	CodeTooMany     = "too_many_app_passwords"
)

// Error is a Connect that failed for a reason the admin can act on.
type Error struct {
	Code, Message string
	// Detail is Music Assistant's own text, if it sent one.
	Detail string
}

func (e *Error) Error() string { return e.Message }

var messages = map[string]string{
	CodeURL:         "the address must look like http://host:8095",
	CodeFjolkaURL:   "Music Assistant must be able to reach this address of Fjolka, like http://host:8090",
	CodeUnreachable: "no Music Assistant answers at this address",
	CodeToken:       "Music Assistant refused the token",
	CodeRights:      "the token must belong to a Music Assistant admin",
	CodeTooOld:      "this Music Assistant is too old",
	CodeSource:      "Music Assistant could not use Fjolka as a source",
	CodeTooMany:     auth.ErrTooManyAppPasswords.Error(),
}

func fail(code, detail string) error {
	return &Error{Code: code, Message: messages[code], Detail: short(detail)}
}

// problem turns an error of the client into one for the admin.
func problem(err error) error {
	var api *APIError
	switch {
	case errors.Is(err, ErrUnreachable):
		return fail(CodeUnreachable, "")
	case errors.Is(err, ErrToken):
		return fail(CodeToken, "")
	case errors.Is(err, ErrRights):
		return fail(CodeRights, "")
	case errors.Is(err, ErrUnknownCommand):
		return fail(CodeTooOld, "")
	case errors.As(err, &api):
		return fail(CodeSource, api.Details)
	}
	return err
}

// Sealer encrypts the token (see auth.Keys).
type Sealer interface {
	ID() string
	Seal(plain []byte) ([]byte, error)
	Open(enc []byte, keyID string) ([]byte, error)
}

// Service keeps the configuration.
type Service struct {
	pool *pgxpool.Pool
	keys Sealer
	apps *auth.AppPasswords
	log  *slog.Logger

	change sync.Mutex // one Connect or Disconnect at a time

	mu     sync.Mutex
	failed map[string]time.Time // by address
}

// New returns the service; apps may be nil for ReencryptSecrets alone.
func New(pool *pgxpool.Pool, keys Sealer, apps *auth.AppPasswords, log *slog.Logger) *Service {
	return &Service{pool: pool, keys: keys, apps: apps, log: log, failed: map[string]time.Time{}}
}

func (s *Service) failedLately(addr string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return time.Since(s.failed[addr]) < failedFor
}

func (s *Service) remember(addr string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.failed[addr] = time.Now()
	} else {
		delete(s.failed, addr)
	}
}

type row struct {
	url, fjolkaURL, instance string
	enc                      []byte
	keyID                    string
	appID                    *int64
}

func (s *Service) load(ctx context.Context) (*row, error) {
	var r row
	err := s.pool.QueryRow(ctx, `SELECT url, fjolka_url, instance_id, token_enc, key_id, app_password_id FROM music_assistant WHERE id = 1`).
		Scan(&r.url, &r.fjolkaURL, &r.instance, &r.enc, &r.keyID, &r.appID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

func (s *Service) link(r *row) (link, error) {
	token, err := s.keys.Open(r.enc, r.keyID)
	if err != nil {
		return link{}, err
	}
	return link{client: client{url: r.url, token: string(token)}, instance: r.instance, svc: s}, nil
}

// Hub returns the configured Music Assistant, nil if there is none.
func (s *Service) Hub(ctx context.Context) (cast.Hub, error) {
	r, err := s.load(ctx)
	if err != nil || r == nil {
		return nil, err
	}
	l, err := s.link(r)
	if err != nil {
		return nil, err
	}
	return l, nil
}

// Status is the configuration and whether it works right now.
type Status struct {
	Configured bool   `json:"configured"`
	URL        string `json:"url"`
	FjolkaURL  string `json:"fjolkaUrl"`
	// Status is "ok", "unreachable", "token", "source" or "" if not configured.
	Status  string   `json:"status"`
	Players []string `json:"players"`
}

type provider struct {
	Instance  string `json:"instance_id"`
	Enabled   *bool  `json:"enabled"`
	LastError any    `json:"last_error"`
	Status    string `json:"status"`
}

func sources(ctx context.Context, c client) ([]provider, error) {
	var list []provider
	err := c.call(ctx, "config/providers", map[string]any{"provider_domain": sourceDomain}, &list)
	return list, err
}

func (p provider) broken() bool {
	return (p.Enabled != nil && !*p.Enabled) || (p.LastError != nil && p.LastError != "") || p.Status == "error"
}

// Status reads the configuration and asks Music Assistant how it is.
func (s *Service) Status(ctx context.Context) (Status, error) {
	st := Status{Players: []string{}}
	r, err := s.load(ctx)
	if err != nil || r == nil {
		return st, err
	}
	st.Configured, st.URL, st.FjolkaURL = true, r.url, r.fjolkaURL
	l, err := s.link(r)
	if err != nil {
		st.Status = "token"
		return st, nil
	}
	ctx, cancel := context.WithTimeout(ctx, statusTimeout)
	defer cancel()
	check := func() string {
		list, err := l.Players(ctx, true)
		if err == nil {
			for _, p := range list {
				st.Players = append(st.Players, p.Name)
			}
			slices.SortFunc(st.Players, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
			var have []provider
			if have, err = sources(ctx, l.client); err == nil {
				i := slices.IndexFunc(have, func(p provider) bool { return p.Instance == r.instance })
				if i < 0 || have[i].broken() || r.appID == nil {
					return "source"
				}
				return "ok"
			}
		}
		if errors.Is(err, ErrToken) || errors.Is(err, ErrRights) {
			return "token"
		}
		return "unreachable"
	}
	st.Status = check()
	return st, nil
}

// checkURL normalizes an http(s) address.
func checkURL(raw string) (string, *url.URL, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || len(raw) > 500 {
		return "", nil, false
	}
	u.Scheme, u.Host = strings.ToLower(u.Scheme), strings.ToLower(u.Host)
	if (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", nil, false
	}
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
			return "", nil, false
		}
	}
	u.Path, u.RawPath = strings.TrimRight(u.Path, "/"), ""
	return u.String(), u, true
}

func onlyLocal(host string) bool {
	host = strings.TrimSuffix(host, ".")
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && (ip.Unmap().IsLoopback() || ip.IsUnspecified())
}

// sourceValues is Fjolka's address as the source wants it: without the port,
// which goes on its own.
func sourceValues(u *url.URL, apiKey string) map[string]any {
	port := u.Port()
	if port == "" {
		port = "80"
		if u.Scheme == "https" {
			port = "443"
		}
	}
	host := u.Hostname()
	if strings.Contains(host, ":") {
		host = strings.TrimSuffix(net.JoinHostPort(host, ""), ":")
	}
	n, _ := strconv.Atoi(port)
	v := map[string]any{"baseURL": u.Scheme + "://" + host, "port": n, "api_key": apiKey, "enable_legacy_auth": false}
	if u.Path != "" {
		v["path"] = u.Path
	}
	return v
}

type flowStep struct {
	Flow   string         `json:"flow_id"`
	Type   string         `json:"type"`
	Errors map[string]any `json:"errors"`
	Reason string         `json:"reason"`
	Result map[string]any `json:"result"`
}

// setSource creates Fjolka's source, or changes the existing one, and returns
// its instance ID.
func setSource(ctx context.Context, c client, existing string, values map[string]any) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*slowTimeout)
	defer cancel()
	command, args := "config/providers/setup", map[string]any{"provider_domain": sourceDomain}
	if existing != "" {
		command, args = "config/providers/reconfigure", map[string]any{"instance_id": existing}
	}
	var step flowStep
	if err := c.callWithin(ctx, slowTimeout, command, args, &step); err != nil {
		return "", err
	}
	if step.Type != "form" || step.Flow == "" {
		return "", fail(CodeSource, step.Reason)
	}
	flow := step.Flow
	abort := func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), callTimeout)
		defer cancel()
		_ = c.call(ctx, "config/flows/abort", map[string]any{"flow_id": flow}, nil)
	}
	step = flowStep{}
	if err := c.callWithin(ctx, slowTimeout, "config/flows/submit", map[string]any{"flow_id": flow, "values": values}, &step); err != nil {
		abort()
		return "", err
	}
	for step.Type == "progress" {
		select {
		case <-ctx.Done():
			abort()
			return "", fail(CodeSource, "")
		case <-time.After(flowPoll):
		}
		step = flowStep{}
		if err := c.call(ctx, "config/flows/get", map[string]any{"flow_id": flow}, &step); err != nil {
			abort()
			return "", err
		}
	}
	if step.Type == "finish" {
		if id, _ := step.Result["instance_id"].(string); id != "" {
			return id, nil
		}
		if existing != "" {
			return existing, nil
		}
		return "", fail(CodeSource, "")
	}
	abort()
	detail, _ := step.Errors["base"].(string)
	for _, v := range step.Errors {
		if detail == "" {
			detail, _ = v.(string)
		}
	}
	if detail == "" {
		detail = step.Reason
	}
	return "", fail(CodeSource, detail)
}

// Input is what an admin enters. An empty token keeps the stored one, as long
// as the address stays.
type Input struct {
	URL, Token, FjolkaURL string
}

// Connect sets Fjolka up as a source of the Music Assistant at in.URL, with a
// new app password of userID, and stores that. moved is called once it is
// stored if the address changed. Problems are *Error.
func (s *Service) Connect(ctx context.Context, userID int64, in Input, moved func()) error {
	s.change.Lock()
	defer s.change.Unlock()
	addr, _, ok := checkURL(in.URL)
	if !ok {
		return fail(CodeURL, "")
	}
	fjolka, fu, ok := checkURL(in.FjolkaURL)
	if !ok || onlyLocal(fu.Hostname()) {
		return fail(CodeFjolkaURL, "")
	}
	old, err := s.load(ctx)
	if err != nil {
		return err
	}
	token := strings.TrimSpace(in.Token)
	if token == "" {
		if old == nil || old.url != addr {
			return fail(CodeToken, "")
		}
		l, err := s.link(old)
		if err != nil {
			return fail(CodeToken, "")
		}
		token = l.token
	}
	if strings.ContainsFunc(token, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return fail(CodeToken, "")
	}
	c := client{url: addr, token: token}
	if err := c.call(ctx, "players/all", nil, nil); err != nil {
		return problem(err)
	}
	have, err := sources(ctx, c)
	if err != nil {
		return problem(err)
	}
	existing := ""
	if old != nil && slices.ContainsFunc(have, func(p provider) bool { return p.Instance == old.instance }) {
		existing = old.instance
	}

	app, secret, err := s.apps.Create(ctx, userID, appName)
	if errors.Is(err, auth.ErrTooManyAppPasswords) {
		return fail(CodeTooMany, "")
	}
	if err != nil {
		return err
	}
	// Once Music Assistant works on it, a client that gives up must not leave
	// it half done.
	ctx = context.WithoutCancel(ctx)
	instance, err := setSource(ctx, c, existing, sourceValues(fu, secret))
	if err == nil {
		var enc []byte
		if enc, err = s.keys.Seal([]byte(token)); err == nil {
			_, err = s.pool.Exec(ctx, `
				INSERT INTO music_assistant (id, url, token_enc, key_id, fjolka_url, instance_id, app_password_id)
				VALUES (1, $1, $2, $3, $4, $5, $6)
				ON CONFLICT (id) DO UPDATE SET url = excluded.url, token_enc = excluded.token_enc, key_id = excluded.key_id,
					fjolka_url = excluded.fjolka_url, instance_id = excluded.instance_id,
					app_password_id = excluded.app_password_id, updated_at = now()`,
				addr, enc, s.keys.ID(), fjolka, instance, app.ID)
		}
	}
	if err != nil {
		s.revoke(ctx, app.ID)
		return problem(err)
	}
	s.remember(addr, nil)
	if old != nil {
		if old.appID != nil {
			s.revoke(ctx, *old.appID)
		}
		if old.url != addr && moved != nil {
			moved()
		}
	}
	return nil
}

// revoke deletes an app password, whoever owns it.
func (s *Service) revoke(ctx context.Context, id int64) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	var owner int64
	err := s.pool.QueryRow(ctx, `SELECT user_id FROM subsonic_app_passwords WHERE id = $1`, id).Scan(&owner)
	if errors.Is(err, pgx.ErrNoRows) {
		return
	}
	if err == nil {
		err = s.apps.Revoke(ctx, owner, id)
	}
	if err != nil && !errors.Is(err, auth.ErrNotFound) {
		s.log.Warn("revoke the app password of Music Assistant", "err", err)
	}
}

// Disconnect forgets Music Assistant. gone is called once nothing new can use
// it; then Fjolka's source is removed there, as far as that works.
func (s *Service) Disconnect(ctx context.Context, gone func()) error {
	s.change.Lock()
	defer s.change.Unlock()
	old, err := s.load(ctx)
	if err != nil || old == nil {
		return err
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM music_assistant`); err != nil {
		return err
	}
	ctx = context.WithoutCancel(ctx)
	if gone != nil {
		gone()
	}
	if l, err := s.link(old); err == nil {
		if err := l.call(ctx, "config/providers/remove", map[string]any{"instance_id": old.instance}, nil); err != nil {
			s.log.Warn("remove Fjolka's source from Music Assistant", "err", err)
		}
	}
	if old.appID != nil {
		s.revoke(ctx, *old.appID)
	}
	return nil
}

// ReencryptSecrets encrypts the token again with the current key, after
// FJOLKA_SECRET_KEY replaced the key kept in the database.
func (s *Service) ReencryptSecrets(ctx context.Context) error {
	r, err := s.load(ctx)
	if err != nil || r == nil || r.keyID == s.keys.ID() {
		return err
	}
	token, err := s.keys.Open(r.enc, r.keyID)
	if err != nil {
		s.log.Warn("cannot decrypt the Music Assistant token, enter it again in the settings", "err", err)
		return nil
	}
	enc, err := s.keys.Seal(token)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `UPDATE music_assistant SET token_enc = $1, key_id = $2 WHERE id = 1 AND key_id = $3`, enc, s.keys.ID(), r.keyID)
	return err
}

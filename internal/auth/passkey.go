package auth

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// MaxPasskeys is how many passkeys one person can have.
const MaxPasskeys = 20

var (
	ErrPasskeysUnavailable = errors.New("passkeys need the server to be opened over https with a host name (or on localhost)")
	ErrPasskeyInvalid      = errors.New("the passkey was not accepted")
	ErrPasskeyNotFound     = errors.New("passkey not found")
	ErrPasskeyExists       = errors.New("this passkey is already registered")
	ErrTooManyPasskeys     = errors.New("too many passkeys, remove one first")
	ErrInvalidPasskeyName  = errors.New("name must be 1–64 characters")
)

// Passkey is a registered passkey as its owner sees it.
type Passkey struct {
	ID         int64      `json:"id"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"createdAt"`
	LastUsedAt *time.Time `json:"lastUsedAt"`
	RPID       string     `json:"rpId"`
	// Origin is the address the passkey was made at and only works at.
	Origin string `json:"origin"`
	// Here is true when the passkey works at the address of the request.
	Here bool `json:"here"`
}

const keyListColumns = `id, name, created_at, last_used_at, rp_id, origin`

// scanPasskey reads keyListColumns; origins are those of the request.
func scanPasskey(row pgx.Row, origins []string) (Passkey, error) {
	var p Passkey
	err := row.Scan(&p.ID, &p.Name, &p.CreatedAt, &p.LastUsedAt, &p.RPID, &p.Origin)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, ErrPasskeyNotFound
	}
	p.Here = slices.Contains(origins, p.Origin)
	return p, err
}

// HasPasskeys reports whether anybody can sign in with a passkey at this host.
func (s *Service) HasPasskeys(ctx context.Context, host string) (bool, error) {
	var ok bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM user_passkeys WHERE origin = ANY($1))`, originsForHost(host)).Scan(&ok)
	return ok, err
}

// Passkeys returns a person's passkeys, oldest first. host is the Host of the request.
func (s *Security) Passkeys(ctx context.Context, userID int64, host string) ([]Passkey, error) {
	rows, err := s.svc.pool.Query(ctx, `SELECT `+keyListColumns+` FROM user_passkeys WHERE user_id = $1 ORDER BY created_at, id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Passkey{}
	for rows.Next() {
		p, err := scanPasskey(rows, originsForHost(host))
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func passkeyName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n < 1 || n > 64 || strings.ContainsRune(name, 0) {
		return "", ErrInvalidPasskeyName
	}
	return name, nil
}

// RenamePasskey renames one of the person's own passkeys.
func (s *Security) RenamePasskey(ctx context.Context, userID, id int64, name, host string) (Passkey, error) {
	name, err := passkeyName(name)
	if err != nil {
		return Passkey{}, err
	}
	return scanPasskey(s.svc.pool.QueryRow(ctx, `UPDATE user_passkeys SET name = $3 WHERE id = $1 AND user_id = $2 RETURNING `+keyListColumns,
		id, userID, name), originsForHost(host))
}

// DeletePasskey removes one of the person's own passkeys.
func (s *Security) DeletePasskey(ctx context.Context, userID, id int64) error {
	tag, err := s.svc.pool.Exec(ctx, `DELETE FROM user_passkeys WHERE id = $1 AND user_id = $2`, id, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrPasskeyNotFound
	}
	return nil
}

// relyingParty configures the WebAuthn checks for one address. A passkey
// replaces the password and the code, so the authenticator must have verified
// the person (PIN, fingerprint, ...), at registration and at every login.
func relyingParty(rp RelyingParty) (*webauthn.WebAuthn, error) {
	timeout := webauthn.TimeoutConfig{Enforce: true, Timeout: ceremonyTTL, TimeoutUVD: ceremonyTTL}
	return webauthn.New(&webauthn.Config{
		RPID:                  rp.ID,
		RPDisplayName:         totpIssuer,
		RPOrigins:             []string{rp.Origin},
		AttestationPreference: protocol.PreferNoAttestation,
		AuthenticatorSelection: protocol.AuthenticatorSelection{
			ResidentKey:        protocol.ResidentKeyRequirementRequired,
			RequireResidentKey: protocol.ResidentKeyRequired(),
			UserVerification:   protocol.VerificationRequired,
		},
		Timeouts: webauthn.TimeoutsConfig{Login: timeout, Registration: timeout},
	})
}

// passkeyUser is an account as the WebAuthn library wants to see it.
type passkeyUser struct {
	user        User
	handle      []byte
	credentials []webauthn.Credential
}

func (u passkeyUser) WebAuthnID() []byte                         { return u.handle }
func (u passkeyUser) WebAuthnName() string                       { return u.user.Username }
func (u passkeyUser) WebAuthnDisplayName() string                { return u.user.DisplayName }
func (u passkeyUser) WebAuthnCredentials() []webauthn.Credential { return u.credentials }

// registrant loads a person with their handle (made now if they have none)
// and their credentials for this address.
func (s *Security) registrant(ctx context.Context, userID int64, rpID string) (passkeyUser, int, error) {
	var pu passkeyUser
	var err error
	if pu.user, err = s.svc.UserByID(ctx, userID); err != nil {
		return pu, 0, err
	}
	fresh := make([]byte, 32)
	if _, err := rand.Read(fresh); err != nil {
		return pu, 0, err
	}
	// COALESCE keeps an existing handle, also against a parallel registration.
	if err := s.svc.pool.QueryRow(ctx, `UPDATE users SET passkey_handle = COALESCE(passkey_handle, $2) WHERE id = $1 RETURNING passkey_handle`,
		userID, fresh).Scan(&pu.handle); err != nil {
		return pu, 0, err
	}
	rows, err := s.svc.pool.Query(ctx, `SELECT rp_id, credential FROM user_passkeys WHERE user_id = $1`, userID)
	if err != nil {
		return pu, 0, err
	}
	defer rows.Close()
	total := 0
	for rows.Next() {
		var id string
		var raw []byte
		if err := rows.Scan(&id, &raw); err != nil {
			return pu, 0, err
		}
		total++
		if id != rpID {
			continue
		}
		var c webauthn.Credential
		if err := json.Unmarshal(raw, &c); err != nil {
			return pu, 0, err
		}
		pu.credentials = append(pu.credentials, c)
	}
	return pu, total, rows.Err()
}

// BeginPasskeyRegistration starts adding a passkey. It needs the password,
// and the code with two-factor sign-in: a stolen session alone must not be
// able to add a permanent way in.
func (s *Security) BeginPasskeyRegistration(ctx context.Context, userID int64, token, password, code, clientIP string, rp RelyingParty) (string, *protocol.CredentialCreation, error) {
	err := s.reauthenticate(ctx, userID, password, clientIP, func() error {
		on, err := s.twoFactorEnabled(ctx, userID)
		if err != nil || !on {
			return err
		}
		return s.verifyCode(ctx, userID, code)
	})
	if err != nil {
		return "", nil, err
	}
	user, total, err := s.registrant(ctx, userID, rp.ID)
	if err != nil {
		return "", nil, err
	}
	if total >= MaxPasskeys {
		return "", nil, ErrTooManyPasskeys
	}
	web, err := relyingParty(rp)
	if err != nil {
		return "", nil, ErrPasskeysUnavailable
	}
	exclude := make([]protocol.CredentialDescriptor, len(user.credentials))
	for i := range user.credentials {
		exclude[i] = user.credentials[i].Descriptor()
	}
	options, session, err := web.BeginRegistration(user, webauthn.WithExclusions(exclude))
	if err != nil {
		return "", nil, err
	}
	id, err := newToken()
	if err != nil {
		return "", nil, err
	}
	s.ceremonies.add(id, ceremony{kind: registerCeremony, session: *session, rp: rp, userID: userID, token: hashToken(token), addr: clientIP}, s.now())
	return id, options, nil
}

// FinishPasskeyRegistration checks the browser's answer and stores the passkey.
func (s *Security) FinishPasskeyRegistration(ctx context.Context, userID int64, token, ceremonyID, name string, response []byte, rp RelyingParty) (Passkey, error) {
	// Before the ceremony is used up, so a bad name can simply be corrected.
	name, err := passkeyName(name)
	if err != nil {
		return Passkey{}, err
	}
	c, ok := s.ceremonies.take(ceremonyID, registerCeremony, s.now())
	th := hashToken(token)
	if !ok || c.userID != userID || c.token != th || c.rp != rp {
		return Passkey{}, ErrPasskeyInvalid
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes(response)
	if err != nil {
		return Passkey{}, ErrPasskeyInvalid
	}
	user, _, err := s.registrant(ctx, userID, rp.ID)
	if err != nil {
		return Passkey{}, err
	}
	web, err := relyingParty(rp)
	if err != nil {
		return Passkey{}, ErrPasskeysUnavailable
	}
	credential, err := web.CreateCredential(user, c.session, parsed)
	if err != nil {
		s.log.Info("passkey registration refused", "user_id", userID, "err", err)
		return Passkey{}, ErrPasskeyInvalid
	}
	raw, err := json.Marshal(credential)
	if err != nil {
		return Passkey{}, err
	}
	tx, err := s.svc.pool.Begin(ctx)
	if err != nil {
		return Passkey{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	// Locking the user serializes parallel registrations, so the limit holds,
	// and a reset of the login protection, which ends the session.
	var total int
	var alive bool
	if _, err := tx.Exec(ctx, `SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, userID); err != nil {
		return Passkey{}, err
	}
	if err := tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM user_passkeys WHERE user_id = $1),
		EXISTS (SELECT 1 FROM sessions WHERE token_hash = $2 AND user_id = $1)`, userID, th[:]).Scan(&total, &alive); err != nil {
		return Passkey{}, err
	}
	if !alive {
		return Passkey{}, ErrPasskeyInvalid
	}
	if total >= MaxPasskeys {
		return Passkey{}, ErrTooManyPasskeys
	}
	p, err := scanPasskey(tx.QueryRow(ctx, `INSERT INTO user_passkeys (user_id, credential_id, rp_id, origin, name, credential)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING `+keyListColumns, userID, credential.ID, rp.ID, rp.Origin, name, raw), []string{rp.Origin})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return Passkey{}, ErrPasskeyExists
	}
	if err != nil {
		return Passkey{}, err
	}
	return p, tx.Commit(ctx)
}

// BeginPasskeyLogin starts a login without a user name: the authenticator
// offers the passkeys it has for this address.
func (s *Security) BeginPasskeyLogin(clientIP string, rp RelyingParty) (string, *protocol.CredentialAssertion, error) {
	web, err := relyingParty(rp)
	if err != nil {
		return "", nil, ErrPasskeysUnavailable
	}
	options, session, err := web.BeginDiscoverableLogin()
	if err != nil {
		return "", nil, err
	}
	id, err := newToken()
	if err != nil {
		return "", nil, err
	}
	s.ceremonies.add(id, ceremony{kind: loginCeremony, session: *session, rp: rp, addr: clientIP}, s.now())
	return id, options, nil
}

// FinishPasskeyLogin checks the browser's answer and creates a session.
// Every refusal is ErrPasskeyInvalid and counts against the address.
func (s *Security) FinishPasskeyLogin(ctx context.Context, ceremonyID string, response []byte, clientIP, userAgent string, rp RelyingParty) (string, User, error) {
	if !s.svc.web.ip.reserve(clientIP) {
		return "", User{}, ErrTooManyAttempts
	}
	token, u, err := s.passkeyLogin(ctx, ceremonyID, response, userAgent, rp)
	if !errors.Is(err, ErrPasskeyInvalid) {
		s.svc.web.ip.release(clientIP)
	}
	return token, u, err
}

func (s *Security) passkeyLogin(ctx context.Context, ceremonyID string, response []byte, userAgent string, rp RelyingParty) (string, User, error) {
	c, ok := s.ceremonies.take(ceremonyID, loginCeremony, s.now())
	if !ok || c.rp != rp {
		return "", User{}, ErrPasskeyInvalid
	}
	parsed, err := protocol.ParseCredentialRequestResponseBytes(response)
	if err != nil {
		return "", User{}, ErrPasskeyInvalid
	}
	web, err := relyingParty(rp)
	if err != nil {
		return "", User{}, ErrPasskeysUnavailable
	}
	tx, err := s.svc.pool.Begin(ctx)
	if err != nil {
		return "", User{}, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit

	// The user row is locked before the passkey row, the order of reset,
	// registration and account deletion, so they can't deadlock.
	var userID int64
	err = tx.QueryRow(ctx, `SELECT u.id FROM users u JOIN user_passkeys p ON p.user_id = u.id
		WHERE p.credential_id = $1 AND p.origin = $2 FOR NO KEY UPDATE OF u`, parsed.RawID, rp.Origin).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", User{}, ErrPasskeyInvalid
	}
	if err != nil {
		return "", User{}, err
	}
	// The passkey is read again under the lock: it may be gone meanwhile. It
	// stays locked until the new counter is stored, so two answers of a cloned authenticator can't both pass the counter check. The origin in
	// the condition ties the passkey to the address it was made at.
	var passkeyID int64
	var pu passkeyUser
	var raw []byte
	err = tx.QueryRow(ctx, `SELECT id, credential FROM user_passkeys WHERE credential_id = $1 AND origin = $2 AND user_id = $3 FOR UPDATE`,
		parsed.RawID, rp.Origin, userID).Scan(&passkeyID, &raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", User{}, ErrPasskeyInvalid
	}
	if err != nil {
		return "", User{}, err
	}
	var stored webauthn.Credential
	if err := json.Unmarshal(raw, &stored); err != nil {
		return "", User{}, err
	}
	pu.credentials = []webauthn.Credential{stored}
	if pu.user, err = scanUser(tx.QueryRow(ctx, `SELECT `+userCols+` FROM users WHERE id = $1`, userID)); err != nil {
		return "", User{}, err
	}
	if err := tx.QueryRow(ctx, `SELECT passkey_handle FROM users WHERE id = $1`, userID).Scan(&pu.handle); err != nil {
		return "", User{}, err
	}
	// The library compares the handle the authenticator sent with this one.
	_, credential, err := web.ValidatePasskeyLogin(func(_, _ []byte) (webauthn.User, error) { return pu, nil }, c.session, parsed)
	if err != nil {
		s.log.Info("passkey login refused", "user_id", userID, "err", err)
		return "", User{}, ErrPasskeyInvalid
	}
	if credential.Authenticator.CloneWarning {
		s.log.Warn("passkey login refused: the signature counter went backwards, the passkey may have been copied",
			"username", pu.user.Username, "passkey_id", passkeyID)
		return "", User{}, ErrPasskeyInvalid
	}
	updated, err := json.Marshal(credential)
	if err != nil {
		return "", User{}, err
	}
	if _, err := tx.Exec(ctx, `UPDATE user_passkeys SET credential = $2, last_used_at = now() WHERE id = $1`, passkeyID, updated); err != nil {
		return "", User{}, err
	}
	token, err := createSession(ctx, tx, &pu.user, userAgent)
	if err != nil {
		return "", User{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return "", User{}, err
	}
	return token, pu.user, nil
}

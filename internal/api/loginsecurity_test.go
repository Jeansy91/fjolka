package api

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha1" //nolint:gosec // TOTP
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

const testHost = "music.example.com"

// reply is a response with its JSON body.
type reply struct {
	status int
	body   map[string]any
	raw    []byte
	header http.Header
}

func (r reply) code() string { s, _ := r.body["code"].(string); return s }

// browser sends a request as a browser on https://host would.
func browser(t *testing.T, c *http.Client, method, url, host string, body any) reply {
	t.Helper()
	var in io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		in = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, url, in)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	if host != "" {
		req.Host = host
		req.Header.Set("Origin", "https://"+host)
	}
	// The client would look up cookies by the Host header; the session belongs
	// to the test server, whatever name it is addressed by.
	for _, cookie := range c.Jar.Cookies(req.URL) {
		req.AddCookie(cookie)
	}
	res, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	c.Jar.SetCookies(req.URL, res.Cookies())
	out := reply{status: res.StatusCode, header: res.Header}
	out.raw, err = io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal(out.raw, &out.body)
	return out
}

func expect(t *testing.T, what string, r reply, status int, code string) {
	t.Helper()
	if r.status != status || r.code() != code {
		t.Errorf("%s: %d %s, want %d %q", what, r.status, r.raw, status, code)
	}
}

type world struct {
	url       string
	pool      *pgxpool.Pool
	boss      *http.Client
	anna      *http.Client
	annaID    int64
	bossID    int64
	annaLogin map[string]string
}

func newWorld(t *testing.T) world {
	t.Helper()
	srv, pool := setup(t)
	loginAdmin(t, srv)
	w := world{url: srv.URL, pool: pool, boss: client, anna: newClient(t),
		annaLogin: map[string]string{"username": "anna", "password": "anna-password"}}
	w.annaID = int64(browser(t, w.boss, "POST", w.url+"/api/users", "", w.annaLogin).body["id"].(float64))
	w.bossID = int64(browser(t, w.boss, "GET", w.url+"/api/me", "", nil).body["id"].(float64))
	expect(t, "login", browser(t, w.anna, "POST", w.url+"/api/auth/login", "", w.annaLogin), 200, "")
	return w
}

// totp is the code of an authenticator app, offset steps from now.
func totp(t *testing.T, secret string, offset int64) string {
	t.Helper()
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if err != nil {
		t.Fatal(err)
	}
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(time.Now().Unix()/30+offset)) //nolint:gosec // positive
	mac := hmac.New(sha1.New, key)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	o := sum[19] & 15
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(sum[o:o+4])&0x7fffffff)%1000000)
}

// forgetStep lets the current code be used again.
func (w world) forgetStep(t *testing.T) {
	t.Helper()
	if _, err := w.pool.Exec(context.Background(), `UPDATE user_two_factor SET last_step = 0`); err != nil {
		t.Fatal(err)
	}
}

// enableTwoFactor switches it on for anna.
func (w world) enableTwoFactor(t *testing.T) (secret string, recovery []string) {
	t.Helper()
	r := browser(t, w.anna, "POST", w.url+"/api/me/two-factor/setup", "", map[string]string{"password": "anna-password"})
	expect(t, "setup", r, 200, "")
	secret, _ = r.body["secret"].(string)
	r = browser(t, w.anna, "POST", w.url+"/api/me/two-factor/enable", "", map[string]string{"code": totp(t, secret, 0)})
	expect(t, "enable", r, 200, "")
	list, _ := r.body["recoveryCodes"].([]any)
	for _, c := range list {
		recovery = append(recovery, c.(string))
	}
	w.forgetStep(t)
	return secret, recovery
}

func TestTwoFactorEndpoints(t *testing.T) {
	w := newWorld(t)
	base := w.url + "/api/me/two-factor/"
	post := func(path string, body map[string]string) reply {
		t.Helper()
		return browser(t, w.anna, "POST", base+path, "", body)
	}
	pw := "anna-password"

	st := browser(t, w.anna, "GET", w.url+"/api/me/login-security", "", nil)
	if want := `{"maxPasskeys":20,"passkeys":[],"twoFactor":{"enabled":false,"enabledAt":null,"recoveryCodesLeft":0}}`; string(st.raw) != want || st.header.Get("Cache-Control") != "no-store" {
		t.Errorf("login security = %s", st.raw)
	}
	expect(t, "enable without setup", post("enable", map[string]string{"code": "123456"}), 409, "two_factor_not_set_up")
	expect(t, "setup, wrong password", post("setup", map[string]string{"password": "nope-nope"}), 403, "wrong_password")
	expect(t, "disable while off", post("disable", map[string]string{"password": pw, "code": "123456"}), 409, "two_factor_disabled")

	first := post("setup", map[string]string{"password": pw})
	second := post("setup", map[string]string{"password": pw})
	secret, _ := second.body["secret"].(string)
	if len(secret) != 32 || secret == first.body["secret"] || second.header.Get("Cache-Control") != "no-store" ||
		second.body["uri"] != "otpauth://totp/Fjolka:anna?secret="+secret+"&issuer=Fjolka" {
		t.Fatalf("setup = %s", second.raw)
	}
	// Not confirmed yet: the login is as before.
	expect(t, "login during setup", browser(t, newClient(t), "POST", w.url+"/api/auth/login", "", w.annaLogin), 200, "")
	old := totp(t, first.body["secret"].(string), 0)
	if old != totp(t, secret, 0) && old != totp(t, secret, 1) && old != totp(t, secret, -1) {
		expect(t, "code of the replaced secret", post("enable", map[string]string{"code": old}), 403, "two_factor_invalid")
	}
	code := totp(t, secret, 0)
	r := post("enable", map[string]string{"code": code[:3] + " " + code[3:]})
	recovery, _ := r.body["recoveryCodes"].([]any)
	if r.status != 200 || len(recovery) != 10 {
		t.Fatalf("enable: %d %s", r.status, r.raw)
	}
	expect(t, "setup when on", post("setup", map[string]string{"password": pw}), 409, "two_factor_enabled")
	expect(t, "enable when on", post("enable", map[string]string{"code": code}), 409, "two_factor_enabled")

	// Login.
	login := func(password, code string) reply {
		return browser(t, newClient(t), "POST", w.url+"/api/auth/login", "", map[string]string{"username": "anna", "password": password, "code": code})
	}
	expect(t, "login without code", login(pw, ""), 401, "two_factor_required")
	expect(t, "login with the code used to enable", login(pw, code), 401, "two_factor_invalid")
	if r := login("nope-nope", ""); r.status != 401 || string(r.raw) != "{\"error\":\"invalid username or password\"}\n" {
		t.Errorf("wrong password: %s", r.raw)
	}
	w.forgetStep(t)
	c := newClient(t)
	expect(t, "login with code", browser(t, c, "POST", w.url+"/api/auth/login", "", map[string]string{"username": "anna", "password": pw, "code": totp(t, secret, 0)}), 200, "")
	expect(t, "session", browser(t, c, "GET", w.url+"/api/me", "", nil), 200, "")
	expect(t, "login with a recovery code", login(pw, recovery[0].(string)), 200, "")

	st = browser(t, w.anna, "GET", w.url+"/api/me/login-security", "", nil)
	tf := st.body["twoFactor"].(map[string]any)
	if tf["enabled"] != true || tf["enabledAt"] == nil || tf["recoveryCodesLeft"] != float64(9) {
		t.Errorf("login security = %s", st.raw)
	}

	// New recovery codes replace all old ones.
	expect(t, "codes, wrong password", post("recovery-codes", map[string]string{"password": "nope-nope", "code": recovery[1].(string)}), 403, "wrong_password")
	expect(t, "codes, no code", post("recovery-codes", map[string]string{"password": pw}), 403, "two_factor_required")
	expect(t, "codes, wrong code", post("recovery-codes", map[string]string{"password": pw, "code": "aaaa-aaaa-aaaa"}), 403, "two_factor_invalid")
	r = post("recovery-codes", map[string]string{"password": pw, "code": recovery[1].(string)})
	fresh, _ := r.body["recoveryCodes"].([]any)
	if r.status != 200 || len(fresh) != 10 {
		t.Fatalf("new codes: %d %s", r.status, r.raw)
	}
	expect(t, "old recovery code", login(pw, recovery[2].(string)), 401, "two_factor_invalid")

	// Disable with a recovery code.
	expect(t, "disable, no code", post("disable", map[string]string{"password": pw}), 403, "two_factor_required")
	expect(t, "disable", post("disable", map[string]string{"password": pw, "code": fresh[0].(string)}), 204, "")
	expect(t, "login after disable", login(pw, ""), 200, "")
	var left int
	if err := w.pool.QueryRow(context.Background(), `SELECT (SELECT count(*) FROM user_two_factor) + (SELECT count(*) FROM user_recovery_codes)`).Scan(&left); err != nil || left != 0 {
		t.Errorf("rows left: %d %v", left, err)
	}
}

// beginPasskey starts a registration for a signed-in client.
func (w world) beginPasskey(t *testing.T, c *http.Client, host string, body map[string]string) (string, publicKeyOptions, reply) {
	t.Helper()
	r := browser(t, c, "POST", w.url+"/api/me/passkeys/begin", host, body)
	var out struct {
		Ceremony string           `json:"ceremony"`
		Options  publicKeyOptions `json:"options"`
	}
	_ = json.Unmarshal(r.raw, &out)
	return out.Ceremony, out.Options, r
}

func (w world) addPasskey(t *testing.T, a *authenticator) reply {
	t.Helper()
	id, o, r := w.beginPasskey(t, w.anna, testHost, map[string]string{"password": "anna-password"})
	expect(t, "begin registration", r, 200, "")
	a.origin = "https://" + testHost
	return browser(t, w.anna, "POST", w.url+"/api/me/passkeys/finish", testHost,
		map[string]any{"ceremony": id, "name": "  Laptop ", "credential": a.create(t, o)})
}

func (w world) beginLogin(t *testing.T, host string) (string, publicKeyOptions) {
	t.Helper()
	r := browser(t, newClient(t), "POST", w.url+"/api/auth/passkey/begin", host, map[string]string{})
	var out struct {
		Ceremony string           `json:"ceremony"`
		Options  publicKeyOptions `json:"options"`
	}
	if err := json.Unmarshal(r.raw, &out); err != nil || r.status != 200 {
		t.Fatalf("begin login: %d %s", r.status, r.raw)
	}
	return out.Ceremony, out.Options
}

func (w world) finishLogin(t *testing.T, c *http.Client, host, ceremony string, credential map[string]any) reply {
	t.Helper()
	return browser(t, c, "POST", w.url+"/api/auth/passkey/finish", host, map[string]any{"ceremony": ceremony, "credential": credential})
}

// passkeyLogin runs a whole login with a.
func (w world) passkeyLogin(t *testing.T, a *authenticator) reply {
	t.Helper()
	id, o := w.beginLogin(t, testHost)
	return w.finishLogin(t, newClient(t), testHost, id, a.get(t, o))
}

func TestPasskeys(t *testing.T) {
	w := newWorld(t)
	a := newAuthenticator(t)

	status := func(host string) any {
		return browser(t, newClient(t), "GET", w.url+"/api/auth/status", host, nil).body["passkeys"]
	}
	if status(testHost) != false {
		t.Error("passkeys offered before any was registered")
	}

	id, o, r := w.beginPasskey(t, w.anna, testHost, map[string]string{"password": "anna-password"})
	if r.status != 200 || o.PublicKey.RP.ID != testHost || o.PublicKey.Attestation != "none" ||
		o.PublicKey.AuthenticatorSelection.ResidentKey != "required" || o.PublicKey.AuthenticatorSelection.UserVerification != "required" {
		t.Fatalf("begin: %d %s", r.status, r.raw)
	}
	if h, err := w.pool.Exec(context.Background(), `SELECT 1 FROM users WHERE id = $1 AND length(passkey_handle) = 32`, w.annaID); err != nil || h.RowsAffected() != 1 {
		t.Errorf("handle: %v %v", h, err)
	}
	a.origin = "https://" + testHost
	cred := a.create(t, o)
	finish := func(name string) reply {
		return browser(t, w.anna, "POST", w.url+"/api/me/passkeys/finish", testHost, map[string]any{"ceremony": id, "name": name, "credential": cred})
	}
	// A bad name leaves the ceremony usable; finishing uses it up.
	expect(t, "empty name", finish("  "), 400, "invalid_name")
	expect(t, "long name", finish(strings.Repeat("x", 65)), 400, "invalid_name")
	r = finish("  Laptop ")
	if r.status != 200 || r.body["name"] != "Laptop" || r.body["rpId"] != testHost || r.body["origin"] != "https://"+testHost || r.body["here"] != true || r.body["lastUsedAt"] != nil {
		t.Fatalf("finish: %d %s", r.status, r.raw)
	}
	passkey := fmt.Sprintf("%s/api/me/passkeys/%.0f", w.url, r.body["id"])
	expect(t, "reused registration ceremony", finish("again"), 403, "passkey_invalid")

	if status(testHost) != true || status("MUSIC.example.com:443") != true || status("other.example.com") != false || status("") != false {
		t.Error("status does not follow the host name")
	}
	st := browser(t, w.anna, "GET", w.url+"/api/me/login-security", "other.example.com", nil)
	if item := st.body["passkeys"].([]any)[0].(map[string]any); item["here"] != false {
		t.Errorf("here at another host: %s", st.raw)
	}

	// The existing credential is excluded from the next registration.
	_, o, _ = w.beginPasskey(t, w.anna, testHost, map[string]string{"password": "anna-password"})
	if len(o.PublicKey.ExcludeCredentials) != 1 || o.PublicKey.ExcludeCredentials[0].ID != b64(a.id) {
		t.Errorf("exclude = %+v", o.PublicKey.ExcludeCredentials)
	}

	// Login without a user name.
	lid, lo := w.beginLogin(t, testHost)
	if lo.PublicKey.RPID != testHost || lo.PublicKey.UserVerification != "required" {
		t.Errorf("login options = %+v", lo)
	}
	c := newClient(t)
	answer := a.get(t, lo)
	r = w.finishLogin(t, c, testHost, lid, answer)
	if r.status != 200 || r.body["username"] != "anna" {
		t.Fatalf("passkey login: %d %s", r.status, r.raw)
	}
	expect(t, "session", browser(t, c, "GET", w.url+"/api/me", testHost, nil), 200, "")
	expect(t, "reused login ceremony", w.finishLogin(t, newClient(t), testHost, lid, answer), 401, "passkey_invalid")
	st = browser(t, w.anna, "GET", w.url+"/api/me/login-security", testHost, nil)
	if item := st.body["passkeys"].([]any)[0].(map[string]any); item["lastUsedAt"] == nil {
		t.Errorf("last used: %s", st.raw)
	}
	// A passkey replaces password and code.
	w.enableTwoFactor(t)
	expect(t, "passkey login with 2FA on", w.passkeyLogin(t, a), 200, "")

	// Rename and delete, own ones only.
	expect(t, "rename of another's", browser(t, w.boss, "PATCH", passkey, testHost, map[string]string{"name": "mine"}), 404, "")
	expect(t, "delete of another's", browser(t, w.boss, "DELETE", passkey, testHost, nil), 404, "")
	expect(t, "empty rename", browser(t, w.anna, "PATCH", passkey, testHost, map[string]string{"name": ""}), 400, "invalid_name")
	if r := browser(t, w.anna, "PATCH", passkey, testHost, map[string]string{"name": "Phone"}); r.status != 200 || r.body["name"] != "Phone" {
		t.Errorf("rename: %d %s", r.status, r.raw)
	}
	expect(t, "delete", browser(t, w.anna, "DELETE", passkey, testHost, nil), 204, "")
	expect(t, "delete again", browser(t, w.anna, "DELETE", passkey, testHost, nil), 404, "")
	expect(t, "login with a removed passkey", w.passkeyLogin(t, a), 401, "passkey_invalid")
}

func TestPasskeyRefusals(t *testing.T) {
	w := newWorld(t)
	base := w.url + "/api/me/passkeys/"

	expect(t, "wrong password", browser(t, w.anna, "POST", base+"begin", testHost, map[string]string{"password": "nope-nope"}), 403, "wrong_password")
	// No Origin, plain http, and IP addresses.
	expect(t, "no origin", browser(t, w.anna, "POST", base+"begin", "", map[string]string{"password": "anna-password"}), 400, "passkeys_unavailable")
	expect(t, "ip address", browser(t, w.anna, "POST", base+"begin", "192.168.1.5", map[string]string{"password": "anna-password"}), 400, "passkeys_unavailable")
	expect(t, "ip login", browser(t, newClient(t), "POST", w.url+"/api/auth/passkey/begin", "192.168.1.5", map[string]string{}), 400, "passkeys_unavailable")

	register := func(change func(*authenticator), who *http.Client) reply {
		t.Helper()
		a := newAuthenticator(t)
		a.origin = "https://" + testHost
		id, o, r := w.beginPasskey(t, w.anna, testHost, map[string]string{"password": "anna-password"})
		expect(t, "begin", r, 200, "")
		cred := a.create(t, o)
		if change != nil {
			change(a)
			cred = a.create(t, o)
		}
		return browser(t, who, "POST", base+"finish", testHost, map[string]any{"ceremony": id, "name": "x", "credential": cred})
	}
	expect(t, "registration without user verification", register(func(a *authenticator) { a.flags = flagUP }, w.anna), 403, "passkey_invalid")
	expect(t, "registration from another origin", register(func(a *authenticator) { a.origin = "https://evil.example.com" }, w.anna), 403, "passkey_invalid")
	expect(t, "ceremony of another user", register(nil, w.boss), 403, "passkey_invalid")
	// The same person in another session is not enough either.
	other := newClient(t)
	expect(t, "second session", browser(t, other, "POST", w.url+"/api/auth/login", "", w.annaLogin), 200, "")
	expect(t, "ceremony of another session", register(nil, other), 403, "passkey_invalid")

	a := newAuthenticator(t)
	a.counter = 5
	expect(t, "register", w.addPasskey(t, a), 200, "")

	login := func(what string, change func(*authenticator)) {
		t.Helper()
		copied := *a
		change(&copied)
		expect(t, what, w.passkeyLogin(t, &copied), 401, "passkey_invalid")
	}
	login("without user verification", func(a *authenticator) { a.flags = flagUP })
	login("other origin", func(a *authenticator) { a.origin = "https://evil.example.com" })
	login("other rp id", func(a *authenticator) { a.rpID = "example.com" })
	login("other user handle", func(a *authenticator) { a.handle = []byte("somebody else") })
	login("other key", func(b *authenticator) { b.key = newAuthenticator(t).key })
	expect(t, "login", w.passkeyLogin(t, a), 200, "")
	// A copy whose counter lags behind the stored one.
	login("cloned authenticator", func(a *authenticator) { a.counter -= 2 })

	// A forged Host and Origin don't make the credential usable elsewhere,
	// even when the authenticator would sign for that name.
	forged := *a
	forged.origin, forged.rpID = "https://other.example.com", "other.example.com"
	id, o := w.beginLogin(t, "other.example.com")
	expect(t, "registered for another host", w.finishLogin(t, newClient(t), "other.example.com", id, forged.get(t, o)), 401, "passkey_invalid")
	// A ceremony begun at one address is not finished at another.
	id, o = w.beginLogin(t, testHost)
	expect(t, "ceremony of another address", w.finishLogin(t, newClient(t), "other.example.com", id, a.get(t, o)), 401, "passkey_invalid")

	// 20 per person.
	if _, err := w.pool.Exec(context.Background(), `INSERT INTO user_passkeys (user_id, credential_id, rp_id, origin, name, credential)
		SELECT $1, int4send(g), 'elsewhere.example', 'https://elsewhere.example', 'x', '{}' FROM generate_series(1, 19) g`, w.annaID); err != nil {
		t.Fatal(err)
	}
	_, _, r := w.beginPasskey(t, w.anna, testHost, map[string]string{"password": "anna-password"})
	expect(t, "21st passkey", r, 409, "too_many_passkeys")
}

// With two-factor sign-in, adding a passkey needs the code too.
func TestPasskeyNeedsCode(t *testing.T) {
	w := newWorld(t)
	secret, _ := w.enableTwoFactor(t)
	_, _, r := w.beginPasskey(t, w.anna, testHost, map[string]string{"password": "anna-password"})
	expect(t, "no code", r, 403, "two_factor_required")
	_, _, r = w.beginPasskey(t, w.anna, testHost, map[string]string{"password": "anna-password", "code": "aaaa-bbbb-cccc"})
	expect(t, "wrong code", r, 403, "two_factor_invalid")
	_, _, r = w.beginPasskey(t, w.anna, testHost, map[string]string{"password": "anna-password", "code": totp(t, secret, 0)})
	expect(t, "with code", r, 200, "")
}

// Failed passkey logins count against the address.
func TestPasskeyLoginLimit(t *testing.T) {
	w := newWorld(t)
	var last reply
	for range 31 {
		last = w.finishLogin(t, newClient(t), testHost, "nothing", nil)
	}
	if last.status != http.StatusTooManyRequests {
		t.Errorf("after 31 failures: %d %s", last.status, last.raw)
	}
}

func TestResetLoginSecurity(t *testing.T) {
	w := newWorld(t)
	a := newAuthenticator(t)
	expect(t, "register", w.addPasskey(t, a), 200, "")
	w.enableTwoFactor(t)

	list := browser(t, w.boss, "GET", w.url+"/api/users", "", nil)
	for _, item := range list.body["items"].([]any) {
		u := item.(map[string]any)
		want := u["username"] == "anna"
		n := float64(0)
		if want {
			n = 1
		}
		if u["twoFactor"] != want || u["passkeys"] != n {
			t.Errorf("list item = %v", u)
		}
	}
	// Only in the admin list.
	if me := browser(t, w.anna, "GET", w.url+"/api/me", "", nil); me.body["twoFactor"] != nil || me.body["passkeys"] != nil {
		t.Errorf("me = %s", me.raw)
	}

	reset := func(c *http.Client, id int64) reply {
		return browser(t, c, "POST", fmt.Sprintf("%s/api/users/%d/reset-login-security", w.url, id), "", nil)
	}
	expect(t, "as a user", reset(w.anna, w.bossID), 403, "")
	expect(t, "own account", reset(w.boss, w.bossID), 409, "own_account")
	expect(t, "unknown", reset(w.boss, 999999), 404, "")
	expect(t, "session before", browser(t, w.anna, "GET", w.url+"/api/me", "", nil), 200, "")
	expect(t, "reset", reset(w.boss, w.annaID), 204, "")
	expect(t, "session after", browser(t, w.anna, "GET", w.url+"/api/me", "", nil), 401, "")
	expect(t, "passkey after", w.passkeyLogin(t, a), 401, "passkey_invalid")
	expect(t, "password login", browser(t, w.anna, "POST", w.url+"/api/auth/login", "", w.annaLogin), 200, "")

	// Deleting an account takes everything with it.
	expect(t, "register", w.addPasskey(t, newAuthenticator(t)), 200, "")
	w.enableTwoFactor(t)
	expect(t, "delete", browser(t, w.boss, "DELETE", fmt.Sprintf("%s/api/users/%d", w.url, w.annaID), "", nil), 204, "")
	var left int
	if err := w.pool.QueryRow(context.Background(), `SELECT (SELECT count(*) FROM user_two_factor) +
		(SELECT count(*) FROM user_recovery_codes) + (SELECT count(*) FROM user_passkeys)`).Scan(&left); err != nil || left != 0 {
		t.Errorf("rows left: %d %v", left, err)
	}
}

// Another service on another port of the same host gets an answer for the same
// rp ID and can set Origin and Host itself. It must not get in with it.
func TestPasskeyBoundToPort(t *testing.T) {
	w := newWorld(t)
	a := newAuthenticator(t)
	expect(t, "register", w.addPasskey(t, a), 200, "")
	other := testHost + ":8443"

	relay := *a
	relay.origin = "https://" + other
	id, o := w.beginLogin(t, other)
	expect(t, "other port", w.finishLogin(t, newClient(t), other, id, relay.get(t, o)), 401, "passkey_invalid")

	for host, want := range map[string]bool{testHost: true, testHost + ":443": true, other: false, testHost + ":80": false} {
		if got := browser(t, newClient(t), "GET", w.url+"/api/auth/status", host, nil).body["passkeys"]; got != want {
			t.Errorf("status at %s: %v", host, got)
		}
		st := browser(t, w.anna, "GET", w.url+"/api/me/login-security", host, nil)
		if item := st.body["passkeys"].([]any)[0].(map[string]any); item["here"] != want {
			t.Errorf("here at %s: %s", host, st.raw)
		}
	}
	expect(t, "own address", w.passkeyLogin(t, a), 200, "")
}

// A login and a reset of the same account at the same moment: no deadlock, and
// no session survives the reset.
func TestPasskeyLoginDuringReset(t *testing.T) {
	w := newWorld(t)
	ctx := context.Background()
	a := newAuthenticator(t)
	expect(t, "register", w.addPasskey(t, a), 200, "")
	if _, err := w.pool.Exec(ctx, `CREATE TABLE saved_passkeys AS SELECT * FROM user_passkeys`); err != nil {
		t.Fatal(err)
	}
	reset := fmt.Sprintf("%s/api/users/%d/reset-login-security", w.url, w.annaID)
	// Refused logins count against the address (30), so not too many rounds.
	for round := range 6 {
		type attempt struct {
			client   *http.Client
			ceremony string
			answer   map[string]any
		}
		attempts := make([]attempt, 4)
		for i := range attempts {
			id, o := w.beginLogin(t, testHost)
			attempts[i] = attempt{newClient(t), id, a.get(t, o)}
		}
		var wg sync.WaitGroup
		replies := make([]reply, len(attempts))
		for i, at := range attempts {
			wg.Add(1)
			go func() {
				defer wg.Done()
				replies[i] = w.finishLogin(t, at.client, testHost, at.ceremony, at.answer)
			}()
		}
		var resetReply reply
		wg.Add(1)
		go func() {
			defer wg.Done()
			resetReply = browser(t, w.boss, "POST", reset, "", nil)
		}()
		wg.Wait()
		expect(t, "reset", resetReply, 204, "")
		for _, r := range replies {
			if r.status != 200 && (r.status != 401 || r.code() != "passkey_invalid") {
				t.Errorf("round %d: %d %s", round, r.status, r.raw)
			}
		}
		var sessions int
		if err := w.pool.QueryRow(ctx, `SELECT count(*) FROM sessions WHERE user_id = $1`, w.annaID).Scan(&sessions); err != nil || sessions != 0 {
			t.Fatalf("round %d: %d sessions survived the reset (%v)", round, sessions, err)
		}
		if _, err := w.pool.Exec(ctx, `INSERT INTO user_passkeys SELECT * FROM saved_passkeys`); err != nil {
			t.Fatal(err)
		}
	}
}

// The own password only changes with the current one, also for admins.
func TestOwnPasswordNotThroughUserAdmin(t *testing.T) {
	w := newWorld(t)
	patch := func(id int64, body map[string]string) reply {
		t.Helper()
		return browser(t, w.boss, "PATCH", fmt.Sprintf("%s/api/users/%d", w.url, id), "", body)
	}
	expect(t, "own password", patch(w.bossID, map[string]string{"password": "brand new password"}), 409, "own_account")
	expect(t, "own password, old one still works", browser(t, newClient(t), "POST", w.url+"/api/auth/login", "", map[string]string{"username": "jens", "password": "correct horse"}), 200, "")
	expect(t, "own display name", patch(w.bossID, map[string]string{"displayName": "Boss"}), 200, "")
	expect(t, "another's password", patch(w.annaID, map[string]string{"password": "brand new password"}), 200, "")
}

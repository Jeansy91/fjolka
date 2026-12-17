package auth_test

import (
	"context"
	"crypto/md5" //nolint:gosec // Subsonic tokens are md5(secret + salt)
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/auth"
	"github.com/jeansy91/fjolka/internal/testdb"
)

var testKey = base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))

func discard() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func token(secret, salt string) string {
	sum := md5.Sum([]byte(secret + salt)) //nolint:gosec // see import
	return hex.EncodeToString(sum[:])
}

type fixture struct {
	pool *pgxpool.Pool
	svc  *auth.Service
	apps *auth.AppPasswords
	anna auth.User
}

func setup(t *testing.T) fixture {
	t.Helper()
	pool := testdb.New(t)
	svc := auth.New(pool)
	keys, err := auth.NewKeys(testKey)
	if err != nil {
		t.Fatal(err)
	}
	anna, err := svc.CreateUser(context.Background(), "anna", "", "anna-password", auth.RoleUser)
	if err != nil {
		t.Fatal(err)
	}
	return fixture{pool: pool, svc: svc, apps: auth.NewAppPasswords(svc, keys, discard()), anna: anna}
}

func TestAppPasswordLifecycle(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	p, secret, err := f.apps.Create(ctx, f.anna.ID, "  Symfonium on Pixel ")
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "Symfonium on Pixel" {
		t.Errorf("name = %q", p.Name)
	}
	if len(secret) != 20 || strings.ContainsAny(secret, "01oOlIL") || strings.ToLower(secret) != secret {
		t.Errorf("secret %q is not 20 unambiguous lowercase characters", secret)
	}
	_, other, _ := f.apps.Create(ctx, f.anna.ID, "DSub")
	if other == secret {
		t.Error("two secrets are equal")
	}

	list, err := f.apps.List(ctx, f.anna.ID)
	if err != nil || len(list) != 2 || list[0].Name != "DSub" {
		t.Fatalf("list = %+v, %v", list, err)
	}
	// The secret is not stored readably.
	var enc []byte
	if err := f.pool.QueryRow(ctx, `SELECT secret_enc FROM subsonic_app_passwords WHERE id = $1`, p.ID).Scan(&enc); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(enc), secret) {
		t.Error("secret stored in plain text")
	}

	if _, _, err := f.apps.Create(ctx, f.anna.ID, "   "); !errors.Is(err, auth.ErrInvalidAppName) {
		t.Errorf("empty name: %v", err)
	}
	if _, _, err := f.apps.Create(ctx, f.anna.ID, strings.Repeat("x", 65)); !errors.Is(err, auth.ErrInvalidAppName) {
		t.Errorf("long name: %v", err)
	}
	for i := 2; i < auth.MaxAppPasswords; i++ {
		if _, _, err := f.apps.Create(ctx, f.anna.ID, "app"); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := f.apps.Create(ctx, f.anna.ID, "one too many"); !errors.Is(err, auth.ErrTooManyAppPasswords) {
		t.Errorf("limit: %v", err)
	}

	// Only the owner can revoke.
	ben, _ := f.svc.CreateUser(ctx, "ben", "", "ben-password1", auth.RoleUser)
	if err := f.apps.Revoke(ctx, ben.ID, p.ID); !errors.Is(err, auth.ErrNotFound) {
		t.Errorf("revoke by someone else: %v", err)
	}
	if got, _ := f.apps.List(ctx, ben.ID); len(got) != 0 {
		t.Errorf("ben sees %d app passwords", len(got))
	}
	if err := f.apps.Revoke(ctx, f.anna.ID, p.ID); err != nil {
		t.Fatal(err)
	}
}

func TestAppPasswordAuthentication(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	_, secret, _ := f.apps.Create(ctx, f.anna.ID, "Symfonium")
	ben, _ := f.svc.CreateUser(ctx, "ben", "", "ben-password1", auth.RoleUser)
	_, benSecret, _ := f.apps.Create(ctx, ben.ID, "Ben's app")

	// Plain secret, case-insensitive username.
	u, err := f.apps.Authenticate(ctx, auth.Credentials{Username: "ANNA", Password: secret}, "1.1.1.1")
	if err != nil || u.ID != f.anna.ID {
		t.Fatalf("plain: %+v %v", u, err)
	}
	// Token with a salt.
	u, err = f.apps.Authenticate(ctx, auth.Credentials{Username: "anna", Token: token(secret, "c19b2d"), Salt: "c19b2d"}, "1.1.1.1")
	if err != nil || u.ID != f.anna.ID {
		t.Fatalf("token: %+v %v", u, err)
	}
	// Upper-case hex tokens are fine too.
	if _, err = f.apps.Authenticate(ctx, auth.Credentials{Username: "anna", Token: strings.ToUpper(token(secret, "s2")), Salt: "s2"}, "1.1.1.1"); err != nil {
		t.Errorf("upper-case token: %v", err)
	}
	// API key, no username.
	u, err = f.apps.Authenticate(ctx, auth.Credentials{APIKey: secret}, "1.1.1.1")
	if err != nil || u.ID != f.anna.ID {
		t.Fatalf("api key: %+v %v", u, err)
	}

	// The account password is never accepted.
	for name, c := range map[string]auth.Credentials{
		"account password":   {Username: "anna", Password: "anna-password"},
		"account token":      {Username: "anna", Token: token("anna-password", "x"), Salt: "x"},
		"other user secret":  {Username: "anna", Password: benSecret},
		"token, wrong salt":  {Username: "anna", Token: token(secret, "a"), Salt: "b"},
		"other user's token": {Username: "anna", Token: token(benSecret, "a"), Salt: "a"},
		"unknown user":       {Username: "nobody", Password: secret},
	} {
		if _, err := f.apps.Authenticate(ctx, c, "2.2.2.2"); !errors.Is(err, auth.ErrInvalidCredentials) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := f.apps.Authenticate(ctx, auth.Credentials{APIKey: "nope"}, "2.2.2.2"); !errors.Is(err, auth.ErrInvalidAPIKey) {
		t.Errorf("wrong api key: %v", err)
	}
	// The key is matched by hash: the account password is no API key either.
	if _, err := f.apps.Authenticate(ctx, auth.Credentials{APIKey: "anna-password"}, "2.2.2.2"); !errors.Is(err, auth.ErrInvalidAPIKey) {
		t.Errorf("password as api key: %v", err)
	}
}

func TestAppPasswordRateLimit(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	_, secret, _ := f.apps.Create(ctx, f.anna.ID, "Symfonium")
	for i := 0; i < 10; i++ {
		if _, err := f.apps.Authenticate(ctx, auth.Credentials{Username: "anna", Password: "wrong"}, "3.3.3.3"); !errors.Is(err, auth.ErrInvalidCredentials) {
			t.Fatalf("attempt %d: %v", i, err)
		}
	}
	// Locked, even with the right secret, from that address for that user.
	if _, err := f.apps.Authenticate(ctx, auth.Credentials{Username: "anna", Password: secret}, "3.3.3.3"); !errors.Is(err, auth.ErrTooManyAttempts) {
		t.Errorf("same address: %v", err)
	}
	// Another address can't be locked out by it.
	if _, err := f.apps.Authenticate(ctx, auth.Credentials{Username: "anna", Password: secret}, "4.4.4.4"); err != nil {
		t.Errorf("same user, other address: %v", err)
	}
	// Others are not affected, and wrong API keys count per address.
	if _, err := f.apps.Authenticate(ctx, auth.Credentials{APIKey: secret}, "5.5.5.5"); err != nil {
		t.Errorf("api key from another address: %v", err)
	}
	for i := 0; i < 10; i++ {
		_, _ = f.apps.Authenticate(ctx, auth.Credentials{APIKey: "wrong"}, "6.6.6.6")
	}
	// (a login that is already cached needs no check and isn't limited; a new one is)
	_, fresh, _ := f.apps.Create(ctx, f.anna.ID, "Another")
	if _, err := f.apps.Authenticate(ctx, auth.Credentials{APIKey: fresh}, "6.6.6.6"); !errors.Is(err, auth.ErrTooManyAttempts) {
		t.Errorf("api key flood: %v", err)
	}
}

func TestAppPasswordRevokeAndDeleteInvalidateCache(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	p, secret, _ := f.apps.Create(ctx, f.anna.ID, "Symfonium")
	creds := []auth.Credentials{
		{Username: "anna", Password: secret},
		{Username: "anna", Token: token(secret, "xyz"), Salt: "xyz"},
		{APIKey: secret},
	}
	check := func(want error) {
		t.Helper()
		for i, c := range creds {
			_, err := f.apps.Authenticate(ctx, c, "7.7.7.7")
			if want == nil && err != nil || want != nil && err == nil {
				t.Errorf("credentials %d: err = %v, want %v", i, err, want)
			}
		}
	}
	check(nil)
	check(nil) // from the cache
	if err := f.apps.Revoke(ctx, f.anna.ID, p.ID); err != nil {
		t.Fatal(err)
	}
	check(errors.New("revoked"))

	// Deleting the account also drops cached logins at once.
	_, secret, _ = f.apps.Create(ctx, f.anna.ID, "Again")
	creds = []auth.Credentials{{Username: "anna", Password: secret}, {APIKey: secret}}
	check(nil)
	if _, err := f.svc.CreateUser(ctx, "root", "", "root-password", auth.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.DeleteUser(ctx, f.anna.ID); err != nil {
		t.Fatal(err)
	}
	check(errors.New("deleted"))
	var n int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM subsonic_app_passwords`).Scan(&n); err != nil || n != 0 {
		t.Errorf("app passwords left after deleting the user: %d %v", n, err)
	}
}

func TestAppPasswordLastUsed(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	p, secret, _ := f.apps.Create(ctx, f.anna.ID, "Symfonium")
	used := func() *time.Time {
		var at *time.Time
		if err := f.pool.QueryRow(ctx, `SELECT last_used_at FROM subsonic_app_passwords WHERE id = $1`, p.ID).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	if used() != nil {
		t.Fatal("used before first login")
	}
	if _, err := f.apps.Authenticate(ctx, auth.Credentials{Username: "anna", Password: secret}, "8.8.8.8"); err != nil {
		t.Fatal(err)
	}
	first := used()
	if first == nil {
		t.Fatal("last_used_at not set")
	}
	// Further requests within the interval don't write.
	if _, err := f.pool.Exec(ctx, `UPDATE subsonic_app_passwords SET last_used_at = '2000-01-01'`); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if _, err := f.apps.Authenticate(ctx, auth.Credentials{Username: "anna", Password: secret}, "8.8.8.8"); err != nil {
			t.Fatal(err)
		}
	}
	if at := used(); at == nil || at.Year() != 2000 {
		t.Errorf("last_used_at was written again: %v", at)
	}
}

func TestKeys(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	svc := auth.New(pool)
	anna, _ := svc.CreateUser(ctx, "anna", "", "anna-password", auth.RoleUser)

	// No env key: one is generated and kept.
	keys, err := auth.LoadKeys(ctx, pool, "", discard())
	if err != nil {
		t.Fatal(err)
	}
	again, err := auth.LoadKeys(ctx, pool, "", discard())
	if err != nil || again.ID() != keys.ID() || !strings.HasPrefix(keys.ID(), "db:") {
		t.Fatalf("second load: %v %v / %v", again, err, keys.ID())
	}
	apps := auth.NewAppPasswords(svc, keys, discard())
	_, secret, err := apps.Create(ctx, anna.ID, "Symfonium")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := apps.Authenticate(ctx, auth.Credentials{Username: "anna", Token: token(secret, "s1"), Salt: "s1"}, "9.9.9.9"); err != nil {
		t.Fatalf("token with db key: %v", err)
	}

	// Switch to FJOLKA_SECRET_KEY: rows are re-encrypted, the db key goes away.
	if _, err := auth.LoadKeys(ctx, pool, "too short", discard()); err == nil {
		t.Error("bad env key accepted")
	}
	envKeys, err := auth.LoadKeys(ctx, pool, testKey, discard())
	if err != nil || !strings.HasPrefix(envKeys.ID(), "env:") {
		t.Fatal(err, envKeys)
	}
	svc2 := auth.New(pool)
	apps2 := auth.NewAppPasswords(svc2, envKeys, discard())
	if err := apps2.Reencrypt(ctx); err != nil {
		t.Fatal(err)
	}
	var keyID string
	if err := pool.QueryRow(ctx, `SELECT key_id FROM subsonic_app_passwords`).Scan(&keyID); err != nil || keyID != envKeys.ID() {
		t.Fatalf("key_id = %q, %v", keyID, err)
	}
	// Reencrypt alone keeps the db key: other consumers may still need it.
	var left int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM settings WHERE key = 'secret_key'`).Scan(&left); err != nil || left != 1 {
		t.Errorf("db key removed too early: %d %v", left, err)
	}
	// A download client secret still sealed with the db key blocks removal.
	if _, err := pool.Exec(ctx, `INSERT INTO download_clients (kind, name, url, secret_enc, key_id) VALUES ('sabnzbd', 'x', 'http://x', '\x00', $1)`, keys.ID()); err != nil {
		t.Fatal(err)
	}
	if err := envKeys.RemoveDBKeyIfUnused(ctx, pool, discard()); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM settings WHERE key = 'secret_key'`).Scan(&left); err != nil || left != 1 {
		t.Errorf("db key removed while a download client uses it: %d %v", left, err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM download_clients`); err != nil {
		t.Fatal(err)
	}
	if err := envKeys.RemoveDBKeyIfUnused(ctx, pool, discard()); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM settings WHERE key = 'secret_key'`).Scan(&left); err != nil || left != 0 {
		t.Errorf("db key still stored: %d %v", left, err)
	}
	if _, err := apps2.Authenticate(ctx, auth.Credentials{Username: "anna", Token: token(secret, "s2"), Salt: "s2"}, "9.9.9.9"); err != nil {
		t.Fatalf("token after switching keys: %v", err)
	}

	// Another env key later: old rows can't be decrypted, but plain and API key logins still work.
	other, _ := auth.NewKeys(base64.StdEncoding.EncodeToString([]byte("ffffffffffffffffffffffffffffffff")))
	apps3 := auth.NewAppPasswords(auth.New(pool), other, discard())
	if err := apps3.Reencrypt(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := apps3.Authenticate(ctx, auth.Credentials{Username: "anna", Token: token(secret, "s3"), Salt: "s3"}, "9.9.9.9"); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Errorf("token with unknown key: %v", err)
	}
	if _, err := apps3.Authenticate(ctx, auth.Credentials{APIKey: secret}, "9.9.9.9"); err != nil {
		t.Errorf("api key with unknown key: %v", err)
	}
}

func TestSealOpen(t *testing.T) {
	k, err := auth.NewKeys(testKey)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := k.Seal([]byte("secret"))
	b, _ := k.Seal([]byte("secret"))
	if string(a) == string(b) {
		t.Error("nonce reused")
	}
	if plain, err := k.Open(a, k.ID()); err != nil || string(plain) != "secret" {
		t.Errorf("open: %q %v", plain, err)
	}
	if _, err := k.Open(a, "env:00000000"); !errors.Is(err, auth.ErrUnknownKey) {
		t.Errorf("unknown key id: %v", err)
	}
	a[len(a)-1] ^= 1
	if _, err := k.Open(a, k.ID()); err == nil {
		t.Error("tampered value accepted")
	}
	for _, bad := range []string{"", "abc", base64.StdEncoding.EncodeToString([]byte("short"))} {
		if _, err := auth.ParseSecretKey(bad); err == nil {
			t.Errorf("ParseSecretKey(%q) accepted", bad)
		}
	}
}

func TestLoginRateLimitPerAddressAndUser(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	login := func(ip, pw string) error {
		_, _, err := f.svc.Login(ctx, "anna", pw, ip, "test")
		return err
	}
	for i := 0; i < 10; i++ {
		if err := login("7.7.7.7", "wrong"); !errors.Is(err, auth.ErrInvalidCredentials) {
			t.Fatalf("attempt %d: %v", i, err)
		}
	}
	// The limit triggers for this address and user, even for the right password.
	if err := login("7.7.7.7", "anna-password"); !errors.Is(err, auth.ErrTooManyAttempts) {
		t.Errorf("same address and user: %v", err)
	}
	// Somebody else, from another address, can still log in as anna.
	if err := login("8.8.8.8", "anna-password"); err != nil {
		t.Errorf("other address: %v", err)
	}
	// And the flooding address can still try other accounts.
	if _, _, err := f.svc.Login(ctx, "ben", "wrong", "7.7.7.7", "test"); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Errorf("other user from the same address: %v", err)
	}
}

func TestLoginRateLimitPerAddress(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	// Guessing across many usernames is limited per address (30).
	var last error
	for i := 0; i < 31; i++ {
		_, _, last = f.svc.Login(ctx, "user"+strconv.Itoa(i), "wrong", "9.9.9.9", "test")
	}
	if !errors.Is(last, auth.ErrTooManyAttempts) {
		t.Errorf("address flood: %v", last)
	}
}

func TestLoginReservesBeforeHashing(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	// 40 parallel wrong guesses: no more than 10 may get as far as the check.
	var wg sync.WaitGroup
	var mu sync.Mutex
	invalid, limited := 0, 0
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, err := f.svc.Login(ctx, "anna", "wrong", "10.1.1.1", "test")
			mu.Lock()
			defer mu.Unlock()
			switch {
			case errors.Is(err, auth.ErrInvalidCredentials):
				invalid++
			case errors.Is(err, auth.ErrTooManyAttempts):
				limited++
			}
		}()
	}
	wg.Wait()
	if invalid != 10 || limited != 30 {
		t.Errorf("invalid = %d, limited = %d", invalid, limited)
	}
}

func TestChangePasswordRateLimit(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	for i := 0; i < 10; i++ {
		if err := f.svc.ChangePassword(ctx, f.anna.ID, "wrong", "new-password-1", "", "11.1.1.1"); !errors.Is(err, auth.ErrInvalidCredentials) {
			t.Fatalf("attempt %d: %v", i, err)
		}
	}
	if err := f.svc.ChangePassword(ctx, f.anna.ID, "anna-password", "new-password-1", "", "11.1.1.1"); !errors.Is(err, auth.ErrTooManyAttempts) {
		t.Errorf("after limit: %v", err)
	}
	if err := f.svc.ChangePassword(ctx, f.anna.ID, "anna-password", "new-password-1", "", "12.1.1.1"); err != nil {
		t.Errorf("other address: %v", err)
	}
}

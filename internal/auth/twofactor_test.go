package auth_test

import (
	"context"
	"crypto/hmac"
	"crypto/sha1" //nolint:gosec // TOTP
	"encoding/base32"
	"encoding/binary"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/jeansy91/fjolka/internal/auth"
)

// totpCode is what an authenticator app shows, offset steps from now.
func totpCode(t *testing.T, secret string, offset int64) string {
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

// wrongCode is a six-digit code no step of the window has.
func wrongCode(t *testing.T, secret string) string {
	t.Helper()
	taken := map[string]bool{}
	for o := int64(-2); o <= 2; o++ {
		taken[totpCode(t, secret, o)] = true
	}
	for i := 0; ; i++ {
		if c := fmt.Sprintf("%06d", i); !taken[c] {
			return c
		}
	}
}

// enable switches two-factor sign-in on for anna and forgets the used step,
// so the current code can be used again.
func enable(t *testing.T, f fixture, sec *auth.Security) (string, []string) {
	t.Helper()
	ctx := context.Background()
	s, err := sec.SetupTwoFactor(ctx, f.anna, "anna-password", "30.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	codes, err := sec.EnableTwoFactor(ctx, f.anna.ID, totpCode(t, s.Secret, 0), "30.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.pool.Exec(ctx, `UPDATE user_two_factor SET last_step = 0`); err != nil {
		t.Fatal(err)
	}
	return s.Secret, codes
}

func security(t *testing.T, f fixture) *auth.Security {
	t.Helper()
	keys, err := auth.NewKeys(testKey)
	if err != nil {
		t.Fatal(err)
	}
	return auth.NewSecurity(f.svc, keys, discard())
}

func login(f fixture, code, ip string) error {
	_, _, err := f.svc.LoginWithCode(context.Background(), "anna", "anna-password", code, ip, "test")
	return err
}

func TestTwoFactorLogin(t *testing.T) {
	f := setup(t)
	sec := security(t, f)
	secret, codes := enable(t, f, sec)
	if len(codes) != 10 {
		t.Fatalf("%d recovery codes", len(codes))
	}

	if err := login(f, "", "31.0.0.1"); !errors.Is(err, auth.ErrTwoFactorRequired) {
		t.Errorf("without code: %v", err)
	}
	// A wrong password says nothing about the second factor.
	for _, code := range []string{"", totpCode(t, secret, 0), codes[0]} {
		if _, _, err := f.svc.LoginWithCode(context.Background(), "anna", "wrong-password", code, "31.0.0.1", "test"); !errors.Is(err, auth.ErrInvalidCredentials) {
			t.Errorf("wrong password with %q: %v", code, err)
		}
	}
	code := totpCode(t, secret, 0)
	if err := login(f, code[:3]+" "+code[3:], "31.0.0.1"); err != nil {
		t.Fatalf("code with a space: %v", err)
	}
	// No code works twice, and no older one after a newer one.
	for _, replay := range []string{code, totpCode(t, secret, -1)} {
		if err := login(f, replay, "31.0.0.1"); !errors.Is(err, auth.ErrTwoFactorInvalid) {
			t.Errorf("replayed code: %v", err)
		}
	}
	if err := login(f, totpCode(t, secret, 1), "31.0.0.1"); err != nil {
		t.Errorf("next code: %v", err)
	}
	if err := login(f, " "+codes[0][:9]+codes[0][10:]+" ", "31.0.0.1"); err != nil {
		t.Errorf("recovery code without a dash: %v", err)
	}
	if err := login(f, codes[0], "31.0.0.1"); !errors.Is(err, auth.ErrTwoFactorInvalid) {
		t.Errorf("recovery code twice: %v", err)
	}
}

func TestTwoFactorParallelUse(t *testing.T) {
	f := setup(t)
	secret, codes := enable(t, f, security(t, f))
	for _, code := range []string{codes[0], totpCode(t, secret, 0)} {
		var wg sync.WaitGroup
		errs := make([]error, 6)
		for i := range errs {
			wg.Add(1)
			go func() {
				defer wg.Done()
				errs[i] = login(f, code, "32.0.0."+strconv.Itoa(i))
			}()
		}
		wg.Wait()
		ok := 0
		for _, err := range errs {
			switch {
			case err == nil:
				ok++
			case !errors.Is(err, auth.ErrTwoFactorInvalid):
				t.Errorf("parallel: %v", err)
			}
		}
		if ok != 1 {
			t.Errorf("code %q worked %d times", code, ok)
		}
	}
}

// Somebody who knows the password must not get unlimited guesses by asking
// without a code in between: that gives the count back but resets nothing.
func TestTwoFactorMissingCodeDoesNotReset(t *testing.T) {
	f := setup(t)
	secret, _ := enable(t, f, security(t, f))
	wrong := wrongCode(t, secret)
	// Any number of honest first steps locks nobody out.
	for range 60 {
		if err := login(f, "", "33.0.0.1"); !errors.Is(err, auth.ErrTwoFactorRequired) {
			t.Fatalf("without code: %v", err)
		}
	}
	for i := range 10 {
		if err := login(f, wrong, "33.0.0.1"); !errors.Is(err, auth.ErrTwoFactorInvalid) {
			t.Fatalf("wrong code %d: %v", i, err)
		}
		if i < 9 {
			if err := login(f, "", "33.0.0.1"); !errors.Is(err, auth.ErrTwoFactorRequired) {
				t.Fatalf("without code %d: %v", i, err)
			}
		}
	}
	for _, code := range []string{"", wrong, totpCode(t, secret, 0)} {
		if err := login(f, code, "33.0.0.1"); !errors.Is(err, auth.ErrTooManyAttempts) {
			t.Errorf("after 10 wrong codes, %q: %v", code, err)
		}
	}
}

// Six-digit codes are limited per account across addresses; recovery codes
// are not held up by that limit.
func TestTwoFactorCodeLimitPerAccount(t *testing.T) {
	f := setup(t)
	secret, codes := enable(t, f, security(t, f))
	wrong := wrongCode(t, secret)
	var wg sync.WaitGroup
	errs := make([]error, 25)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = login(f, wrong, "34.0."+strconv.Itoa(i)+".1")
		}()
	}
	wg.Wait()
	guessed := 0
	for _, err := range errs {
		switch {
		case errors.Is(err, auth.ErrTwoFactorInvalid):
			guessed++
		case !errors.Is(err, auth.ErrTooManyAttempts):
			t.Errorf("parallel guess: %v", err)
		}
	}
	if guessed != 10 {
		t.Errorf("%d guesses were checked, want 10", guessed)
	}
	if err := login(f, totpCode(t, secret, 0), "34.1.0.1"); !errors.Is(err, auth.ErrTooManyAttempts) {
		t.Errorf("right code while locked: %v", err)
	}
	if err := login(f, codes[0], "34.1.0.1"); err != nil {
		t.Errorf("recovery code while locked: %v", err)
	}
}

// The signed-in endpoints share the limits.
func TestTwoFactorSignedInLimits(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	sec := security(t, f)
	secret, _ := enable(t, f, sec)
	for i := range 20 {
		if err := sec.DisableTwoFactor(ctx, f.anna.ID, "anna-password", "", "35.0.0.1"); !errors.Is(err, auth.ErrTwoFactorRequired) {
			t.Fatalf("missing code %d: %v", i, err)
		}
	}
	for i := range 10 {
		if err := sec.DisableTwoFactor(ctx, f.anna.ID, "anna-password", wrongCode(t, secret), "35.0.0.1"); !errors.Is(err, auth.ErrTwoFactorInvalid) {
			t.Fatalf("wrong code %d: %v", i, err)
		}
	}
	if err := sec.DisableTwoFactor(ctx, f.anna.ID, "anna-password", totpCode(t, secret, 0), "35.0.0.1"); !errors.Is(err, auth.ErrTooManyAttempts) {
		t.Errorf("after wrong codes: %v", err)
	}
	// Wrong passwords count like in ChangePassword, on the same counter.
	for range 10 {
		_, _ = sec.SetupTwoFactor(ctx, f.anna, "nope-nope", "35.0.0.2")
	}
	if err := f.svc.ChangePassword(ctx, f.anna.ID, "anna-password", "another-password", "", "35.0.0.2"); !errors.Is(err, auth.ErrTooManyAttempts) {
		t.Errorf("password change after wrong passwords: %v", err)
	}
}

// After FJOLKA_SECRET_KEY is set the TOTP secrets move to it and the key in
// the database can go. A lost key leaves only the recovery codes.
func TestTwoFactorKeys(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	dbKeys, err := auth.LoadKeys(ctx, f.pool, "", discard())
	if err != nil {
		t.Fatal(err)
	}
	secret, codes := enable(t, f, auth.NewSecurity(f.svc, dbKeys, discard()))

	both, err := auth.LoadKeys(ctx, f.pool, testKey, discard())
	if err != nil {
		t.Fatal(err)
	}
	// Still used by the TOTP secret, so it stays.
	if err := both.RemoveDBKeyIfUnused(ctx, f.pool, discard()); err != nil {
		t.Fatal(err)
	}
	var stored int
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM settings WHERE key = 'secret_key'`).Scan(&stored); err != nil || stored != 1 {
		t.Fatalf("database key: %d %v", stored, err)
	}
	if err := auth.NewSecurity(f.svc, both, discard()).Reencrypt(ctx); err != nil {
		t.Fatal(err)
	}
	if err := both.RemoveDBKeyIfUnused(ctx, f.pool, discard()); err != nil {
		t.Fatal(err)
	}
	if err := f.pool.QueryRow(ctx, `SELECT count(*) FROM settings WHERE key = 'secret_key'`).Scan(&stored); err != nil || stored != 0 {
		t.Fatalf("database key after re-encryption: %d %v", stored, err)
	}
	only, err := auth.NewKeys(testKey)
	if err != nil {
		t.Fatal(err)
	}
	auth.NewSecurity(f.svc, only, discard())
	if err := login(f, totpCode(t, secret, 0), "36.0.0.1"); err != nil {
		t.Fatalf("after re-encryption: %v", err)
	}

	lost, err := auth.NewKeys("AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=")
	if err != nil {
		t.Fatal(err)
	}
	sec := auth.NewSecurity(f.svc, lost, discard())
	if err := sec.Reencrypt(ctx); err != nil {
		t.Fatal(err)
	}
	if err := login(f, totpCode(t, secret, 1), "36.0.0.1"); !errors.Is(err, auth.ErrTwoFactorInvalid) {
		t.Errorf("with a lost key: %v", err)
	}
	if err := login(f, codes[0], "36.0.0.1"); err != nil {
		t.Errorf("recovery code with a lost key: %v", err)
	}
}

// Without anything to check the code, an account with a second factor stays closed.
func TestTwoFactorFailsClosed(t *testing.T) {
	f := setup(t)
	enable(t, f, security(t, f))
	other := auth.New(f.pool)
	if _, _, err := other.Login(context.Background(), "anna", "anna-password", "37.0.0.1", "test"); err == nil {
		t.Error("logged in without the second factor")
	}
}

// Password changes keep the second factor, and app passwords don't ask for it.
func TestTwoFactorPasswordAndAppPasswords(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	sec := security(t, f)
	secret, _ := enable(t, f, sec)
	_, app, err := f.apps.Create(ctx, f.anna.ID, "phone")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.apps.Authenticate(ctx, auth.Credentials{Username: "anna", Password: app}, "38.0.0.1"); err != nil {
		t.Errorf("app password with 2FA on: %v", err)
	}
	if _, err := f.apps.Authenticate(ctx, auth.Credentials{Username: "anna", Token: token(app, "salty"), Salt: "salty"}, "38.0.0.1"); err != nil {
		t.Errorf("subsonic token with 2FA on: %v", err)
	}

	pw := "reset-password-1"
	if _, err := f.svc.UpdateUser(ctx, f.anna.ID, auth.UserUpdate{Password: &pw}); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.ChangePassword(ctx, f.anna.ID, pw, "reset-password-2", "", "38.0.0.1"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.svc.Login(ctx, "anna", "reset-password-2", "38.0.0.1", "test"); !errors.Is(err, auth.ErrTwoFactorRequired) {
		t.Errorf("after password changes: %v", err)
	}
	if _, _, err := f.svc.LoginWithCode(ctx, "anna", "reset-password-2", totpCode(t, secret, 0), "38.0.0.1", "test"); err != nil {
		t.Errorf("code after password changes: %v", err)
	}
}

// Wrong passwords and codes of a signed-in account are also limited across
// addresses, without touching the login by user name.
func TestPasswordProofLimitPerAccount(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	sec := security(t, f)
	pending, err := sec.SetupTwoFactor(ctx, f.anna, "anna-password", "39.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	// Successes give their count back.
	for i := range 60 {
		if _, err := sec.SetupTwoFactor(ctx, f.anna, "anna-password", "39.1.0."+strconv.Itoa(i)); err != nil {
			t.Fatalf("success %d: %v", i, err)
		}
	}
	for i := range 50 {
		ip := "39.2.0." + strconv.Itoa(i)
		var err error
		if i%2 == 0 {
			_, err = sec.SetupTwoFactor(ctx, f.anna, "nope-nope", ip)
		} else {
			err = f.svc.ChangePassword(ctx, f.anna.ID, "nope-nope", "another-password", "", ip)
		}
		if !errors.Is(err, auth.ErrInvalidCredentials) {
			t.Fatalf("wrong password %d: %v", i, err)
		}
	}
	if _, err := sec.SetupTwoFactor(ctx, f.anna, "anna-password", "39.3.0.1"); !errors.Is(err, auth.ErrTooManyAttempts) {
		t.Errorf("setup from a new address: %v", err)
	}
	if err := f.svc.ChangePassword(ctx, f.anna.ID, "anna-password", "another-password", "", "39.3.0.2"); !errors.Is(err, auth.ErrTooManyAttempts) {
		t.Errorf("password change from a new address: %v", err)
	}
	if _, err := sec.EnableTwoFactor(ctx, f.anna.ID, wrongCode(t, pending.Secret), "39.3.0.3"); !errors.Is(err, auth.ErrTooManyAttempts) {
		t.Errorf("enable from a new address: %v", err)
	}
	if _, _, err := f.svc.Login(ctx, "anna", "anna-password", "39.3.0.4", "test"); err != nil {
		t.Errorf("login: %v", err)
	}
}

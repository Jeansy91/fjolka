package auth_test

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/jeansy91/fjolka/internal/auth"
)

// A spoofed X-Forwarded-For gives a fresh address per guess; the per-username
// limit holds regardless of the address.
func TestLoginRateLimitPerUsernameAcrossAddresses(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	for i := 0; i < 50; i++ {
		ip := "20.0." + strconv.Itoa(i/200) + "." + strconv.Itoa(i%200)
		if _, _, err := f.svc.Login(ctx, "Anna", "wrong", ip, "test"); !errors.Is(err, auth.ErrInvalidCredentials) {
			t.Fatalf("attempt %d: %v", i, err)
		}
	}
	if _, _, err := f.svc.Login(ctx, "anna", "anna-password", "21.0.0.1", "test"); !errors.Is(err, auth.ErrTooManyAttempts) {
		t.Errorf("51st attempt from a new address: %v", err)
	}
	// Other usernames are unaffected.
	if _, _, err := f.svc.Login(ctx, "ben", "wrong", "21.0.0.1", "test"); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Errorf("other user: %v", err)
	}
}

// Successful logins give their count back, so they never lock the user out.
func TestLoginSuccessesDoNotCount(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	for i := 0; i < 60; i++ {
		if _, _, err := f.svc.Login(ctx, "anna", "anna-password", "22.0.0.1", "test"); err != nil {
			t.Fatalf("login %d: %v", i, err)
		}
	}
}

func TestSubsonicLimiterIsSeparateFromWebLogin(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	_, secret, err := f.apps.Create(ctx, f.anna.ID, "app")
	if err != nil {
		t.Fatal(err)
	}
	// Exhaust the web login limits of this address.
	for i := 0; i < 10; i++ {
		_, _, _ = f.svc.Login(ctx, "anna", "wrong", "23.0.0.1", "test")
	}
	if _, _, err := f.svc.Login(ctx, "anna", "anna-password", "23.0.0.1", "test"); !errors.Is(err, auth.ErrTooManyAttempts) {
		t.Fatalf("web login not limited: %v", err)
	}
	if _, err := f.apps.Authenticate(ctx, auth.Credentials{Username: "anna", Password: secret}, "23.0.0.1"); err != nil {
		t.Errorf("subsonic from the same address: %v", err)
	}
	// And a client with a fresh salt for every request never runs out of budget.
	for i := 0; i < 300; i++ {
		salt := "salt" + strconv.Itoa(i)
		if _, err := f.apps.Authenticate(ctx, auth.Credentials{Username: "anna", Token: token(secret, salt), Salt: salt}, "23.0.0.2"); err != nil {
			t.Fatalf("request %d: %v", i, err)
		}
	}
	// Bad names are refused before any limiter work.
	if _, err := f.apps.Authenticate(ctx, auth.Credentials{Username: "bad name!", Password: "x"}, "23.0.0.3"); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Errorf("bad name: %v", err)
	}
}

func TestPasswordChangeRevokesAppPasswords(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	creds := func(secret string) auth.Credentials { return auth.Credentials{Username: "anna", Password: secret} }

	// Own password change.
	_, secret, err := f.apps.Create(ctx, f.anna.ID, "phone")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.apps.Authenticate(ctx, creds(secret), "24.0.0.1"); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.ChangePassword(ctx, f.anna.ID, "anna-password", "new-password-1", "", "24.0.0.1"); err != nil {
		t.Fatal(err)
	}
	if list, _ := f.apps.List(ctx, f.anna.ID); len(list) != 0 {
		t.Errorf("app passwords after own change: %v", list)
	}
	if _, err := f.apps.Authenticate(ctx, creds(secret), "24.0.0.1"); err == nil {
		t.Error("revoked app password still works (cache not dropped)")
	}

	// Admin reset.
	_, secret, err = f.apps.Create(ctx, f.anna.ID, "tablet")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.apps.Authenticate(ctx, creds(secret), "24.0.0.1"); err != nil {
		t.Fatal(err)
	}
	pw := "reset-password-1"
	if _, err := f.svc.UpdateUser(ctx, f.anna.ID, auth.UserUpdate{Password: &pw}); err != nil {
		t.Fatal(err)
	}
	if list, _ := f.apps.List(ctx, f.anna.ID); len(list) != 0 {
		t.Errorf("app passwords after admin reset: %v", list)
	}
	if _, err := f.apps.Authenticate(ctx, creds(secret), "24.0.0.1"); err == nil {
		t.Error("revoked app password still works after reset")
	}
}

func TestDemotingLastAdminFails(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	admin, err := f.svc.CreateUser(ctx, "root", "", "root-password", auth.RoleAdmin)
	if err != nil {
		t.Fatal(err)
	}
	user := auth.RoleUser
	if _, err := f.svc.UpdateUser(ctx, admin.ID, auth.UserUpdate{Role: &user}); !errors.Is(err, auth.ErrLastAdmin) {
		t.Errorf("demote last admin: %v", err)
	}
}

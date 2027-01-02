package auth_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jeansy91/fjolka/internal/auth"
)

func TestHomeAssistantKey(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	keys := auth.NewHomeAssistantKeys(f.svc, discard())
	invalid := func(what, secret string) {
		t.Helper()
		if _, err := keys.Authenticate(ctx, secret); !errors.Is(err, auth.ErrInvalidHomeAssistantKey) {
			t.Errorf("%s: %v", what, err)
		}
	}
	none := func(what string) {
		t.Helper()
		if k, err := keys.Status(ctx, f.anna.ID); err != nil || k != nil {
			t.Errorf("%s: status = %+v, %v", what, k, err)
		}
	}
	create := func() string {
		t.Helper()
		_, secret, err := keys.Create(ctx, f.anna.ID)
		if err != nil {
			t.Fatal(err)
		}
		return secret
	}

	none("before")
	for _, bad := range []string{"", "fjha_", "nope", strings.Repeat("a", 65), "a\x00b"} {
		invalid("garbage", bad)
	}
	if err := keys.Revoke(ctx, f.anna.ID); !errors.Is(err, auth.ErrNoHomeAssistantKey) {
		t.Errorf("revoke without a key: %v", err)
	}

	first := create()
	if !strings.HasPrefix(first, "fjha_") || len(first) != 25 {
		t.Errorf("secret = %q", first)
	}
	if k, err := keys.Status(ctx, f.anna.ID); err != nil || k == nil || k.CreatedAt.IsZero() || k.LastUsedAt != nil {
		t.Fatalf("status = %+v, %v", k, err)
	}
	if u, err := keys.Authenticate(ctx, first); err != nil || u.ID != f.anna.ID {
		t.Fatalf("authenticate = %+v, %v", u, err)
	}
	used, err := keys.Status(ctx, f.anna.ID)
	if err != nil || used.LastUsedAt == nil {
		t.Fatalf("status after use = %+v, %v", used, err)
	}
	// Not written again right away.
	if _, err := keys.Authenticate(ctx, first); err != nil {
		t.Fatal(err)
	}
	if k, _ := keys.Status(ctx, f.anna.ID); !k.LastUsedAt.Equal(*used.LastUsedAt) {
		t.Errorf("last used written twice: %v, %v", used.LastUsedAt, k.LastUsedAt)
	}

	second := create()
	invalid("replaced", first)
	if _, err := keys.Authenticate(ctx, second); err != nil {
		t.Fatal(err)
	}
	if err := keys.Revoke(ctx, f.anna.ID); err != nil {
		t.Fatal(err)
	}
	invalid("revoked", second)
	none("revoked")

	third := create()
	if err := f.svc.ChangePassword(ctx, f.anna.ID, "anna-password", "another-password", "", "192.0.2.1"); err != nil {
		t.Fatal(err)
	}
	invalid("password changed", third)
	none("password changed")

	fourth := create()
	if err := f.svc.DeleteUser(ctx, f.anna.ID); err != nil {
		t.Fatal(err)
	}
	invalid("user deleted", fourth)
}

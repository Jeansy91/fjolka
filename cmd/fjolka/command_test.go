package main

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"

	"github.com/jeansy91/fjolka/internal/auth"
	"github.com/jeansy91/fjolka/internal/testdb"
)

func TestResetLoginSecurityCommand(t *testing.T) {
	pool := testdb.New(t)
	t.Setenv("FJOLKA_DATABASE_URL", os.Getenv("FJOLKA_TEST_DATABASE_URL"))
	// Settings the server would refuse don't matter to the command.
	t.Setenv("FJOLKA_SCAN_WORKERS", "nonsense")
	ctx := context.Background()
	accounts := auth.New(pool)
	anna, err := accounts.CreateUser(ctx, "Anna", "", "anna-password", auth.RoleUser)
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := accounts.Login(ctx, "anna", "anna-password", "1.2.3.4", "test")
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO user_two_factor (user_id, secret_enc, key_id, enabled_at) VALUES ($1, '\x00', 'env:0', now())`,
		`INSERT INTO user_recovery_codes (user_id, code_hash) VALUES ($1, '\x00')`,
		`INSERT INTO user_passkeys (user_id, credential_id, rp_id, origin, name, credential) VALUES ($1, '\x01', 'localhost', 'http://localhost', 'x', '{}')`,
	} {
		if _, err := pool.Exec(ctx, q, anna.ID); err != nil {
			t.Fatal(err)
		}
	}

	var out bytes.Buffer
	if err := command(ctx, []string{"reset-login-security", "nobody"}, &out); err == nil || !strings.Contains(err.Error(), "no account") {
		t.Errorf("unknown user: %v", err)
	}
	for _, args := range [][]string{{"serve"}, {"reset-login-security"}, {"reset-login-security", "a", "b"}} {
		if err := command(ctx, args, &out); err == nil || !strings.Contains(err.Error(), "usage:") {
			t.Errorf("%v: %v", args, err)
		}
	}
	if out.Len() != 0 {
		t.Errorf("output = %q", out.String())
	}
	if err := command(ctx, []string{"reset-login-security", "ANNA"}, &out); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); strings.Count(got, "\n") != 1 || !strings.Contains(got, "Anna") {
		t.Errorf("output = %q", got)
	}
	var left int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM user_two_factor) + (SELECT count(*) FROM user_recovery_codes) +
		(SELECT count(*) FROM user_passkeys) + (SELECT count(*) FROM sessions)`).Scan(&left); err != nil || left != 0 {
		t.Errorf("rows left: %d %v", left, err)
	}
	if alive, err := accounts.SessionAlive(ctx, token); err != nil || alive {
		t.Errorf("session: %v %v", alive, err)
	}
}

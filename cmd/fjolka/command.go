package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/jeansy91/fjolka/internal/auth"
	"github.com/jeansy91/fjolka/internal/config"
	"github.com/jeansy91/fjolka/internal/db"
)

const usage = `usage:
  fjolka                                  run the server
  fjolka reset-login-security <username>  remove two-factor sign-in and passkeys of an account and sign it out`

// command runs a subcommand. It only talks to the database of a server that
// has been started before: no migrations, no other settings.
func command(ctx context.Context, args []string, out io.Writer) error {
	if len(args) != 2 || args[0] != "reset-login-security" {
		return errors.New(usage)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	pool, err := db.Open(ctx, config.DatabaseURL())
	if err != nil {
		return err
	}
	defer pool.Close()
	// A running server notices within a minute, when its session cache expires.
	u, err := auth.New(pool).ResetLoginSecurityByName(ctx, args[1])
	if errors.Is(err, auth.ErrNotFound) {
		return fmt.Errorf("no account named %q", args[1])
	}
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "Removed two-factor sign-in and passkeys of %s and signed that account out everywhere.\n", u.Username)
	return err
}

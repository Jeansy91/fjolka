package db_test

import (
	"context"
	"testing"

	"github.com/jeansy91/fjolka/internal/db"
	"github.com/jeansy91/fjolka/internal/testdb"
)

// A migration merged after one with a higher number must still be applied.
func TestMigrateOutOfOrder(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, `
		ALTER TABLE tracks DROP COLUMN cover_small;
		DELETE FROM schema_migrations WHERE version = 32`); err != nil {
		t.Fatal(err)
	}
	for range 2 { // the second run has nothing to do
		if err := db.Migrate(ctx, pool); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `SELECT cover_small FROM tracks`); err != nil {
		t.Fatal(err)
	}
}

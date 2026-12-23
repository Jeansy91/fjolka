package db_test

import (
	"context"
	"fmt"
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

// Migration 0035 forgets the cover marks taken from editions and removes the
// explicit edition issue from stored cover checks.
func TestMigrateCoverLogo(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	const (
		explicit = `{"code": "explicit_edition", "severity": "hint"}`
		blocky   = `{"code": "blocky", "severity": "hint"}`
		border   = `{"code": "border", "severity": "problem", "value": 3}`
	)
	cases := []struct {
		status, severity, issues             string
		wantStatus, wantSeverity, wantIssues string
	}{
		{"flagged", "hint", `[` + explicit + `]`, "ok", "", `[]`},
		{"ignored", "hint", `[` + explicit + `]`, "ok", "", `[]`},
		{"flagged", "problem", `[` + border + `,` + explicit + `,` + blocky + `]`, "flagged", "problem", `[` + border + `,` + blocky + `]`},
		{"ignored", "hint", `[` + blocky + `,` + explicit + `]`, "ignored", "hint", `[` + blocky + `]`},
		{"flagged", "problem", `[` + border + `]`, "flagged", "problem", `[` + border + `]`},
		{"failed", "", `[]`, "failed", "", `[]`},
	}
	var artist int64
	if err := pool.QueryRow(ctx, `INSERT INTO artists (name, name_key, sort_key, search_key) VALUES ('A', 'a', 'a', 'a') RETURNING id`).Scan(&artist); err != nil {
		t.Fatal(err)
	}
	album := func(title, source string, clean bool) (id int64) {
		t.Helper()
		if err := pool.QueryRow(ctx, `INSERT INTO albums (artist_id, title, album_key, sort_key, search_key, art_source, art_clean)
			VALUES ($1, $2, $2, $2, $2, $3, $4) RETURNING id`, artist, title, source, clean).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	ids := make([]int64, len(cases))
	for i, c := range cases {
		ids[i] = album(fmt.Sprintf("check %d", i), "caa", i%2 == 0)
		exec(`INSERT INTO cover_check (album_id, fingerprint, version, status, severity, issues)
			VALUES ($1, 'f', 1, $2, nullif($3, ''), $4::jsonb)`, ids[i], c.status, c.severity, c.issues)
	}
	retouched := album("retouched", "retouch", true)
	exec(`INSERT INTO cover_retouch (album_id, status, base_rev, base_clean) VALUES ($1, 'accepted', 0, true)`, retouched)

	exec(`DELETE FROM schema_migrations WHERE version = 35`)
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}

	for i, c := range cases {
		var status, severity string
		var same bool
		var clean *bool
		if err := pool.QueryRow(ctx, `SELECT cc.status, coalesce(cc.severity, ''), cc.issues = $2::jsonb, al.art_clean
			FROM cover_check cc JOIN albums al ON al.id = cc.album_id WHERE cc.album_id = $1`, ids[i], c.wantIssues).
			Scan(&status, &severity, &same, &clean); err != nil {
			t.Fatal(err)
		}
		if status != c.wantStatus || severity != c.wantSeverity || !same || clean != nil {
			t.Errorf("case %d: status %q, severity %q, issues as wanted %v, art_clean %v", i, status, severity, same, clean)
		}
	}
	var clean, base *bool
	if err := pool.QueryRow(ctx, `SELECT al.art_clean, cr.base_clean FROM albums al JOIN cover_retouch cr ON cr.album_id = al.id
		WHERE al.id = $1`, retouched).Scan(&clean, &base); err != nil {
		t.Fatal(err)
	}
	if clean == nil || !*clean || base != nil {
		t.Errorf("retouched: art_clean %v, base_clean %v", clean, base)
	}
}

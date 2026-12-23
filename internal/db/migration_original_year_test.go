package db

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"testing"
)

const (
	oldTemplate = "{albumartist_current}/{album} ({year})/{disc-}{track:02} {title}.{ext}"
	newTemplate = "{albumartist_current}/{album} ({original_year})/{disc-}{track:02} {title}.{ext}"
)

// Migration 0030 moves stored settings on to the new defaults.
func TestOriginalYearMigrationSettings(t *testing.T) {
	url := os.Getenv("FJOLKA_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("FJOLKA_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	pool, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	migrations, err := loadMigrations()
	if err != nil {
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	get := func(key string) (v string) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT value FROM settings WHERE key = $1`, key).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	for _, c := range []struct{ template, want, remove string }{
		{oldTemplate, newTemplate, `["COMMENT*","bitrate"]`},
		{"{albumartist}/{album} ({year})/{title}.{ext}", "{albumartist}/{album} ({year})/{title}.{ext}", `[]`},
	} {
		// The database as it was before the migration.
		exec(`DROP SCHEMA public CASCADE; CREATE SCHEMA public`)
		for _, m := range migrations {
			if m.version < 30 {
				exec(m.sql)
			}
		}
		exec(`INSERT INTO settings (key, value) VALUES ('import.template', $1), ('import.tag_remove', $2)`, c.template, c.remove)
		for _, m := range migrations {
			if m.version == 30 {
				exec(m.sql)
			}
		}
		if got := get("import.template"); got != c.want {
			t.Errorf("template %q, want %q", got, c.want)
		}
		var list, before []string
		if err := json.Unmarshal([]byte(get("import.tag_remove")), &list); err != nil {
			t.Fatal(err)
		}
		_ = json.Unmarshal([]byte(c.remove), &before)
		if !slices.Equal(list[:len(before)], before) || !slices.Contains(list, "BITDEPTH") || !slices.Contains(list, "CODEC") {
			t.Errorf("list: %v", list)
		}
		if len(before) > 0 && (slices.Contains(list, "BITRATE") || len(list) != len(before)+14) {
			t.Errorf("an entry that was there is added again: %v", list)
		}
		if len(before) == 0 && len(list) != 15 {
			t.Errorf("list: %v", list)
		}
	}
}

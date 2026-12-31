package db

import (
	"context"
	"os"
	"testing"
)

// Migration 0055 marks the Usenet downloads Fjolka gave up after they finished,
// so their folders are deleted.
func TestDiscardedFilesMigration(t *testing.T) {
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
	// The database as it was before the migration.
	exec(`DROP SCHEMA public CASCADE; CREATE SCHEMA public`)
	for _, m := range migrations {
		if m.version < 55 {
			exec(m.sql)
		}
	}
	exec(`INSERT INTO wanted_albums (release_group_mbid, title, artist_name) VALUES ('b1392450-e666-3926-a536-22c65f834433', 't', 'a')`)
	exec(`INSERT INTO download_clients (kind, name, url) VALUES ('sabnzbd', 's', 'http://sab')`)
	cases := []struct {
		name, status, protocol, ref, path, error string
		pending                                  bool
	}{
		{"incomplete", "failed", "usenet", "n1", "/d/a", "incomplete", true},
		{"single", "failed", "usenet", "n2", "/d/b", "single", true},
		{"misfit", "failed", "usenet", "n3", "/d/c", "misfit", false},
		{"discarded", "failed", "usenet", "n4", "/d/d", "import_discarded", true},
		{"cancelled", "failed", "usenet", "n5", "/d/e", "cancelled", false},
		{"broken", "failed", "usenet", "n6", "/d/f", "Aborted", false},
		{"torrent", "failed", "torrent", "n7", "/d/g", "single", false},
		{"no ref", "failed", "usenet", "", "/d/h", "single", false},
		{"no path", "failed", "usenet", "n9", "", "single", false},
		{"set aside", "set_aside", "usenet", "n10", "/d/i", "misfit", false},
		{"blocked", "import_blocked", "usenet", "n11", "/d/j", "", false},
		{"imported", "imported", "usenet", "n12", "/d/k", "", false},
	}
	for _, c := range cases {
		exec(`INSERT INTO downloads (release_group_mbid, title, guid, indexer_id, protocol, status, client_id, client_ref, client_path, error)
			SELECT 'b1392450-e666-3926-a536-22c65f834433', 't', $1, 1, $2, $3, id, $4, $5, $6 FROM download_clients`, c.name, c.protocol, c.status, c.ref, c.path, c.error)
	}
	for _, m := range migrations {
		if m.version == 55 {
			exec(m.sql)
		}
	}
	for _, c := range cases {
		var pending bool
		var path string
		if err := pool.QueryRow(ctx, `SELECT purge_pending, client_path FROM downloads WHERE guid = $1`, c.name).Scan(&pending, &path); err != nil {
			t.Fatal(err)
		}
		// Whether the files of an old misfit were to be kept isn't known.
		want := c.path
		if c.name == "misfit" {
			want = ""
		}
		if path != want {
			t.Errorf("%s: path %q, want %q", c.name, path, want)
		}
		if pending != c.pending {
			t.Errorf("%s: pending %v", c.name, pending)
		}
	}
}

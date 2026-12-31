package db

import (
	"context"
	"os"
	"testing"
)

// Migration 0054 marks old failed Usenet downloads for removal and, unless they
// failed for a reason of Fjolka's own, as broken.
func TestBrokenDownloadsMigration(t *testing.T) {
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
		if m.version < 54 {
			exec(m.sql)
		}
	}
	exec(`INSERT INTO wanted_albums (release_group_mbid, title, artist_name) VALUES ('b1392450-e666-3926-a536-22c65f834433', 't', 'a')`)
	exec(`INSERT INTO download_clients (kind, name, url) VALUES ('sabnzbd', 's', 'http://sab')`)
	cases := []struct {
		name, status, protocol, ref, error string
		broken, pending                    bool
	}{
		{"broken", "failed", "usenet", "n1", "Aborted, cannot be completed", true, true},
		{"cancelled", "failed", "usenet", "n2", "cancelled", false, true},
		{"refused", "failed", "usenet", "n3", "the download client refused the release", false, true},
		{"bad file", "failed", "usenet", "n4", "the indexer didn't return a usable file", false, true},
		{"duplicate", "failed", "usenet", "n5", "Doppelte NZB", false, true},
		{"torrent", "failed", "torrent", "n6", "error", false, false},
		{"no ref", "failed", "usenet", "", "Aborted", false, false},
		{"imported", "imported", "usenet", "n8", "", false, false},
	}
	for _, c := range cases {
		exec(`INSERT INTO downloads (release_group_mbid, title, guid, indexer_id, protocol, status, client_id, client_ref, error)
			SELECT 'b1392450-e666-3926-a536-22c65f834433', 't', $1, 1, $2, $3, id, $4, $5 FROM download_clients`, c.name, c.protocol, c.status, c.ref, c.error)
	}
	for _, m := range migrations {
		if m.version == 54 {
			exec(m.sql)
		}
	}
	for _, c := range cases {
		var broken, pending bool
		if err := pool.QueryRow(ctx, `SELECT broken, purge_pending FROM downloads WHERE guid = $1`, c.name).Scan(&broken, &pending); err != nil {
			t.Fatal(err)
		}
		if broken != c.broken || pending != c.pending {
			t.Errorf("%s: broken %v, pending %v", c.name, broken, pending)
		}
	}
}

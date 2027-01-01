package db

import (
	"context"
	"os"
	"testing"
)

// Migration 0057 marks the imported Usenet downloads for removal when one of
// the settings that remove them from the client is on.
func TestPurgeImportedMigration(t *testing.T) {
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
	for name, setting := range map[string]struct {
		key, value string
		on         bool
	}{
		"remove":        {"import.remove_from_client", "1", true},
		"clear history": {"import.clear_history", "1", true},
		"switched off":  {"import.remove_from_client", "0", false},
		"other setting": {"import.delete_incomplete", "1", false},
	} {
		t.Run(name, func(t *testing.T) {
			// The database as it was before the migration.
			exec(`DROP SCHEMA public CASCADE; CREATE SCHEMA public`)
			for _, m := range migrations {
				if m.version < 57 {
					exec(m.sql)
				}
			}
			exec(`INSERT INTO settings (key, value) VALUES ($1, $2)`, setting.key, setting.value)
			exec(`INSERT INTO wanted_albums (release_group_mbid, title, artist_name) VALUES ('b1392450-e666-3926-a536-22c65f834433', 't', 'a')`)
			exec(`INSERT INTO download_clients (kind, name, url) VALUES ('sabnzbd', 's', 'http://sab')`)
			cases := []struct {
				name, status, protocol, ref string
				noClient, pending           bool
			}{
				{name: "imported", status: "imported", protocol: "usenet", ref: "n1", pending: true},
				{name: "torrent", status: "imported", protocol: "torrent", ref: "n2"},
				{name: "no ref", status: "imported", protocol: "usenet"},
				{name: "no client", status: "imported", protocol: "usenet", ref: "n4", noClient: true},
				{name: "completed", status: "completed", protocol: "usenet", ref: "n5"},
				{name: "failed", status: "failed", protocol: "usenet", ref: "n6"},
			}
			for _, c := range cases {
				exec(`INSERT INTO downloads (release_group_mbid, title, guid, indexer_id, protocol, status, client_id, client_ref)
					SELECT 'b1392450-e666-3926-a536-22c65f834433', 't', $1, 1, $2, $3, CASE WHEN $5 THEN NULL ELSE id END, $4 FROM download_clients`,
					c.name, c.protocol, c.status, c.ref, c.noClient)
			}
			for _, m := range migrations {
				if m.version == 57 {
					exec(m.sql)
				}
			}
			for _, c := range cases {
				var pending bool
				if err := pool.QueryRow(ctx, `SELECT purge_pending FROM downloads WHERE guid = $1`, c.name).Scan(&pending); err != nil {
					t.Fatal(err)
				}
				if want := c.pending && setting.on; pending != want {
					t.Errorf("%s: pending %v", c.name, pending)
				}
			}
		})
	}
	// Leave the schema complete for other tests.
	exec(`DROP SCHEMA public CASCADE; CREATE SCHEMA public`)
	if err := Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
}

package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"regexp"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestServerID(t *testing.T) {
	srv, pool := setupWith(t, func(d *Deps, p *pgxpool.Pool, _ *slog.Logger) { d.Pool = p })
	url := srv.URL + "/api/auth/status"
	status := func(c *http.Client) map[string]any {
		res, err := c.Get(url)
		if err != nil {
			t.Error(err)
			return nil
		}
		defer res.Body.Close()
		var st map[string]any
		if err := json.NewDecoder(res.Body).Decode(&st); err != nil || res.StatusCode != http.StatusOK {
			t.Errorf("status: %d %v", res.StatusCode, err)
		}
		return st
	}
	loginAdmin(t, srv)
	if st := status(newClient(t)); st["serverId"] != nil {
		t.Errorf("signed out: serverId = %v", st["serverId"])
	}

	// A failing database leaves the field out, but not the status.
	exec := func(sql string) {
		t.Helper()
		if _, err := pool.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	exec(`ALTER TABLE settings RENAME TO settings_gone`)
	if st := status(client); st["user"] == nil || st["serverId"] != nil {
		t.Errorf("without settings: %v", st)
	}
	exec(`ALTER TABLE settings_gone RENAME TO settings`)

	ids := make([]any, 8)
	var wg sync.WaitGroup
	for i := range ids {
		wg.Go(func() { ids[i] = status(client)["serverId"] })
	}
	wg.Wait()
	id, _ := ids[0].(string)
	if !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(id) {
		t.Fatalf("serverId = %q", id)
	}
	for _, other := range ids {
		if other != id {
			t.Errorf("serverId = %v, want %q", other, id)
		}
	}
	var stored string
	if err := pool.QueryRow(t.Context(), `SELECT value FROM settings WHERE key = $1`, settingServerID).Scan(&stored); err != nil || stored != id {
		t.Errorf("stored = %q, %v", stored, err)
	}
}

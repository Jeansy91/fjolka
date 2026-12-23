package api

import (
	"log/slog"
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/artistfiles"
	"github.com/jeansy91/fjolka/internal/settings"
)

func TestArtistFilesEndpoints(t *testing.T) {
	srv, _ := setupWith(t, func(d *Deps, pool *pgxpool.Pool, log *slog.Logger) {
		d.ArtistFiles = artistfiles.New(artistfiles.Options{Pool: pool, Settings: settings.New(pool), MusicDir: d.MusicDir, Log: log})
	})
	url := srv.URL + "/api/artistfiles"
	if res := get(t, url, nil); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("without a session: %d", res.StatusCode)
	}
	loginAdmin(t, srv)

	type status struct {
		Write, Running, Writable bool
		Language                 *string
		Processed, Total         int
		Counts                   struct{ Folders, Artists, NFO, Images, Backdrops, Broken int }
		Last                     struct{ NFORead, NFOWritten, ImagesRead, ImagesWritten int }
	}
	var st status
	getJSON(t, url, &st)
	if st.Write || st.Language == nil || *st.Language != "" || !st.Writable {
		t.Errorf("status: %+v", st)
	}
	res := send(t, client, "PUT", url+"/settings", map[string]any{"write": false, "language": "fr"})
	if res.StatusCode != http.StatusBadRequest {
		t.Errorf("unknown language: %d", res.StatusCode)
	}
	res = send(t, client, "PUT", url+"/settings", map[string]any{"write": true, "language": "de"})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("settings: %d", res.StatusCode)
	}
	if err := jsonBody(res, &st); err != nil || !st.Write || *st.Language != "de" {
		t.Errorf("answer: %+v %v", st, err)
	}
	wait := func() {
		t.Helper()
		for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			getJSON(t, url, &st)
			if !st.Running {
				return
			}
			if time.Now().After(deadline) {
				t.Fatal("the job did not finish")
			}
		}
	}
	wait()
	if res = send(t, client, "POST", url+"/run", nil); res.StatusCode != http.StatusAccepted {
		t.Errorf("run: %d", res.StatusCode)
	}
	wait()
	admin := client
	if res = send(t, admin, "POST", srv.URL+"/api/users", map[string]string{"username": "anna", "password": "anna-password", "displayName": "Anna", "role": "user"}); res.StatusCode >= 300 {
		t.Fatalf("create user: %d", res.StatusCode)
	}
	anna := newClient(t)
	send(t, anna, "POST", srv.URL+"/api/auth/login", map[string]string{"username": "anna", "password": "anna-password"})
	for _, c := range []struct{ method, path string }{{"GET", ""}, {"PUT", "/settings"}, {"POST", "/run"}} {
		if res = send(t, anna, c.method, url+c.path, nil); res.StatusCode != http.StatusForbidden {
			t.Errorf("%s %s as a user: %d", c.method, c.path, res.StatusCode)
		}
	}
	if st.Counts.Artists != 5 || st.Counts.Folders != 5 || st.Total != 5 || st.Processed != 5 {
		t.Errorf("counts: %+v", st)
	}
}

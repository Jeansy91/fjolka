package api

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/acquisition"
	"github.com/jeansy91/fjolka/internal/artistfiles"
	"github.com/jeansy91/fjolka/internal/artwork"
	"github.com/jeansy91/fjolka/internal/auth"
	"github.com/jeansy91/fjolka/internal/cast"
	"github.com/jeansy91/fjolka/internal/covercheck"
	"github.com/jeansy91/fjolka/internal/library"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
	"github.com/jeansy91/fjolka/internal/playback"
	"github.com/jeansy91/fjolka/internal/playlistimport"
	"github.com/jeansy91/fjolka/internal/retouch"
	"github.com/jeansy91/fjolka/internal/settings"
	"github.com/jeansy91/fjolka/internal/similarity"
)

// TestJSONAnswers pins what the API answers to bodies it cannot read, and the
// exact bytes of errors with a code.
func TestJSONAnswers(t *testing.T) {
	keys, err := auth.NewKeys("AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=")
	if err != nil {
		t.Fatal(err)
	}
	downloads := t.TempDir()
	srv, _ := setupWith(t, func(d *Deps, pool *pgxpool.Pool, log *slog.Logger) {
		d.Pool = pool
		d.CastURL = "http://pi.lan:8090"
		d.CastTune = func(o *cast.Options) {
			o.Browse = func(context.Context) cast.BrowseResult { return cast.BrowseResult{Sent: true} }
			o.Dial = func(ctx context.Context, _, _ string) (net.Conn, error) {
				<-ctx.Done()
				return nil, ctx.Err()
			}
		}
		d.Playback = playback.New(pool, library.New(pool))
		d.Similarity = similarity.New(similarity.Options{Pool: pool, Settings: settings.New(pool), Log: log})
		d.ArtistFiles = artistfiles.New(artistfiles.Options{Pool: pool, Settings: settings.New(pool), MusicDir: d.MusicDir, Log: log})
		d.CoverCheck = covercheck.New(covercheck.Options{Pool: pool, MusicDir: d.MusicDir, Log: log})
		d.Artwork = artwork.New(artwork.Options{MusicDir: d.MusicDir, Pool: pool, Settings: settings.New(pool), Dir: t.TempDir(), Log: log,
			Finder: &artwork.Finder{MB: musicbrainz.New(musicbrainz.Options{}), CAA: artwork.NewCAA("", ""), Fanart: artwork.NewFanart("", "", "")}})
		d.Retouch = retouch.New(retouch.Options{Pool: pool, Client: retouch.NewClient("http://127.0.0.1:1", nil), Dir: t.TempDir(), MusicDir: d.MusicDir, Log: log})
		d.PlaylistImport = playlistimport.New(playlistimport.Options{
			Pool: pool, Playlists: d.Playlists, MB: musicbrainz.New(musicbrainz.Options{}), Log: log,
			Registry: playlistimport.DefaultRegistry(playlistimport.ProviderOptions{}), DeepEvery: -1,
		})
		d.Acquisition = acquisition.New(acquisition.Options{
			Pool: pool, Settings: settings.New(pool), MB: musicbrainz.New(musicbrainz.Options{}),
			Log: log, Keys: keys, SearchInterval: -1, MusicDir: t.TempDir(), DownloadsDirs: []string{downloads},
		})
	})
	loginAdmin(t, srv)

	request := func(t *testing.T, method, path, body string) (int, string) {
		t.Helper()
		req, err := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode >= 400 && res.Header.Get("Content-Type") != "application/json; charset=utf-8" {
			t.Errorf("%s %s: Content-Type %q", method, path, res.Header.Get("Content-Type"))
		}
		return res.StatusCode, string(b)
	}
	// sized is a valid JSON object of n bytes: the fields, then one nobody knows.
	sized := func(n int, fields string) string {
		return `{` + fields + `"x":"` + strings.Repeat("a", n-8-len(fields)) + `"}`
	}
	plain := func(msg string) string { return `{"error":"` + msg + `"}` + "\n" }

	const (
		invalidJSON    = "invalid JSON body"
		invalidRequest = "invalid request body"
	)
	// Every endpoint answers 400 with msg to broken JSON and to a body over
	// the limit. A body of exactly limit bytes is read; fields are the ones the
	// handler insists on, so that it gets past its own checks.
	for _, c := range []struct {
		method, path string
		limit        int
		msg          string
		emptyOK      bool // an empty (blank) body is read
		strict       bool // unknown fields are refused
		fields       string
	}{
		{"POST", "/api/plays", 64 << 10, invalidJSON, false, false, ""},
		{"POST", "/api/playlists", 256 << 10, invalidJSON, false, false, ""},
		{"POST", "/api/themes", 16 << 10, invalidRequest, false, false, ""},
		{"POST", "/api/themes/999/playlist", 16 << 10, invalidRequest, true, false, ""},
		{"POST", "/api/requests", 1 << 10, invalidRequest, false, false, ""},
		{"POST", "/api/requests/999/approve", 4 << 10, invalidRequest, false, false, ""},
		{"PATCH", "/api/monitored/x", 1 << 10, invalidRequest, false, false, `"monitorNew":true,`},
		{"PUT", "/api/settings/requests", 1 << 10, invalidRequest, false, false, ""},
		{"PUT", "/api/settings/requests/users/999", 1 << 10, invalidRequest, false, false, ""},
		{"PUT", "/api/albums/999/cover", 1 << 10, invalidRequest, true, false, ""},
		{"PUT", "/api/settings/artwork", 1 << 10, invalidRequest, false, false, ""},
		{"POST", "/api/metadata/match", 1 << 10, invalidRequest, true, false, ""},
		{"PUT", "/api/settings/cast", 1 << 10, invalidRequest, false, false, `"appId":"",`},
		{"PUT", "/api/settings/discovery", 1 << 10, invalidRequest, false, false, ""},
		{"PUT", "/api/artistfiles/settings", 1 << 10, "body must be {write, language}", false, true, ""},
		{"PUT", "/api/covercheck/settings", 1 << 10, "body must be {minSize}", false, true, ""},
		{"POST", "/api/import-history/review", 64 << 10, "body must be {items: [{albumId, rev}], reviewed}", false, true, `"items":[{"albumId":999,"rev":0}],"reviewed":true,`},
		{"POST", "/api/albums/999/retouch/render", 1 << 10, "body must be {x, y, w, h}", false, true, ""},
	} {
		t.Run(c.method+" "+c.path, func(t *testing.T) {
			want := plain(c.msg)
			for name, body := range map[string]string{"broken": "{", "over the limit": sized(c.limit+1, c.fields)} {
				if status, got := request(t, c.method, c.path, body); status != http.StatusBadRequest || got != want {
					t.Errorf("%s: %d %q", name, status, got)
				}
			}
			if c.strict {
				if status, got := request(t, c.method, c.path, sized(c.limit, c.fields)); status != http.StatusBadRequest || got != want {
					t.Errorf("unknown field: %d %q", status, got)
				}
			} else if status, got := request(t, c.method, c.path, sized(c.limit, c.fields)); got == want {
				t.Errorf("at the limit: %d %q", status, got)
			}
			// Only a blank body reaches the decoder's end of input everywhere:
			// some handlers do not decode at all for Content-Length 0.
			for _, body := range []string{"", " "} {
				read := c.emptyOK || body == "" && c.path == "/api/requests/999/approve"
				status, got := request(t, c.method, c.path, body)
				if read == (got == want) {
					t.Errorf("body %q: %d %q", body, status, got)
				}
			}
		})
	}

	dirs := `["` + downloads + `"]`
	for _, c := range []struct {
		name, method, path, body string
		status                   int
		want                     string
	}{
		{"playback broken", "PUT", "/api/playback/devices/device-0001", "{", 400, plain(invalidJSON)},
		{"playback empty", "PUT", "/api/playback/devices/device-0001", "", 400, plain(invalidJSON)},
		{"playback too large", "PUT", "/api/playback/devices/device-0001", sized(maxPlaybackBody+1, ""), 413, plain("request body too large")},
		{"cast broken", "PUT", "/api/cast/player/queue", "{", 400, `{"code":"invalid_request","error":"invalid JSON body"}` + "\n"},
		{"cast empty", "PUT", "/api/cast/player/queue", "", 400, `{"code":"invalid_request","error":"invalid JSON body"}` + "\n"},
		{"cast too large", "PUT", "/api/cast/player/queue", sized(maxCastBody+1, ""), 400, `{"code":"too_many","error":"request too large"}` + "\n"},
		{"cast error", "PUT", "/api/cast/player", `{"deviceId":"x","trackIds":[999999]}`, 400, `{"code":"unknown_track","error":"unknown track"}` + "\n"},
		{"cast service error", "POST", "/api/cast/devices", `{"host":"8.8.8.8"}`, 400, `{"code":"address_not_allowed","error":"only private network addresses are allowed"}` + "\n"},
		{"acquisition code", "POST", "/api/requests", `{"kind":"album","mbid":"11111111-1111-4111-8111-111111111111"}`, 503,
			`{"code":"offline","error":"online lookups are switched off"}` + "\n"},
		{"code with extra fields", "POST", "/api/download-clients", `{"kind":"qbittorrent","name":"qb","url":"http://qb:8080","remotePath":"/downloads","localPath":"/data/downloads"}`, 400,
			`{"code":"outside_downloads","dirs":` + dirs + `,"error":"the path must be inside one of the downloads folders: ` + downloads + `"}` + "\n"},
		{"import code", "POST", "/api/playlist-import", `{"url":"https://example.org/whatever"}`, 400,
			`{"code":"unsupported_url","error":"this is not a link to a playlist of a supported service"}` + "\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if status, got := request(t, c.method, c.path, c.body); status != c.status || got != c.want {
				t.Errorf("%d %q", status, got)
			}
		})
	}
}

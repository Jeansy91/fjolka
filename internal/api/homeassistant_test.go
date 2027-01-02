package api

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/auth"
	"github.com/jeansy91/fjolka/internal/cast"
	"github.com/jeansy91/fjolka/internal/library"
)

func TestHomeAssistant(t *testing.T) {
	srv, pool := setupWith(t, func(d *Deps, pool *pgxpool.Pool, log *slog.Logger) {
		d.Pool = pool
		d.CastURL = "http://pi.lan:8090"
		d.AppPasswords = auth.NewAppPasswords(d.Auth, d.Keys, log)
		d.HomeAssistantKeys = auth.NewHomeAssistantKeys(d.Auth, log)
		d.CastTune = func(o *cast.Options) {
			o.Browse = func(context.Context) cast.BrowseResult {
				return cast.BrowseResult{Sent: true, Devices: []cast.Device{
					{ID: "bar1", Name: "Soundbar", Model: "Bar", Kind: "audio", Port: 8009, Addrs: []netip.Addr{netip.MustParseAddr("192.168.77.7")}},
				}}
			}
			// Never connects, so sessions stay "connecting".
			o.Dial = func(ctx context.Context, _, _ string) (net.Conn, error) {
				<-ctx.Done()
				return nil, ctx.Err()
			}
		}
	})
	loginAdmin(t, srv)
	var ids []int64
	rows, err := pool.Query(t.Context(), `SELECT id FROM tracks ORDER BY title`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	anon := &http.Client{}
	queueURL := srv.URL + "/api/home-assistant/queue"

	body := func(res *http.Response) string {
		t.Helper()
		b, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSuffix(string(b), "\n")
	}
	request := func(c *http.Client, url, authorization string) (*http.Response, string) {
		t.Helper()
		req, _ := http.NewRequest("GET", url, nil)
		if authorization != "" {
			req.Header.Set("Authorization", authorization)
		}
		res, err := c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		return res, body(res)
	}

	// Managing the key needs a session.
	for _, method := range []string{"GET", "POST", "DELETE"} {
		if res := send(t, anon, method, srv.URL+"/api/me/home-assistant", nil); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("anonymous %s: %d", method, res.StatusCode)
		}
	}
	if got := body(send(t, client, "GET", srv.URL+"/api/me/home-assistant", nil)); got != `{"key":null}` {
		t.Errorf("status = %s", got)
	}
	if res := send(t, client, "DELETE", srv.URL+"/api/me/home-assistant", nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("delete without key: %d", res.StatusCode)
	}
	res := send(t, client, "POST", srv.URL+"/api/me/home-assistant", nil)
	var created struct {
		Key    *auth.HomeAssistantKey `json:"key"`
		Secret string                 `json:"secret"`
	}
	decodeBody(t, res, &created)
	if res.StatusCode != http.StatusOK || res.Header.Get("Cache-Control") != "no-store" || created.Key == nil || !strings.HasPrefix(created.Secret, "fjha_") {
		t.Fatalf("create: %d %+v", res.StatusCode, created)
	}
	if got := body(send(t, client, "GET", srv.URL+"/api/me/home-assistant", nil)); !strings.Contains(got, "createdAt") || strings.Contains(got, created.Secret) {
		t.Errorf("status = %s", got)
	}
	bearer := "Bearer " + created.Secret

	// Only the key as Bearer token opens the queue.
	for name, c := range map[string]struct {
		client         *http.Client
		url, authorize string
	}{
		"nothing":    {anon, queueURL, ""},
		"cookie":     {client, queueURL, ""},
		"query":      {anon, queueURL + "?key=" + created.Secret + "&token=" + created.Secret, ""},
		"no scheme":  {anon, queueURL, created.Secret},
		"basic":      {anon, queueURL, "Basic " + created.Secret},
		"wrong":      {anon, queueURL, bearer + "x"},
		"too long":   {anon, queueURL, "Bearer " + strings.Repeat("a", 65)},
		"bad params": {anon, queueURL + "?limit=0", ""},
	} {
		res, got := request(c.client, c.url, c.authorize)
		if res.StatusCode != http.StatusUnauthorized || got != `{"error":"invalid key"}` || res.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("%s: %d %s", name, res.StatusCode, got)
		}
	}
	// And the key opens nothing else.
	for _, path := range []string{"/api/me", "/api/me/home-assistant", "/api/cast/player", "/api/tracks/" + strconv.FormatInt(ids[0], 10) + "/stream"} {
		if res, got := request(anon, srv.URL+path, bearer); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("key on %s: %d %s", path, res.StatusCode, got)
		}
	}
	for _, query := range []string{"", "&apiKey=" + created.Secret, "&u=jens&p=" + created.Secret} {
		if _, got := request(anon, srv.URL+"/rest/ping.view?v=1.16.1&c=test&f=json"+query, bearer); !strings.Contains(got, `"status":"failed"`) {
			t.Errorf("key on /rest%s: %s", query, got)
		}
	}

	const idle = `{"state":"idle","device":"","title":"","artist":"","album":"","index":0,"total":0,"next":[]}`
	queue := func(query string) string {
		t.Helper()
		res, got := request(anon, queueURL+query, "bearer "+created.Secret)
		if res.StatusCode != http.StatusOK || res.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("%s: %d %s", query, res.StatusCode, got)
		}
		return got
	}
	if got := queue(""); got != idle {
		t.Errorf("without session = %s", got)
	}
	play := map[string]any{"deviceId": "bar1", "trackIds": []int64{ids[0], ids[1], ids[3], ids[4]}, "index": 1}
	if res := send(t, client, "PUT", srv.URL+"/api/cast/player", play); res.StatusCode != http.StatusOK {
		t.Fatalf("play: %d", res.StatusCode)
	}
	want := `{"state":"buffering","device":"Soundbar","title":"Song 2","artist":"Artist 2","album":"Album 2","index":2,"total":4,` +
		`"next":[{"title":"Song 4","artist":"Artist 4","album":"Album 4"},{"title":"Song 5","artist":"Artist 5","album":"Album 5"}]}`
	for _, query := range []string{"", "?device=bar1", "?limit=50"} {
		if got := queue(query); got != want {
			t.Errorf("%q = %s", query, got)
		}
	}
	if got := queue("?limit=1"); !strings.HasSuffix(got, `"next":[{"title":"Song 4","artist":"Artist 4","album":"Album 4"}]}`) {
		t.Errorf("limit 1 = %s", got)
	}
	if got := queue("?device=other"); got != idle {
		t.Errorf("other device = %s", got)
	}
	for _, limit := range []string{"0", "51", "-1", "x", ""} {
		if res, got := request(anon, queueURL+"?limit="+limit, bearer); res.StatusCode != http.StatusBadRequest {
			t.Errorf("limit %q: %d %s", limit, res.StatusCode, got)
		}
	}

	// The key is its owner's: another person's key shows nothing of the session.
	send(t, client, "POST", srv.URL+"/api/users", map[string]string{"username": "anna", "password": "anna-password"})
	anna := newClient(t)
	send(t, anna, "POST", srv.URL+"/api/auth/login", map[string]string{"username": "anna", "password": "anna-password"})
	var other struct{ Secret string }
	decodeBody(t, send(t, anna, "POST", srv.URL+"/api/me/home-assistant", nil), &other)
	if _, got := request(anon, queueURL, "Bearer "+other.Secret); got != idle {
		t.Errorf("anna = %s", got)
	}

	if res := send(t, client, "DELETE", srv.URL+"/api/me/home-assistant", nil); res.StatusCode != http.StatusNoContent {
		t.Errorf("delete: %d", res.StatusCode)
	}
	if res, _ := request(anon, queueURL, bearer); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("revoked: %d", res.StatusCode)
	}
}

func TestHomeQueueStates(t *testing.T) {
	items := []cast.Item{{Track: library.Track{Title: "A"}}, {Track: library.Track{Title: "B"}}}
	for status, want := range map[string]string{
		"connecting": "buffering", "buffering": "buffering", "playing": "playing", "paused": "paused", "ended": "idle", "error": "idle",
	} {
		q := newHomeQueue(&cast.State{DeviceID: "d", DeviceName: "Soundbar", Status: status, Items: items}, "", 20)
		if q.State != want {
			t.Errorf("%s: state %q", status, q.State)
		}
		if want == "idle" && !reflect.DeepEqual(q, homeQueue{State: "idle", Next: []homeSong{}}) {
			t.Errorf("%s: %+v", status, q)
		}
	}
	last := newHomeQueue(&cast.State{Status: "playing", Index: 1, Items: items}, "", 20)
	if last.Index != 2 || last.Total != 2 || last.Title != "B" || last.Next == nil || len(last.Next) != 0 {
		t.Errorf("last song = %+v", last)
	}
}

package api

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/cast"
)

type castState struct {
	Session *struct {
		DeviceID     string  `json:"deviceId"`
		DeviceName   string  `json:"deviceName"`
		Status       string  `json:"status"`
		Index        int     `json:"index"`
		Position     float64 `json:"position"`
		QueueVersion int64   `json:"queueVersion"`
		Context      string  `json:"context"`
		Tracks       []struct {
			ID    int64  `json:"id"`
			Title string `json:"title"`
		} `json:"tracks"`
		Keys       []json.RawMessage `json:"keys"`
		StartedAt  string            `json:"startedAt"`
		ListenedMS int64             `json:"listenedMs"`
	} `json:"session"`
	Last *struct {
		TrackID    int64   `json:"trackId"`
		Index      int     `json:"index"`
		Position   float64 `json:"position"`
		StartedAt  string  `json:"startedAt"`
		ListenedMS int64   `json:"listenedMs"`
		Playing    bool    `json:"playing"`
	} `json:"last"`
}

// castSetup has one discovered device that never finishes connecting, so
// sessions stay "connecting".
func castSetup(t *testing.T, castURL string) (*httptest.Server, []int64) {
	t.Helper()
	srv, pool := setupWith(t, func(d *Deps, pool *pgxpool.Pool, _ *slog.Logger) {
		d.Pool = pool
		d.CastURL = castURL
		d.CastTune = func(o *cast.Options) {
			o.Browse = func(context.Context) cast.BrowseResult {
				return cast.BrowseResult{Sent: true, Devices: []cast.Device{
					{ID: "tv1", Name: "TV", Model: "Chromecast", Kind: "video", Port: 8009, Addrs: []netip.Addr{netip.MustParseAddr("192.168.77.7")}},
				}}
			}
			o.Dial = func(ctx context.Context, _, _ string) (net.Conn, error) {
				<-ctx.Done()
				return nil, ctx.Err()
			}
		}
	})
	loginAdmin(t, srv)
	rows, err := pool.Query(t.Context(), `SELECT id FROM tracks ORDER BY title`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	return srv, ids
}

// sendHost is send with another Host header.
func sendHost(t *testing.T, c *http.Client, method, url, host string, body any) *http.Response {
	t.Helper()
	b, _ := json.Marshal(body)
	req, _ := http.NewRequest(method, url, strings.NewReader(string(b)))
	req.Header.Set("Content-Type", "application/json")
	if host != "" {
		// The cookie jar goes by the Host header, so add the session cookie.
		req.Host = host
		for _, ck := range c.Jar.Cookies(req.URL) {
			req.AddCookie(ck)
		}
	}
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { res.Body.Close() })
	return res
}

func TestCastPlayer(t *testing.T) {
	srv, ids := castSetup(t, "http://pi.lan:8090")
	admin := client
	send(t, admin, "POST", srv.URL+"/api/users", map[string]string{"username": "anna", "password": "anna-password"})
	anna := newClient(t)
	if res := send(t, anna, "POST", srv.URL+"/api/auth/login", map[string]string{"username": "anna", "password": "anna-password"}); res.StatusCode != 200 {
		t.Fatalf("login: %d", res.StatusCode)
	}

	routes := []struct{ method, path string }{
		{"GET", "/api/cast/devices"}, {"POST", "/api/cast/devices"}, {"DELETE", "/api/cast/devices/x"},
		{"GET", "/api/cast/player"}, {"PUT", "/api/cast/player"}, {"PUT", "/api/cast/player/queue"}, {"POST", "/api/cast/player/command"},
	}
	for _, r := range routes {
		if res := send(t, &http.Client{}, r.method, srv.URL+r.path, map[string]any{}); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("anonymous %s %s: %d", r.method, r.path, res.StatusCode)
		}
		if r.method != "GET" {
			req, _ := http.NewRequest(r.method, srv.URL+r.path, strings.NewReader("{}"))
			req.Header.Set("Sec-Fetch-Site", "cross-site")
			res, err := admin.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			res.Body.Close()
			if res.StatusCode != http.StatusForbidden {
				t.Errorf("cross-site %s %s: %d", r.method, r.path, res.StatusCode)
			}
		}
	}
	for _, r := range routes[1:3] {
		if res := send(t, anna, r.method, srv.URL+r.path, map[string]any{"host": "192.168.1.1"}); res.StatusCode != http.StatusForbidden {
			t.Errorf("user %s %s: %d", r.method, r.path, res.StatusCode)
		}
	}
	for _, host := range []string{"127.0.0.1", "8.8.8.8", "169.254.169.254", "a/b"} {
		if res := send(t, admin, "POST", srv.URL+"/api/cast/devices", map[string]string{"host": host, "name": "TV", "model": "BRAVIA", "kind": "toaster"}); res.StatusCode != http.StatusBadRequest {
			t.Errorf("add %s: %d", host, res.StatusCode)
		}
	}
	if res := send(t, admin, "DELETE", srv.URL+"/api/cast/devices/tv1", nil); res.StatusCode != http.StatusNotFound {
		t.Errorf("delete a discovered device: %d", res.StatusCode)
	}

	devices := func(c *http.Client) string {
		res := send(t, c, "GET", srv.URL+"/api/cast/devices?refresh=1", nil)
		b, _ := io.ReadAll(res.Body)
		return string(b)
	}
	if got, want := devices(admin), `{"discovery":"ok","items":[{"id":"tv1","name":"TV","model":"Chromecast","kind":"video","manual":false,"inUse":false,"host":"192.168.77.7"}]}`; got != want {
		t.Errorf("admin devices = %s", got)
	}
	if got := devices(anna); strings.Contains(got, "host") || strings.Contains(got, "192.168") {
		t.Errorf("user devices = %s", got)
	}

	state := func(res *http.Response) castState {
		t.Helper()
		if res.StatusCode != http.StatusOK {
			b, _ := io.ReadAll(res.Body)
			t.Fatalf("%d %s", res.StatusCode, b)
		}
		var s castState
		decodeBody(t, res, &s)
		return s
	}
	get := func(c *http.Client) castState {
		return state(send(t, c, "GET", srv.URL+"/api/cast/player?queue=1", nil))
	}
	if get(admin).Session != nil {
		t.Fatal("session before start")
	}

	play := map[string]any{"deviceId": "tv1", "trackIds": []int64{ids[2], ids[0], ids[2]}, "keys": []int{7, 8, 9}, "index": 1, "position": 0.5, "context": "album:1"}
	with := func(k string, v any) map[string]any {
		m := map[string]any{}
		for k, v := range play {
			m[k] = v
		}
		m[k] = v
		return m
	}
	code := func(res *http.Response) string {
		var e struct{ Code string }
		decodeBody(t, res, &e)
		return e.Code
	}
	for _, c := range []struct {
		name, code string
		body       map[string]any
	}{
		{"unknown track", "unknown_track", with("trackIds", []int64{ids[0], 999999, ids[1]})},
		{"index", "invalid_queue", with("index", 3)},
		{"keys", "invalid_queue", with("keys", []int{1})},
		{"object key", "invalid_key", with("keys", []any{map[string]int{}, 2, 3})},
		{"quality", "invalid_request", with("quality", "best")},
		{"empty", "invalid_queue", with("trackIds", []int64{})},
		{"too many", "too_many", with("trackIds", make([]int64, maxCastTracks+1))},
	} {
		res := send(t, admin, "PUT", srv.URL+"/api/cast/player", c.body)
		if got := code(res); res.StatusCode != http.StatusBadRequest || got != c.code {
			t.Errorf("%s: %d %q", c.name, res.StatusCode, got)
		}
	}
	res := send(t, admin, "PUT", srv.URL+"/api/cast/player", with("deviceId", "nope"))
	if got := code(res); res.StatusCode != http.StatusNotFound || got != "device_unreachable" {
		t.Errorf("unknown device: %d %q", res.StatusCode, got)
	}
	s := state(send(t, admin, "PUT", srv.URL+"/api/cast/player", play))
	if s.Session == nil || s.Session.DeviceName != "TV" || s.Session.Status != "connecting" || s.Session.Index != 1 || s.Session.Position != 0.5 || s.Session.Context != "album:1" {
		t.Fatalf("play = %+v", s.Session)
	}
	s = get(admin)
	if len(s.Session.Tracks) != 3 || s.Session.Tracks[0].ID != ids[2] || s.Session.Tracks[2].ID != ids[2] || s.Session.Tracks[1].Title != "Song 1" || string(s.Session.Keys[2]) != "9" {
		t.Errorf("queue = %+v", s.Session)
	}
	if !strings.Contains(devices(anna), `"inUse":true`) {
		t.Error("device should be in use")
	}

	// Somebody else sees and controls nothing of it.
	if get(anna).Session != nil {
		t.Error("anna sees the admin's session")
	}
	if res := send(t, anna, "POST", srv.URL+"/api/cast/player/command", map[string]any{"action": "stop"}); res.StatusCode != http.StatusNotFound {
		t.Errorf("anna stop: %d", res.StatusCode)
	}
	queue := map[string]any{"trackIds": []int64{ids[1], ids[0]}, "keys": []int{10, 8}, "index": 0, "version": s.Session.QueueVersion}
	if res := send(t, anna, "PUT", srv.URL+"/api/cast/player/queue", queue); res.StatusCode != http.StatusNotFound {
		t.Errorf("anna queue: %d", res.StatusCode)
	}

	// The queue changes around the current song; the old version is then stale.
	n := state(send(t, admin, "PUT", srv.URL+"/api/cast/player/queue", queue))
	if n.Session.Index != 1 || n.Session.QueueVersion == s.Session.QueueVersion {
		t.Errorf("replaced = %+v", n.Session)
	}
	res = send(t, admin, "PUT", srv.URL+"/api/cast/player/queue", queue)
	if got := code(res); res.StatusCode != http.StatusConflict || got != "stale" {
		t.Errorf("stale: %d %q", res.StatusCode, got)
	}

	cmd := func(body map[string]any) *http.Response {
		return send(t, admin, "POST", srv.URL+"/api/cast/player/command", body)
	}
	if n = state(cmd(map[string]any{"action": "previous"})); n.Session.Index != 0 {
		t.Errorf("previous at the start goes back: %+v", n.Session)
	}
	if n = state(cmd(map[string]any{"action": "jump", "value": 1})); n.Session.Index != 1 {
		t.Errorf("jump = %+v", n.Session)
	}
	for _, body := range []map[string]any{{"action": "seek"}, {"action": "nope"}, {"action": "volume", "value": 3}} {
		if res := cmd(body); res.StatusCode != http.StatusBadRequest {
			t.Errorf("%v: %d", body, res.StatusCode)
		}
	}

	// Anna takes the device over.
	if a := state(send(t, anna, "PUT", srv.URL+"/api/cast/player", play)); a.Session == nil {
		t.Fatal("anna has no session")
	}
	if get(admin).Session != nil {
		t.Error("admin's session should be replaced")
	}
	if n = state(send(t, anna, "POST", srv.URL+"/api/cast/player/command", map[string]any{"action": "stop"})); n.Session != nil {
		t.Errorf("after stop = %+v", n.Session)
	}
}

func TestCastLocalAddress(t *testing.T) {
	srv, ids := castSetup(t, "")
	body := map[string]any{"deviceId": "tv1", "trackIds": []int64{ids[0]}, "index": 0}
	// The test server itself is on loopback.
	for _, host := range []string{"", "localhost:8090", "fjolka.localhost", "[::1]:8090", "0.0.0.0:8090"} {
		res := sendHost(t, client, "PUT", srv.URL+"/api/cast/player", host, body)
		var e struct{ Code, Error string }
		decodeBody(t, res, &e)
		if res.StatusCode != http.StatusConflict || e.Code != "local_address" {
			t.Errorf("%q: %d %+v", host, res.StatusCode, e)
		}
	}
	if res := sendHost(t, client, "PUT", srv.URL+"/api/cast/player", "192.168.1.5:8090", body); res.StatusCode != http.StatusOK {
		t.Errorf("home network address: %d", res.StatusCode)
	}
}

func TestCastRoutesLogged(t *testing.T) {
	for _, path := range []string{"/api/cast/devices", "/api/cast/devices/abc123", "/api/cast/player", "/api/cast/player/queue", "/api/cast/player/command"} {
		r, _ := http.NewRequest("GET", path, nil)
		if p := logPath(r); p != path {
			t.Errorf("logPath = %q, want %q", p, path)
		}
	}
	for _, path := range []string{"/api/cast/SECRET.TOKEN/albums/5/cover", "/api/cast/SECRET.TOKEN"} {
		r, _ := http.NewRequest("GET", path, nil)
		if p := logPath(r); strings.Contains(p, "SECRET") {
			t.Errorf("logPath = %q", p)
		}
	}
}

func TestCastHandover(t *testing.T) {
	srv, ids := castSetup(t, "http://pi.lan:8090")
	started := time.Now().Add(-time.Minute).UTC().Format("2006-01-02T15:04:05.000Z")
	start := func(startedAt, listened any) castState {
		t.Helper()
		res := send(t, client, "PUT", srv.URL+"/api/cast/player", map[string]any{
			"deviceId": "tv1", "trackIds": []int64{ids[0]}, "index": 0, "startedAt": startedAt, "listenedMs": listened,
		})
		var s castState
		decodeBody(t, res, &s)
		if res.StatusCode != http.StatusOK || s.Session == nil {
			t.Fatalf("start: %d", res.StatusCode)
		}
		return s
	}
	stop := func(value int) castState {
		t.Helper()
		res := send(t, client, "POST", srv.URL+"/api/cast/player/command", map[string]any{"action": "stop", "value": value})
		var s castState
		decodeBody(t, res, &s)
		if res.StatusCode != http.StatusOK || s.Session != nil || s.Last == nil {
			t.Fatalf("stop: %d %+v", res.StatusCode, s)
		}
		return s
	}
	history := func() int {
		res := send(t, client, "GET", srv.URL+"/api/plays", nil)
		var p struct{ Items []json.RawMessage }
		decodeBody(t, res, &p)
		return len(p.Items)
	}

	// Invalid values are ignored.
	for _, bad := range []any{"yesterday", time.Now().Add(time.Hour).Format(time.RFC3339), time.Now().Add(-25 * time.Hour).Format(time.RFC3339), 5} {
		if s := start(bad, -5); s.Session.StartedAt == bad || s.Session.ListenedMS != 0 {
			t.Errorf("%v: %+v", bad, s.Session)
		}
		stop(1)
	}
	// Capped to the track's length (about a second).
	s := start(started, 3_600_000)
	if s.Session.StartedAt != started || s.Session.ListenedMS < 1000 || s.Session.ListenedMS > 1100 {
		t.Fatalf("start = %+v", s.Session)
	}
	l := stop(1).Last
	if l.TrackID != ids[0] || l.Index != 0 || l.StartedAt != started || l.ListenedMS != s.Session.ListenedMS || !l.Playing {
		t.Errorf("last = %+v", l)
	}
	if n := history(); n != 0 {
		t.Errorf("client continues: %d plays recorded", n)
	}
	start(started, 3_600_000)
	stop(0)
	if n := history(); n != 1 {
		t.Errorf("stop: %d plays recorded", n)
	}
}

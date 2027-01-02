package api

import (
	"context"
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

	"github.com/jeansy91/fjolka/internal/auth"
	"github.com/jeansy91/fjolka/internal/cast"
	"github.com/jeansy91/fjolka/internal/musicassistant/matest"
)

type maStatus struct {
	Configured bool     `json:"configured"`
	URL        string   `json:"url"`
	FjolkaURL  string   `json:"fjolkaUrl"`
	Suggested  string   `json:"suggestedFjolkaUrl"`
	Status     string   `json:"status"`
	Players    []string `json:"players"`
}

// maSetup has a fake Music Assistant with the players p1 and p2, and two
// Chromecasts that never finish connecting.
func maSetup(t *testing.T) (*httptest.Server, *pgxpool.Pool, *matest.Server) {
	t.Helper()
	ma := matest.New(t, "p1", "p2")
	srv, pool := setupWith(t, func(d *Deps, pool *pgxpool.Pool, log *slog.Logger) {
		d.Pool = pool
		d.AppPasswords = auth.NewAppPasswords(d.Auth, d.Keys, log)
		d.CastTune = func(o *cast.Options) {
			o.Timing.HubPoll = 10 * time.Millisecond
			o.Browse = func(context.Context) cast.BrowseResult {
				dev := func(id, name, ip string) cast.Device {
					return cast.Device{ID: id, Name: name, Kind: "video", Port: 8009, Addrs: []netip.Addr{netip.MustParseAddr(ip)}}
				}
				return cast.BrowseResult{Sent: true, Devices: []cast.Device{
					dev("0123456789abcdef0123456789abcdef", "Kitchen", "192.168.77.7"),
					dev("fedcba9876543210fedcba9876543210", "TV", "192.168.77.8"),
				}}
			}
			o.Dial = func(ctx context.Context, _, _ string) (net.Conn, error) {
				<-ctx.Done()
				return nil, ctx.Err()
			}
		}
	})
	loginAdmin(t, srv)
	return srv, pool, ma
}

func maAnswer(t *testing.T, res *http.Response) (int, string) {
	t.Helper()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), matest.Token) {
		t.Errorf("the token is in an answer: %s", b)
	}
	return res.StatusCode, string(b)
}

func TestMusicAssistant(t *testing.T) {
	srv, pool, ma := maSetup(t)
	admin := client
	send(t, admin, "POST", srv.URL+"/api/users", map[string]string{"username": "anna", "password": "anna-password"})
	anna := newClient(t)
	send(t, anna, "POST", srv.URL+"/api/auth/login", map[string]string{"username": "anna", "password": "anna-password"})
	for _, m := range []string{"GET", "PUT", "DELETE"} {
		if res := send(t, anna, m, srv.URL+"/api/music-assistant", map[string]any{}); res.StatusCode != http.StatusForbidden {
			t.Errorf("user %s: %d", m, res.StatusCode)
		}
	}

	status := func() maStatus {
		t.Helper()
		res := send(t, admin, "GET", srv.URL+"/api/music-assistant", nil)
		if res.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("Cache-Control = %q", res.Header.Get("Cache-Control"))
		}
		var st maStatus
		decodeBody(t, res, &st)
		return st
	}
	res := send(t, admin, "GET", srv.URL+"/api/music-assistant", nil)
	if code, body := maAnswer(t, res); code != 200 || body != `{"configured":false,"url":"","fjolkaUrl":"","status":"","players":[],"suggestedFjolkaUrl":""}` {
		t.Errorf("unconfigured: %d %s", code, body)
	}

	count := func(query string) (n int) {
		t.Helper()
		if err := pool.QueryRow(t.Context(), query).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	passwords := func() int {
		return count(`SELECT count(*) FROM subsonic_app_passwords WHERE name = 'Music Assistant'`)
	}
	input := map[string]string{"url": ma.URL + "/", "token": matest.Token, "fjolkaUrl": "http://10.0.0.5:8090/sub/"}
	with := func(k, v string) map[string]string {
		m := map[string]string{}
		for k, v := range input {
			m[k] = v
		}
		m[k] = v
		return m
	}
	refused := func(name, want string, body map[string]string) string {
		t.Helper()
		code, got := maAnswer(t, send(t, admin, "PUT", srv.URL+"/api/music-assistant", body))
		if code != http.StatusBadRequest || !strings.Contains(got, `"code":"`+want+`"`) {
			t.Errorf("%s: %d %s", name, code, got)
		}
		if n := passwords(); n > 1 {
			t.Errorf("%s: %d app passwords left", name, n)
		}
		return got
	}
	refused("scheme", "invalid_url", with("url", "ftp://x"))
	refused("credentials", "invalid_url", with("url", "http://a:b@x"))
	for _, u := range []string{"", "http://localhost:8090", "http://127.0.0.1:8090", "http://[::1]:8090", "http://0.0.0.0", "nonsense"} {
		refused(u, "invalid_fjolka_url", with("fjolkaUrl", u))
	}
	refused("closed port", "unreachable", with("url", "http://127.0.0.1:1"))
	refused("bad token", "token_invalid", with("token", "wrong"))
	refused("no token", "token_invalid", with("token", ""))
	set := func(f func()) { ma.Do(f) }
	set(func() { ma.NoRights = true })
	refused("rights", "token_rights", input)
	set(func() { ma.NoRights, ma.Old = false, true })
	refused("old", "too_old", input)
	set(func() { ma.Old, ma.SourceError = false, "cannot reach 10.0.0.5" })
	if got := refused("source", "source_failed", input); !strings.Contains(got, `"detail":"cannot reach 10.0.0.5"`) {
		t.Errorf("detail: %s", got)
	}
	if passwords() != 0 || status().Configured {
		t.Fatal("a failed connect left something")
	}
	set(func() { ma.SourceError = "" })

	code, body := maAnswer(t, send(t, admin, "PUT", srv.URL+"/api/music-assistant", input))
	if code != 200 || !strings.Contains(body, `"status":"ok"`) || !strings.Contains(body, `"players":["Player p1","Player p2"]`) {
		t.Fatalf("connect: %d %s", code, body)
	}
	set(func() {
		v := ma.Values
		if v["baseURL"] != "http://10.0.0.5" || v["port"] != float64(8090) || v["path"] != "/sub" || v["enable_legacy_auth"] != false || v["api_key"] == "" {
			t.Errorf("values = %v", v)
		}
	})
	st := status()
	if st.URL != ma.URL || st.FjolkaURL != "http://10.0.0.5:8090/sub" || passwords() != 1 {
		t.Errorf("status = %+v, %d passwords", st, passwords())
	}
	first := count(`SELECT app_password_id FROM music_assistant`)

	// Again with the stored token: the source is changed, the password renewed.
	set(func() { ma.Log = nil })
	again := map[string]string{"url": st.URL, "token": "", "fjolkaUrl": "https://music.example"}
	if code, body := maAnswer(t, send(t, admin, "PUT", srv.URL+"/api/music-assistant", again)); code != 200 {
		t.Fatalf("reconnect: %d %s", code, body)
	}
	if c := strings.Join(ma.Commands(), " "); !strings.Contains(c, "config/providers/reconfigure") || strings.Contains(c, "config/providers/setup") {
		t.Errorf("commands = %s", c)
	}
	set(func() {
		if ma.Values["port"] != float64(443) || ma.Values["path"] != nil {
			t.Errorf("values = %v", ma.Values)
		}
	})
	if passwords() != 1 || count(`SELECT app_password_id FROM music_assistant`) == first {
		t.Error("the app password was not renewed")
	}
	refused("another address", "token_invalid", map[string]string{"url": "http://10.9.9.9:8095", "fjolkaUrl": "http://10.0.0.5"})

	// Status.
	for _, c := range []struct {
		want  string
		on    func()
		after func()
	}{
		{"token", func() { ma.Revoked = true }, func() { ma.Revoked = false }},
		{"unreachable", func() { ma.Down = true }, func() { ma.Down = false }},
		{"source", func() { ma.Instances[matest.Instance] = false }, func() { ma.Instances[matest.Instance] = true }},
		{"source", func() { delete(ma.Instances, matest.Instance) }, func() { ma.Instances[matest.Instance] = true }},
	} {
		set(c.on)
		if got := status().Status; got != c.want {
			t.Errorf("status = %q, want %q", got, c.want)
		}
		set(c.after)
	}
	if _, err := pool.Exec(t.Context(), `DELETE FROM subsonic_app_passwords`); err != nil {
		t.Fatal(err)
	}
	if got := status().Status; got != "source" {
		t.Errorf("without app password: %q", got)
	}

	for range auth.MaxAppPasswords {
		send(t, admin, "POST", srv.URL+"/api/me/app-passwords", map[string]string{"name": "x"})
	}
	refused("too many", "too_many_app_passwords", input)
}

func TestMusicAssistantPlayers(t *testing.T) {
	srv, pool, ma := maSetup(t)
	admin := client
	ids := trackIDsOf(t, pool, 3)
	// p1 is the Chromecast "Kitchen" by its ID, p2 the TV by its address.
	ma.Do(func() {
		ma.Player("p1").Info["device_info"] = map[string]any{"model": "Nest", "identifiers": map[string]any{"cast_uuid": "01234567-89ab-cdef-0123-456789abcdef"}}
		ma.Player("p2").Info["device_info"] = map[string]any{"identifiers": map[string]any{"ip_address": "192.168.77.8"}}
	})
	devices := func() string {
		t.Helper()
		code, body := maAnswer(t, send(t, admin, "GET", srv.URL+"/api/cast/devices?refresh=1", nil))
		if code != 200 {
			t.Fatalf("devices: %d %s", code, body)
		}
		return body
	}
	if got := devices(); !strings.Contains(got, "Kitchen") || strings.Contains(got, "ma-p1") {
		t.Errorf("unconfigured: %s", got)
	}
	connect := func(url string) {
		t.Helper()
		res := send(t, admin, "PUT", srv.URL+"/api/music-assistant", map[string]string{"url": url, "token": matest.Token, "fjolkaUrl": "http://10.0.0.5:8090"})
		if code, body := maAnswer(t, res); code != 200 {
			t.Fatalf("connect: %d %s", code, body)
		}
	}
	connect(ma.URL)
	want := `{"discovery":"ok","items":[` +
		`{"id":"ma-p1","name":"Player p1","model":"Nest","kind":"video","manual":false,"inUse":false,"via":"music-assistant"},` +
		`{"id":"ma-p2","name":"Player p2","model":"","kind":"video","manual":false,"inUse":false,"host":"192.168.77.8","via":"music-assistant"}]}`
	if got := devices(); got != want {
		t.Errorf("devices = %s", got)
	}

	// Our own session on a Chromecast keeps it listed.
	play := func(device string) string {
		t.Helper()
		// The test server is on loopback: that is no hindrance for a hub.
		res := send(t, admin, "PUT", srv.URL+"/api/cast/player", map[string]any{"deviceId": device, "trackIds": ids, "index": 0})
		code, body := maAnswer(t, res)
		if code != 200 {
			t.Fatalf("play %s: %d %s", device, code, body)
		}
		return body
	}
	if got := play("ma-p1"); !strings.Contains(got, `"via":"music-assistant"`) {
		t.Errorf("state = %s", got)
	}
	playing := func() {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for ma.View("p1").State != "playing" {
			if time.Now().After(deadline) {
				t.Fatalf("not playing: %v", ma.Commands())
			}
			time.Sleep(time.Millisecond)
		}
	}
	playing()
	if got := devices(); !strings.Contains(got, `"id":"ma-p1","name":"Player p1","model":"Nest","kind":"video","manual":false,"inUse":true`) {
		t.Errorf("in use: %s", got)
	}

	session := func() bool {
		_, body := maAnswer(t, send(t, admin, "GET", srv.URL+"/api/cast/player", nil))
		return body != `{"session":null}`
	}
	// The same server under another address: sessions end.
	connect(strings.Replace(ma.URL, "127.0.0.1", "localhost", 1))
	if session() || ma.View("p1").State != "idle" {
		t.Error("the session outlived the change of address")
	}
	play("ma-p1")
	playing()

	ma.Do(func() { ma.Down = true })
	if got := devices(); !strings.Contains(got, "Kitchen") || strings.Contains(got, "ma-p") {
		t.Errorf("down: %s", got)
	}
	ma.Do(func() { ma.Down = false })

	if res := send(t, admin, "DELETE", srv.URL+"/api/music-assistant", nil); res.StatusCode != http.StatusNoContent {
		t.Fatalf("disconnect: %d", res.StatusCode)
	}
	if session() || ma.View("p1").State != "idle" {
		t.Error("the session outlived the disconnect")
	}
	ma.Do(func() {
		if len(ma.Instances) != 0 {
			t.Errorf("source left: %v", ma.Instances)
		}
	})
	var n int
	if err := pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM music_assistant) + (SELECT count(*) FROM subsonic_app_passwords)`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d rows left, %v", n, err)
	}
	if got := devices(); strings.Contains(got, "ma-p") {
		t.Errorf("after disconnect: %s", got)
	}
	if res := send(t, admin, "DELETE", srv.URL+"/api/music-assistant", nil); res.StatusCode != http.StatusNoContent {
		t.Errorf("disconnect again: %d", res.StatusCode)
	}
}

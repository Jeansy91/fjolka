package api

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/auth"
	"github.com/jeansy91/fjolka/internal/library"
	"github.com/jeansy91/fjolka/internal/playback"
	"github.com/jeansy91/fjolka/internal/testdb"
)

type devicesBody struct{ Items []playback.Device }

type sseEvent struct{ name, data string }

func setupPlayback(t *testing.T, keepalive time.Duration) (srv *httptest.Server, admin, anna *http.Client) {
	t.Helper()
	srv, _ = setupWith(t, func(d *Deps, pool *pgxpool.Pool, _ *slog.Logger) {
		d.Playback = playback.New(pool, library.New(pool))
		d.Playback.SetGrace(50 * time.Millisecond)
		d.Playback.Keepalive = keepalive
	})
	loginAdmin(t, srv)
	admin = client
	send(t, admin, "POST", srv.URL+"/api/users", map[string]string{"username": "anna", "password": "anna-password"})
	anna = newClient(t)
	send(t, anna, "POST", srv.URL+"/api/auth/login", map[string]string{"username": "anna", "password": "anna-password"})
	return srv, admin, anna
}

// listen opens an event stream; the channel closes when the server ends it.
func listen(t *testing.T, c *http.Client, srv *httptest.Server, device string) <-chan sseEvent {
	t.Helper()
	return listenTab(t, c, srv, device, "tab-00001")
}

func listenTab(t *testing.T, c *http.Client, srv *httptest.Server, device, tab string) <-chan sseEvent {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/api/playback/events?tab="+tab+"&device="+device, nil)
	req.Header.Set("Accept-Encoding", "gzip")
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); res.Body.Close() })
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "text/event-stream" || res.Header.Get("Content-Encoding") != "" ||
		res.Header.Get("Cache-Control") != "no-store" || res.Header.Get("X-Accel-Buffering") != "no" {
		t.Fatalf("events: %d %v", res.StatusCode, res.Header)
	}
	ch := make(chan sseEvent, 100)
	go func() {
		defer close(ch)
		sc := bufio.NewScanner(res.Body)
		var e sseEvent
		for sc.Scan() {
			line := sc.Text()
			if v, ok := strings.CutPrefix(line, "event: "); ok {
				e.name = v
			} else if v, ok := strings.CutPrefix(line, "data: "); ok {
				e.data = v
			} else if line == "" && e.name != "" {
				ch <- e
				e = sseEvent{}
			}
		}
	}()
	return ch
}

func nextEvent(t *testing.T, ch <-chan sseEvent, name string) string {
	t.Helper()
	select {
	case e, ok := <-ch:
		if !ok || e.name != name {
			t.Fatalf("event = %+v (open %v), want %s", e, ok, name)
		}
		return e.data
	case <-time.After(5 * time.Second):
		t.Fatalf("no %s event", name)
		return ""
	}
}

func nextDevices(t *testing.T, ch <-chan sseEvent) []playback.Device {
	t.Helper()
	var b devicesBody
	if err := json.Unmarshal([]byte(nextEvent(t, ch, "devices")), &b); err != nil {
		t.Fatal(err)
	}
	return b.Items
}

// quiet fails when an event arrives within a moment.
func quiet(t *testing.T, ch <-chan sseEvent) {
	t.Helper()
	select {
	case e := <-ch:
		t.Fatalf("unexpected event %+v", e)
	case <-time.After(300 * time.Millisecond):
	}
}

func decodeAs[T any](t *testing.T, res *http.Response) T {
	t.Helper()
	var v T
	if err := json.NewDecoder(res.Body).Decode(&v); err != nil {
		t.Fatalf("%d: %v", res.StatusCode, err)
	}
	return v
}

func status(t *testing.T, c *http.Client, method, url string, body any, want int) {
	t.Helper()
	res := send(t, c, method, url, body)
	if res.StatusCode != want {
		b, _ := io.ReadAll(res.Body)
		t.Errorf("%s %s %v: %d %s, want %d", method, url, body, res.StatusCode, b, want)
	}
}

func report(trackID any, playing bool, position int) map[string]any {
	return map[string]any{
		"name": "Edge · Android", "kind": "phone", "tab": "tab-00001",
		"queue": map[string]any{"ids": []int{1}},
		"state": map[string]any{"progress": map[string]any{"index": 0}, "trackId": trackID, "playing": playing, "positionMs": position, "queueLength": 1},
	}
}

func TestPlaybackDevices(t *testing.T) {
	srv, admin, anna := setupPlayback(t, time.Hour)
	base := srv.URL + "/api/playback/devices"
	var found library.SearchResult
	getJSON(t, srv.URL+"/api/search?q=Song&type=tracks", &found)
	track := found.Tracks[0]
	status(t, admin, "PUT", srv.URL+"/api/likes/"+strconv.FormatInt(track.ID, 10), nil, 204)
	status(t, admin, "PUT", base+"/phone-001", report(track.ID, true, 100), 204)
	// Registering only: no queue, no state.
	status(t, admin, "PUT", base+"/laptop-01", map[string]any{"kind": "desktop", "tab": "tab-00002"}, 204)

	list := func(c *http.Client) []playback.Device {
		return decodeAs[devicesBody](t, send(t, c, "GET", base, nil)).Items
	}
	ds := list(admin)
	if len(ds) != 2 || ds[0].ID != "laptop-01" || ds[0].Name != "desktop" || ds[0].Track != nil {
		t.Fatalf("offline list = %+v", ds)
	}
	// Not online: not playing and the position stands still.
	if d := ds[1]; d.Online || d.Playing || d.PositionMS != 100 || d.Track == nil || d.Track.ID != track.ID || !d.Track.Liked {
		t.Fatalf("offline device = %+v", d)
	}

	ch := listen(t, admin, srv, "phone-001")
	nextDevices(t, ch)
	time.Sleep(200 * time.Millisecond)
	ds = list(admin)
	if d := ds[0]; d.ID != "phone-001" || !d.Online || !d.Playing || d.PositionMS < 300 || d.PositionMS > int64(track.DurationMS) {
		t.Fatalf("playing device = %+v (track %d ms)", d, track.DurationMS)
	}
	time.Sleep(time.Duration(track.DurationMS) * time.Millisecond)
	if d := list(admin)[0]; d.PositionMS != int64(track.DurationMS) {
		t.Errorf("position not capped: %d of %d", d.PositionMS, track.DurationMS)
	}

	// Omitted state and queue keep what is stored.
	status(t, admin, "PUT", base+"/phone-001", map[string]any{"name": "Edge · Android", "kind": "phone", "tab": "tab-00001"}, 204)
	st := decodeAs[map[string]any](t, send(t, admin, "GET", base+"/phone-001/state", nil))
	if st["queue"] == nil || st["progress"] == nil || st["playing"] != true || st["device"] == nil {
		t.Fatalf("state = %v", st)
	}
	st = decodeAs[map[string]any](t, send(t, admin, "GET", base+"/laptop-01/state", nil))
	if v, ok := st["queue"]; !ok || v != nil {
		t.Errorf("empty queue = %v", st)
	}
	// An unknown song is stored as none.
	status(t, admin, "PUT", base+"/phone-001", report(999999, false, 0), 204)
	if d := list(admin)[0]; d.ID != "phone-001" || d.Track != nil || d.Playing {
		t.Errorf("unknown track = %+v", d)
	}

	// Custom name wins over the automatic one until it is emptied.
	status(t, admin, "PATCH", base+"/phone-001", map[string]string{"name": "  Kitchen\n " + strings.Repeat("x", 80)}, 204)
	status(t, admin, "PUT", base+"/phone-001", report(nil, false, 0), 204)
	if d := list(admin)[0]; d.Name != "Kitchen "+strings.Repeat("x", 52) {
		t.Errorf("custom name = %q", d.Name)
	}
	status(t, admin, "PATCH", base+"/phone-001", map[string]string{"name": ""}, 204)
	if d := list(admin)[0]; d.Name != "Edge · Android" {
		t.Errorf("automatic name = %q", d.Name)
	}

	// Somebody else sees and controls nothing, even with the same device IDs.
	if ds := list(anna); len(ds) != 0 {
		t.Fatalf("anna sees %+v", ds)
	}
	status(t, anna, "PATCH", base+"/phone-001", map[string]string{"name": "mine"}, 404)
	status(t, anna, "DELETE", base+"/phone-001", nil, 404)
	status(t, anna, "GET", base+"/phone-001/state", nil, 404)
	status(t, anna, "POST", base+"/phone-001/commands", map[string]any{"action": "pause"}, 404)
	annaCh := listen(t, anna, srv, "phone-001")
	if ds := nextDevices(t, annaCh); len(ds) != 0 {
		t.Fatalf("anna's stream has %+v", ds)
	}
	status(t, anna, "PUT", base+"/anna-phone", report(nil, false, 0), 204)
	nextDevices(t, annaCh)
	status(t, anna, "PUT", base+"/phone-001", map[string]any{"name": "Anna", "kind": "phone", "tab": "tab-00009"}, 204)
	nextDevices(t, annaCh)
	if st := decodeAs[playback.DeviceState](t, send(t, anna, "GET", base+"/phone-001/state", nil)); string(st.Queue) != "null" {
		t.Errorf("anna got admin's queue: %s", st.Queue)
	}
	// Taking over needs a queue of the own profile.
	status(t, anna, "POST", base+"/phone-001/commands", map[string]any{"action": "take", "from": "laptop-01"}, 404)
	status(t, anna, "DELETE", base+"/phone-001", nil, 204)
	nextDevices(t, annaCh)
	if ds := list(admin); len(ds) != 2 || ds[0].Name != "Edge · Android" {
		t.Fatalf("admin after anna = %+v", ds)
	}
	quiet(t, annaCh)

	status(t, admin, "DELETE", base+"/laptop-01", nil, 204)
	status(t, admin, "DELETE", base+"/laptop-01", nil, 404)
	status(t, admin, "PATCH", base+"/laptop-01", map[string]string{"name": "x"}, 404)

	// Validation.
	for _, bad := range []map[string]any{
		{"kind": "toaster", "tab": "tab-00001"},
		{"kind": "phone", "tab": "short"},
		{"kind": "phone", "tab": "tab-00001", "queue": []int{1}},
		{"kind": "phone", "tab": "tab-00001", "state": map[string]any{"playing": true}},
		{"kind": "phone", "tab": "tab-00001", "state": map[string]any{"progress": 1}},
		{"kind": "phone", "tab": "tab-00001", "state": map[string]any{"progress": map[string]any{}, "positionMs": -1}},
		{"kind": "phone", "tab": "tab-00001", "state": map[string]any{"progress": map[string]any{}, "queueLength": -1}},
	} {
		status(t, admin, "PUT", base+"/phone-001", bad, 400)
	}
	status(t, admin, "PUT", base+"/short", report(nil, false, 0), 400)
	status(t, admin, "DELETE", base+"/no%20spaces", nil, 400)
	status(t, admin, "PUT", base+"/phone-001", map[string]any{"kind": "phone", "tab": "tab-00001", "queue": map[string]string{"x": strings.Repeat("x", 2<<20)}}, 413)
	status(t, admin, "GET", srv.URL+"/api/playback/events?device=x&tab=tab-00001", nil, 400)
	status(t, newClient(t), "GET", base, nil, 401)
	status(t, newClient(t), "GET", srv.URL+"/api/playback/events?device=phone-001&tab=tab-00001", nil, 401)

	// Cross-site requests are refused like elsewhere.
	req, _ := http.NewRequest("DELETE", base+"/phone-001", nil)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	res, err := admin.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Errorf("cross-site: %d", res.StatusCode)
	}
}

func TestPlaybackEventsAndCommands(t *testing.T) {
	srv, admin, anna := setupPlayback(t, time.Hour)
	base := srv.URL + "/api/playback/devices"
	status(t, admin, "PUT", base+"/phone-001", report(nil, false, 0), 204)

	// Connecting works before the device is registered.
	laptop := listen(t, admin, srv, "laptop-01")
	if ds := nextDevices(t, laptop); len(ds) != 1 || ds[0].Online {
		t.Fatalf("initial = %+v", ds)
	}
	annaCh := listen(t, anna, srv, "anna-phone")
	nextDevices(t, annaCh)

	cmd := func(body map[string]any, want int) {
		t.Helper()
		status(t, admin, "POST", base+"/phone-001/commands", body, want)
	}
	cmd(map[string]any{"action": "pause"}, 409)

	phone := listen(t, admin, srv, "phone-001")
	nextDevices(t, phone)
	if ds := nextDevices(t, laptop); len(ds) != 1 || !ds[0].Online {
		t.Fatalf("after connect = %+v", ds)
	}

	// Changes notify, plain progress ticks don't.
	status(t, admin, "PUT", base+"/phone-001", report(nil, true, 0), 204)
	if ds := nextDevices(t, laptop); !ds[0].Playing {
		t.Fatalf("after play = %+v", ds)
	}
	nextDevices(t, phone)
	status(t, admin, "PUT", base+"/phone-001", report(nil, true, 500), 204)
	quiet(t, laptop)
	status(t, admin, "PATCH", base+"/phone-001", map[string]string{"name": "Kitchen"}, 204)
	if ds := nextDevices(t, laptop); ds[0].Name != "Kitchen" {
		t.Fatalf("after rename = %+v", ds)
	}
	nextDevices(t, phone)

	cmd(map[string]any{"action": "pause"}, 202)
	if got := nextEvent(t, phone, "command"); got != `{"action":"pause"}` {
		t.Errorf("command = %s", got)
	}
	cmd(map[string]any{"action": "seek", "positionMs": 0}, 202)
	if got := nextEvent(t, phone, "command"); got != `{"action":"seek","positionMs":0}` {
		t.Errorf("seek = %s", got)
	}
	status(t, admin, "PUT", base+"/tablet-01", report(nil, false, 0), 204)
	nextDevices(t, phone)
	nextDevices(t, laptop)
	cmd(map[string]any{"action": "take", "from": "tablet-01"}, 202)
	if got := nextEvent(t, phone, "command"); got != `{"action":"take","from":"tablet-01"}` {
		t.Errorf("take = %s", got)
	}
	cmd(map[string]any{"action": "take"}, 400)
	cmd(map[string]any{"action": "take", "from": "phone-001"}, 400)
	cmd(map[string]any{"action": "take", "from": "unknown-1"}, 404)
	status(t, admin, "PUT", base+"/empty-001", map[string]any{"kind": "tablet", "tab": "tab-00003"}, 204)
	nextDevices(t, phone)
	nextDevices(t, laptop)
	cmd(map[string]any{"action": "take", "from": "empty-001"}, 404)
	cmd(map[string]any{"action": "seek"}, 400)
	cmd(map[string]any{"action": "seek", "positionMs": -1}, 400)
	cmd(map[string]any{"action": "dance"}, 400)
	status(t, admin, "POST", base+"/unknown-1/commands", map[string]any{"action": "play"}, 404)
	status(t, anna, "POST", base+"/phone-001/commands", map[string]any{"action": "play"}, 404)
	quiet(t, phone)
	quiet(t, annaCh)

	// With a second tab open only the owning one gets the command.
	other := listenTab(t, admin, srv, "phone-001", "tab-00002")
	nextDevices(t, other)
	nextDevices(t, phone)
	nextDevices(t, laptop)
	cmd(map[string]any{"action": "next"}, 202)
	if got := nextEvent(t, phone, "command"); got != `{"action":"next"}` {
		t.Errorf("next = %s", got)
	}
	quiet(t, other)
}

// Logging out ends the stream at the next keepalive, and so does deleting
// the account.
func TestPlaybackStreamEndsWithSession(t *testing.T) {
	srv, admin, anna := setupPlayback(t, 50*time.Millisecond)
	mine := listen(t, admin, srv, "phone-001")
	hers := listen(t, anna, srv, "anna-phone")
	nextDevices(t, mine)
	nextDevices(t, hers)
	ended := func(ch <-chan sseEvent) {
		t.Helper()
		select {
		case e, ok := <-ch:
			if ok {
				t.Fatalf("unexpected event %+v", e)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("stream still open")
		}
	}
	quiet(t, mine) // several keepalives with a valid session
	status(t, anna, "POST", srv.URL+"/api/auth/logout", nil, 204)
	ended(hers)
	quiet(t, mine)
	status(t, admin, "POST", srv.URL+"/api/auth/logout", nil, 204)
	ended(mine)
}

// Shutting down ends open streams at once.
func TestPlaybackStreamEndsOnShutdown(t *testing.T) {
	pool := testdb.New(t)
	ctx, cancel := context.WithCancel(context.Background())
	accounts := auth.New(pool)
	if _, err := accounts.CreateUser(ctx, "jens", "", "correct horse", auth.RoleUser); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.DiscardHandler)
	srv := httptest.NewServer(New(ctx, Deps{Auth: accounts, Playback: playback.New(pool, library.New(pool)), Log: log}).Handler())
	t.Cleanup(srv.Close)
	c := newClient(t)
	status(t, c, "POST", srv.URL+"/api/auth/login", map[string]string{"username": "jens", "password": "correct horse"}, 200)
	ch := listen(t, c, srv, "phone-001")
	nextDevices(t, ch)
	cancel()
	select {
	case _, ok := <-ch:
		if ok {
			t.Fatal("unexpected event")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("stream still open")
	}
}

func TestPlaybackOff(t *testing.T) {
	srv, _ := setup(t)
	loginAdmin(t, srv)
	status(t, client, "GET", srv.URL+"/api/playback/devices", nil, 404)
	status(t, client, "GET", srv.URL+"/api/playback/events?device=phone-001&tab=tab-00001", nil, 404)
}

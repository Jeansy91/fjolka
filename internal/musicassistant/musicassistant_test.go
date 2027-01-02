package musicassistant

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jeansy91/fjolka/internal/auth"
	"github.com/jeansy91/fjolka/internal/testdb"
)

func TestClientErrors(t *testing.T) {
	followed := false
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { followed = true }))
	defer other.Close()
	var status int
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if status == http.StatusTemporaryRedirect {
			http.Redirect(w, r, other.URL, status)
			return
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	defer srv.Close()
	c := client{url: srv.URL, token: "secret"}
	for _, tc := range []struct {
		status int
		body   string
		want   error
	}{
		{200, "null", nil},
		{200, "<html>", ErrUnreachable},
		{401, "", ErrToken},
		{403, `{"error_code":22}`, ErrRights},
		{400, `{"error_code":12,"details":"Invalid Command: x"}`, ErrUnknownCommand},
		{404, "not found", ErrUnreachable},
		{307, "", ErrUnreachable},
	} {
		status, body = tc.status, tc.body
		if err := c.call(context.Background(), "x", nil, nil); !errors.Is(err, tc.want) {
			t.Errorf("%d %q: %v", tc.status, tc.body, err)
		}
	}
	if followed {
		t.Error("followed a redirect")
	}
	status, body = 500, `{"error_code":999,"details":"boom"}`
	var api *APIError
	if err := c.call(context.Background(), "x", nil, nil); !errors.As(err, &api) || api.Details != "boom" {
		t.Errorf("err = %v", err)
	}
	// Nulls and missing fields are fine.
	status, body = 200, `[{"queue_item_id":"a","media_item":null},{}]`
	l := link{client: c, instance: "i", svc: New(nil, nil, nil, nil)}
	if got, err := l.Items(context.Background(), "p", 10, 0); err != nil || len(got) != 2 || got[0].TrackID != 0 {
		t.Errorf("items = %v %v", got, err)
	}
	status, body = 200, `{"current_index":null,"current_item":null,"elapsed_time":null,"active":null}`
	if q, err := l.Queue(context.Background(), "p"); err != nil || q.Index != -1 || !q.Active || !q.Available {
		t.Errorf("queue = %+v %v", q, err)
	}
	status, body = 200, `null`
	if p, err := l.Player(context.Background(), "p"); p != nil || err != nil {
		t.Errorf("player = %+v %v", p, err)
	}
}

func TestReencrypt(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	// First with the key kept in the database, then with an own one.
	old, err := auth.LoadKeys(ctx, pool, "", log)
	if err != nil {
		t.Fatal(err)
	}
	enc, err := old.Seal([]byte("the token"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO music_assistant (url, token_enc, key_id, fjolka_url, instance_id) VALUES ('http://ma', $1, $2, 'http://f', 'i')`, enc, old.ID()); err != nil {
		t.Fatal(err)
	}
	keys, err := auth.LoadKeys(ctx, pool, base64.StdEncoding.EncodeToString(make([]byte, 32)), log)
	if err != nil {
		t.Fatal(err)
	}
	// The old key is kept as long as the token needs it.
	if err := keys.RemoveDBKeyIfUnused(ctx, pool, log); err != nil {
		t.Fatal(err)
	}
	var stored int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM settings WHERE key = 'secret_key'`).Scan(&stored); err != nil || stored != 1 {
		t.Fatalf("stored key: %d %v", stored, err)
	}
	s := New(pool, keys, nil, log)
	if err := s.ReencryptSecrets(ctx); err != nil {
		t.Fatal(err)
	}
	r, err := s.load(ctx)
	if err != nil || r.keyID != keys.ID() {
		t.Fatalf("row = %+v %v", r, err)
	}
	if l, err := s.link(r); err != nil || l.token != "the token" {
		t.Errorf("token = %q %v", l.token, err)
	}
}

func TestLimits(t *testing.T) {
	var body string
	status := 200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	defer srv.Close()
	ctx := context.Background()
	l := link{client: client{url: srv.URL}, svc: New(nil, nil, nil, nil)}

	for _, index := range []string{"9223372036854775807", "20000", "-2"} {
		body = `{"current_index":` + index + `}`
		if q, err := l.Queue(ctx, "p"); err != nil || q.Index != -1 {
			t.Errorf("index %s: %+v %v", index, q, err)
		}
	}
	body = `[{},{},{}]`
	if got, err := l.Items(ctx, "p", 2, 0); err != nil || len(got) != 2 {
		t.Errorf("items = %d %v", len(got), err)
	}
	one := `{"player_id":"x","type":"player","available":true}`
	body = "[" + strings.Repeat(one+",", maxPlayers+5) + one + "]"
	if got, err := l.Players(ctx, true); err != nil || len(got) != maxPlayers {
		t.Errorf("players = %d %v", len(got), err)
	}
	// Bigger than a command's answer may be, fine for a list.
	body = "[" + strings.Repeat(" ", maxResponse) + "]"
	if err := l.Play(ctx, "p"); !errors.Is(err, ErrUnreachable) {
		t.Errorf("command: %v", err)
	}
	if _, err := l.Players(ctx, true); err != nil {
		t.Errorf("list: %v", err)
	}
	long := strings.Repeat("ä", 5000)
	status, body = 500, `{"error_code":999,"details":"`+long+`"}`
	var api *APIError
	if err := l.Play(ctx, "p"); !errors.As(err, &api) || len([]rune(api.Details)) != maxDetail+1 {
		t.Errorf("details: %v", err)
	}
	var e *Error
	if !errors.As(fail(CodeSource, long), &e) || len([]rune(e.Detail)) != maxDetail+1 {
		t.Errorf("detail = %d", len(e.Detail))
	}
}

package musicbrainz

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestMemory(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch {
		case r.URL.Path == "/ws/2/release/gone":
			http.NotFound(w, r)
		case r.URL.Query().Get("query") == "nothing":
			_, _ = w.Write([]byte(`{"count":0,"artists":[]}`))
		default:
			_, _ = w.Write([]byte(`{"count":1,"artists":[{"name":"ASP"}]}`))
		}
	}))
	defer srv.Close()
	c := New(Options{BaseURL: srv.URL})
	m := &Memory{}
	ctx := Remember(context.Background(), m)
	check := func(what string, want int32, f func()) {
		t.Helper()
		calls.Store(0)
		f()
		f()
		if got := calls.Load(); got != want {
			t.Errorf("%s: %d requests, want %d", what, got, want)
		}
	}
	search := func(ctx context.Context, q string) func() {
		return func() {
			found, err := c.SearchArtists(ctx, q, 1)
			if err != nil || q != "nothing" && (len(found) != 1 || found[0].Name != "ASP") {
				t.Fatalf("%+v %v", found, err)
			}
			if len(found) > 0 {
				found[0].Name = "changed" // the next hit is a copy of its own
			}
		}
	}
	check("found", 1, search(ctx, "asp"))
	check("nothing found", 2, search(ctx, "nothing"))
	check("not found", 1, func() {
		if _, err := c.Release(ctx, "gone"); !errors.Is(err, ErrNotFound) {
			t.Fatal(err)
		}
	})
	check("without a memory", 2, search(context.Background(), "asp"))
	if m.Len() != 2 {
		t.Errorf("kept %d", m.Len())
	}
}

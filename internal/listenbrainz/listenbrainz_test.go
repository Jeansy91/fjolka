package listenbrainz

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

const (
	seed  = "87c5dedd-371d-4a53-9f7f-80522fb7f3cb"
	other = "a74b1b7f-71a5-4011-9441-d0b5e4122711"
	third = "8bfac288-ccc5-448d-9573-c33ea2aa5c30"
)

var rows = `{"artist_mbid":"` + seed + `","name":"Bjork","score":9999,"reference_mbid":"` + seed + `"},
	{"artist_mbid":"` + other + `","name":"Radiohead","score":300,"reference_mbid":"` + seed + `"},
	{"artist_mbid":"` + third + `","name":"Red Hot Chili Peppers","score":"1200.5","reference_mbid":"` + seed + `"},
	{"artist_mbid":"not-a-uuid","name":"Portishead","score":50},
	{"artist_mbid":"","name":"","score":5}`

func newClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return New(Options{BaseURL: srv.URL, LabsURL: srv.URL + "/labs", Interval: -1, Backoff: time.Millisecond, Version: "1.2"})
}

func TestSimilarArtistsShapes(t *testing.T) {
	shapes := map[string]string{
		"array of rows":      `[` + rows + `]`,
		"array with data":    `[{"type":"dataset","data":[` + rows + `]}]`,
		"object with data":   `{"data":[` + rows + `]}`,
		"nested data object": `[{"data":{"data":[` + rows + `]}}]`,
	}
	for name, body := range shapes {
		t.Run(name, func(t *testing.T) {
			var path, query, agent string
			c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
				path, query, agent = r.URL.Path, r.URL.RawQuery, r.UserAgent()
				_, _ = w.Write([]byte(body))
			})
			got, err := c.SimilarArtists(context.Background(), seed)
			if err != nil {
				t.Fatal(err)
			}
			if path != "/labs/similar-artists/json" || agent != "Fjolka/1.2 ( https://github.com/Jeansy91/fjolka )" {
				t.Errorf("request: %s %s", path, agent)
			}
			if want := "algorithm=" + SimilarAlgorithm + "&artist_mbids=" + seed; query != want {
				t.Errorf("query %q", query)
			}
			// The seed itself is dropped, rows without identity too; best first.
			if len(got) != 3 || got[0].Name != "Red Hot Chili Peppers" || got[0].Score != 1200.5 ||
				got[1].MBID != other || got[2].Name != "Portishead" || got[2].MBID != "" {
				t.Errorf("got %+v", got)
			}
		})
	}
}

// realLabsAnswer is a response of the labs API as seen in the wild: a plain
// array of rows with extra fields (comment, type, gender). The scores are
// session co-occurrence counts and skew towards very popular artists
// (Radiohead gives Nirvana, Coldplay, the Beatles), which is why the merge of
// the similarity sources must not trust them alone.
const realLabsAnswer = `[{"artist_mbid": "5b11f4ce-a62d-471e-81fc-a69a8278c7da", "name": "Nirvana", "comment": "1980s\u20131990s US grunge band", "type": "Group", "gender": null, "score": 11782, "reference_mbid": "a74b1b7f-71a5-4011-9441-d0b5e4122711"}, {"artist_mbid": "8bfac288-ccc5-448d-9573-c33ea2aa5c30", "name": "Red Hot Chili Peppers", "comment": "", "type": "Group", "gender": null, "score": 11140, "reference_mbid": "a74b1b7f-71a5-4011-9441-d0b5e4122711"}]`

func TestSimilarArtistsRealAnswer(t *testing.T) {
	c := newClient(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(realLabsAnswer)) })
	got, err := c.SimilarArtists(context.Background(), other)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Name != "Nirvana" || got[0].MBID != "5b11f4ce-a62d-471e-81fc-a69a8278c7da" ||
		got[0].Score != 11782 || got[1].Name != "Red Hot Chili Peppers" || got[1].Score != 11140 {
		t.Errorf("got %+v", got)
	}
}

func TestSimilarArtistsEmptyAndUnknown(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		body   string
	}{
		"empty array": {200, `[]`}, "no content": {204, ``}, "not found": {404, `{}`}, "null": {200, `null`},
		"header only": {200, `[{"type":"dataset","data":[]}]`},
	} {
		t.Run(name, func(t *testing.T) {
			c := newClient(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			})
			got, err := c.SimilarArtists(context.Background(), seed)
			if err != nil || len(got) != 0 {
				t.Errorf("got %v, %v", got, err)
			}
		})
	}
	c := newClient(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`"nope"`)) })
	if _, err := c.SimilarArtists(context.Background(), seed); err == nil {
		t.Error("garbage should be an error")
	}
}

func TestTopRecordings(t *testing.T) {
	var path, auth string
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		path, auth = r.URL.Path, r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`[{"artist_mbids":["` + seed + `"],"artist_name":"Björk","recording_mbid":"` + other + `",
			"recording_name":"Army of Me","release_mbid":"` + third + `","release_name":"Post","length":234000,
			"total_listen_count":123456,"total_user_count":7890,
			"artists":[{"artist_credit_name":"Björk","artist_mbid":"` + seed + `","join_phrase":""}],
			"release_color":{"blue":120,"green":80,"red":200},"tags":["art pop","electronic"]},
			{"artist_mbids":["` + seed + `"],"recording_mbid":"` + third + `","recording_name":"Hyperballad","release_color":null,"tags":[],
			"total_listen_count":99,"total_user_count":9}]`))
	})
	c.token = "secret"
	got, err := c.TopRecordingsForArtist(context.Background(), seed)
	if err != nil {
		t.Fatal(err)
	}
	if path != "/1/popularity/top-recordings-for-artist/"+seed || auth != "Token secret" {
		t.Errorf("request: %s %q", path, auth)
	}
	if len(got) != 2 || got[1].Name != "Hyperballad" || got[0].MBID != other || got[0].Name != "Army of Me" || got[0].Listens != 123456 || got[0].Listeners != 7890 || got[0].Length != 234000 {
		t.Errorf("got %+v", got)
	}

	c = newClient(t, func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })
	if got, err := c.TopRecordingsForArtist(context.Background(), seed); err != nil || len(got) != 0 {
		t.Errorf("unknown artist: %v %v", got, err)
	}
}

func TestRetryAndErrors(t *testing.T) {
	var n atomic.Int32
	c := newClient(t, func(w http.ResponseWriter, _ *http.Request) {
		switch n.Add(1) {
		case 1:
			w.Header().Set("X-RateLimit-Reset-In", "0")
			w.WriteHeader(http.StatusTooManyRequests)
		case 2:
			w.WriteHeader(http.StatusBadGateway)
		default:
			_, _ = w.Write([]byte(`[]`))
		}
	})
	if _, err := c.TopRecordingsForArtist(context.Background(), seed); err != nil || n.Load() != 3 {
		t.Errorf("retries: %v after %d requests", err, n.Load())
	}

	n.Store(0)
	c = newClient(t, func(w http.ResponseWriter, _ *http.Request) { n.Add(1); w.WriteHeader(http.StatusServiceUnavailable) })
	c.retries = 2
	if _, err := c.TopRecordingsForArtist(context.Background(), seed); !errors.Is(err, ErrUnavailable) || n.Load() != 3 {
		t.Errorf("exhausted: %v after %d requests", err, n.Load())
	}

	n.Store(0)
	c = newClient(t, func(w http.ResponseWriter, _ *http.Request) { n.Add(1); w.WriteHeader(http.StatusBadRequest) })
	if _, err := c.TopRecordingsForArtist(context.Background(), seed); err == nil || errors.Is(err, ErrUnavailable) || n.Load() != 1 {
		t.Errorf("bad request: %v after %d requests", err, n.Load())
	}
}

func TestRetryHintAndPacing(t *testing.T) {
	h := http.Header{"X-Ratelimit-Reset-In": {"3"}}
	if d := retryHint(h); d != 3*time.Second {
		t.Errorf("reset-in: %v", d)
	}
	if d := retryHint(http.Header{"Retry-After": {"7"}}); d != 7*time.Second {
		t.Errorf("retry-after: %v", d)
	}

	c := New(Options{Interval: 30 * time.Millisecond})
	start := time.Now()
	for range 3 {
		if err := c.pace(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if d := time.Since(start); d < 55*time.Millisecond {
		t.Errorf("three requests took only %v", d)
	}
	if c := New(Options{}); c.interval != time.Second || c.base != DefaultURL || c.labs != DefaultLabsURL {
		t.Errorf("defaults: %+v", c)
	}
}

func TestNoTokenNoHeader(t *testing.T) {
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		if _, ok := r.Header["Authorization"]; ok {
			t.Error("Authorization sent without a token")
		}
		_, _ = w.Write([]byte(`[]`))
	})
	_, _ = c.TopRecordingsForArtist(context.Background(), seed)
}

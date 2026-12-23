package listenbrainz

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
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

func TestRecordingPopularity(t *testing.T) {
	var method, path, auth, ctype, body string
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		method, path, auth, ctype, body = r.Method, r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("Content-Type"), string(b)
		_, _ = w.Write([]byte(`[{"recording_mbid":"` + other + `","total_listen_count":3272,"total_user_count":788},
			{"recording_mbid":"` + third + `","total_listen_count":null,"total_user_count":null}]`))
	})
	got, err := c.RecordingPopularity(context.Background(), []string{other, third})
	if err != nil {
		t.Fatal(err)
	}
	if method != http.MethodPost || path != "/1/popularity/recording" || auth != "" || ctype != "application/json" {
		t.Errorf("request: %s %s %q %q", method, path, auth, ctype)
	}
	if want := `{"recording_mbids":["` + other + `","` + third + `"]}`; body != want {
		t.Errorf("body %s", body)
	}
	if len(got) != 1 || got[0] != (Recording{MBID: other, Listens: 3272, Listeners: 788}) {
		t.Errorf("got %+v", got)
	}

	c.token = "secret"
	if _, err := c.RecordingPopularity(context.Background(), []string{other}); err != nil || auth != "Token secret" {
		t.Errorf("with token: %q %v", auth, err)
	}

	c = newClient(t, func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) })
	if got, err := c.RecordingPopularity(context.Background(), []string{other}); err != nil || len(got) != 0 {
		t.Errorf("not found: %v %v", got, err)
	}
}

func TestRecordingPopularityBatches(t *testing.T) {
	var sizes []int
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			MBIDs []string `json:"recording_mbids"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		sizes = append(sizes, len(req.MBIDs))
		_, _ = fmt.Fprintf(w, `[{"recording_mbid":%q,"total_listen_count":1,"total_user_count":1}]`, req.MBIDs[0])
	})
	if got, err := c.RecordingPopularity(context.Background(), nil); err != nil || len(got) != 0 || len(sizes) != 0 {
		t.Errorf("empty input: %v %v after %d requests", got, err, len(sizes))
	}
	mbids := make([]string, 1001)
	for i := range mbids {
		mbids[i] = fmt.Sprintf("00000000-0000-4000-8000-%012d", i)
	}
	got, err := c.RecordingPopularity(context.Background(), mbids)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(sizes, []int{500, 500, 1}) || len(got) != 3 || got[1].MBID != mbids[500] || got[2].MBID != mbids[1000] {
		t.Errorf("batches %v, got %+v", sizes, got)
	}
}

func TestErrorText(t *testing.T) {
	long := strings.Repeat("x", 500)
	for name, tc := range map[string]struct {
		status       int
		body, want   string
		unauthorized bool
	}{
		"unauthorized": {401, `{"code":401,"error":"you need to provide an Auth token for this endpoint"}`, "you need to provide an Auth token", true},
		"forbidden":    {403, `<html>`, "403 Forbidden", true},
		"bad request":  {400, `{"error":"bad MBID"}`, "bad MBID", false},
		"long":         {400, `{"error":"` + long + `"}`, long[:maxErrorMessage] + "...", false},
		"echoed token": {401, `{"error":"invalid token secret"}`, "invalid token ***", true},
	} {
		t.Run(name, func(t *testing.T) {
			c := newClient(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			})
			c.token = "secret"
			_, err := c.RecordingPopularity(context.Background(), []string{other})
			if err == nil || errors.Is(err, ErrUnauthorized) != tc.unauthorized {
				t.Fatalf("got %v", err)
			}
			msg := err.Error()
			host := strings.TrimPrefix(c.base, "http://")
			if !strings.Contains(msg, host+"/1/popularity/recording") || !strings.Contains(msg, tc.want) ||
				strings.Contains(msg, "secret") || strings.Contains(msg, long[:maxErrorMessage+1]) {
				t.Errorf("message: %s", msg)
			}
		})
	}

	// The query is left out.
	c := newClient(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) })
	_, err := c.SimilarArtists(context.Background(), seed)
	if !errors.Is(err, ErrUnauthorized) || !strings.Contains(err.Error(), "/labs/similar-artists/json") || strings.Contains(err.Error(), seed) {
		t.Errorf("similar artists: %v", err)
	}
}

func TestRetryAndErrors(t *testing.T) {
	var n atomic.Int32
	var bodies []string
	c := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		bodies = append(bodies, string(body))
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
	if _, err := c.RecordingPopularity(context.Background(), []string{other}); err != nil || n.Load() != 3 {
		t.Errorf("retries: %v after %d requests", err, n.Load())
	}
	want := `{"recording_mbids":["` + other + `"]}`
	if !slices.Equal(bodies, []string{want, want, want}) {
		t.Errorf("bodies: %q", bodies)
	}

	n.Store(0)
	c = newClient(t, func(w http.ResponseWriter, _ *http.Request) { n.Add(1); w.WriteHeader(http.StatusServiceUnavailable) })
	c.retries = 2
	if _, err := c.RecordingPopularity(context.Background(), []string{other}); !errors.Is(err, ErrUnavailable) || n.Load() != 3 {
		t.Errorf("exhausted: %v after %d requests", err, n.Load())
	}

	n.Store(0)
	c = newClient(t, func(w http.ResponseWriter, _ *http.Request) { n.Add(1); w.WriteHeader(http.StatusBadRequest) })
	if _, err := c.RecordingPopularity(context.Background(), []string{other}); err == nil || errors.Is(err, ErrUnavailable) || n.Load() != 1 {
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
		if err := c.pacer.Wait(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if d := time.Since(start); d < 55*time.Millisecond {
		t.Errorf("three requests took only %v", d)
	}
	if c := New(Options{}); c.pacer.Interval != time.Second || c.base != DefaultURL || c.labs != DefaultLabsURL {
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
	_, _ = c.RecordingPopularity(context.Background(), []string{other})
}

package similarity

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/lastfm"
	"github.com/jeansy91/fjolka/internal/listenbrainz"
	"github.com/jeansy91/fjolka/internal/settings"
	"github.com/jeansy91/fjolka/internal/testdb"
	"github.com/jeansy91/fjolka/internal/textnorm"
)

const (
	mbBjork     = "87c5dedd-371d-4a53-9f7f-80522fb7f3cb"
	mbRadiohead = "a74b1b7f-71a5-4011-9441-d0b5e4122711"
	mbSigurRos  = "f6f2326f-6b25-4170-b89d-e235b25508e8"
	mbMum       = "5b7c3bdf-0d0b-4f3f-8bc2-8f4f5f1a8f6f"
	mbArmy      = "c3e7e1b4-2b7a-4c5e-9a0e-6f1b5e5d9a11"
	mbKarma     = "d4f8f2c5-3c8b-4d6f-8b1f-7a2c6f6e0b22"
	lfKey       = "lastfm-secret"
)

// fakes plays ListenBrainz (API and labs) and Last.fm on one server.
type fakes struct {
	*httptest.Server
	mu sync.Mutex
	// hits counts requests by service ("lb-similar", "lb-pop", "lf-artist", "lf-track").
	hits map[string]int
	// similar is the labs answer by seed MBID; missing means 404.
	similar map[string]string
	// pop holds listens and listeners by recording MBID; missing means null counts.
	pop map[string][2]int
	// popStatus, if set, is what the popularity endpoint answers with.
	popStatus int
	// popAsked collects the recording MBIDs of each popularity request.
	popAsked [][]string
	// lbFail makes ListenBrainz answer 400 for this seed MBID.
	lbFail map[string]bool
	// lfArtists is the Last.fm artist.getSimilar answer by artist name (or MBID).
	lfArtists map[string]string
	// lfTracks is the track.getSimilar answer by "artist|track".
	lfTracks map[string]string
	// keys collects the api_key values seen.
	keys map[string]bool
	// mbGenres is the MusicBrainz artist answer by MBID; missing means 404.
	mbGenres map[string]string
	// mbFail makes MusicBrainz answer 500 for this MBID.
	mbFail map[string]bool
	// lfTags is the Last.fm artist.getTopTags answer by artist name (or MBID).
	lfTags map[string]string
}

func (f *fakes) count(k string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hits[k]
}

func (f *fakes) total() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, v := range f.hits {
		n += v
	}
	return n
}

func newFakes(t *testing.T) *fakes {
	f := &fakes{hits: map[string]int{}, similar: map[string]string{}, pop: map[string][2]int{}, lbFail: map[string]bool{},
		lfArtists: map[string]string{}, lfTracks: map[string]string{}, keys: map[string]bool{},
		mbGenres: map[string]string{}, mbFail: map[string]bool{}, lfTags: map[string]string{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/labs/similar-artists/json", func(w http.ResponseWriter, r *http.Request) {
		seed := r.URL.Query().Get("artist_mbids")
		f.mu.Lock()
		f.hits["lb-similar"]++
		body, ok, fail := f.similar[seed], false, f.lbFail[seed]
		_, ok = f.similar[seed]
		f.mu.Unlock()
		switch {
		case fail:
			w.WriteHeader(http.StatusBadRequest)
		case !ok:
			http.NotFound(w, r)
		default:
			_, _ = io.WriteString(w, body)
		}
	})
	mux.HandleFunc("POST /lb/1/popularity/recording", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			MBIDs []string `json:"recording_mbids"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		f.hits["lb-pop"]++
		f.popAsked = append(f.popAsked, req.MBIDs)
		if f.popStatus != 0 {
			w.WriteHeader(f.popStatus)
			return
		}
		out := []map[string]any{}
		for _, id := range req.MBIDs {
			row := map[string]any{"recording_mbid": id, "total_listen_count": nil, "total_user_count": nil}
			if c, ok := f.pop[id]; ok {
				row["total_listen_count"], row["total_user_count"] = c[0], c[1]
			}
			out = append(out, row)
		}
		_ = json.NewEncoder(w).Encode(out)
	})
	mux.HandleFunc("/mb/ws/2/artist/", func(w http.ResponseWriter, r *http.Request) {
		mbid := strings.TrimPrefix(r.URL.Path, "/mb/ws/2/artist/")
		f.mu.Lock()
		f.hits["mb-genres"]++
		body, ok := f.mbGenres[mbid]
		fail := f.mbFail[mbid]
		f.mu.Unlock()
		switch {
		case fail:
			w.WriteHeader(http.StatusInternalServerError)
		case !ok:
			http.NotFound(w, r)
		default:
			_, _ = io.WriteString(w, body)
		}
	})
	mux.HandleFunc("/lf/", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		f.mu.Lock()
		f.keys[q.Get("api_key")] = true
		var body string
		var ok bool
		switch q.Get("method") {
		case "artist.getsimilar":
			f.hits["lf-artist"]++
			ref := q.Get("artist")
			if m := q.Get("mbid"); m != "" {
				ref = m
			}
			body, ok = f.lfArtists[ref]
		case "artist.gettoptags":
			f.hits["lf-tags"]++
			ref := q.Get("artist")
			if m := q.Get("mbid"); m != "" {
				ref = m
			}
			body, ok = f.lfTags[ref]
		case "track.getsimilar":
			f.hits["lf-track"]++
			body, ok = f.lfTracks[q.Get("artist")+"|"+q.Get("track")]
		}
		f.mu.Unlock()
		if q.Get("api_key") != lfKey {
			_, _ = io.WriteString(w, `{"error":10,"message":"Invalid API key"}`)
			return
		}
		if !ok {
			_, _ = io.WriteString(w, `{"error":6,"message":"not found"}`)
			return
		}
		_, _ = io.WriteString(w, body)
	})
	f.Server = httptest.NewServer(mux)
	t.Cleanup(f.Close)
	return f
}

type env struct {
	*fakes
	pool *pgxpool.Pool
	svc  *Service
}

func newEnv(t *testing.T, key string, online bool) *env {
	t.Helper()
	pool := testdb.New(t)
	f := newFakes(t)
	svc := New(Options{
		Pool: pool, Online: online, LastfmKey: key, Settings: settings.New(pool),
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		ListenBrainz: listenbrainz.New(listenbrainz.Options{BaseURL: f.URL + "/lb", LabsURL: f.URL + "/labs", Interval: -1,
			Backoff: time.Millisecond, Retries: 1, Version: "test"}),
		Lastfm: lastfm.New(lastfm.Options{BaseURL: f.URL + "/lf/", Interval: -1, Backoff: time.Millisecond, Retries: 1, Version: "test"}),
	})
	return &env{fakes: f, pool: pool, svc: svc}
}

// artist inserts an artist with one album; mbid may be empty.
func (e *env) artist(t *testing.T, name, mbid string) int64 {
	t.Helper()
	var id int64
	key := textnorm.Fold(name)
	if err := e.pool.QueryRow(context.Background(), `
		INSERT INTO artists (name, name_key, sort_key, search_key, mbid) VALUES ($1, $2, $2, $2, nullif($3, '')::uuid)
		RETURNING id`, name, key, mbid).Scan(&id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(context.Background(),
		`INSERT INTO albums (title, artist_id, album_key, sort_key, search_key) VALUES ($1, $2, $1, $1, $1)`, name+" album", id); err != nil {
		t.Fatal(err)
	}
	return id
}

// track inserts a track on the artist's album; mbid may be empty.
func (e *env) track(t *testing.T, artistID int64, title, mbid string) int64 {
	t.Helper()
	var id int64
	if err := e.pool.QueryRow(context.Background(), `
		INSERT INTO tracks (path, size, mtime_us, title, album_id, artist_id, format, search_key, mbid)
		VALUES ($1, 1, 1, $2, (SELECT id FROM albums WHERE artist_id = $3 LIMIT 1), $3, 'mp3', $2, nullif($4, '')::uuid)
		RETURNING id`, fmt.Sprintf("/music/%d/%s.mp3", artistID, title), title, artistID, mbid).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func (e *env) user(t *testing.T, name string) int64 {
	t.Helper()
	var id int64
	if err := e.pool.QueryRow(context.Background(), `
		INSERT INTO users (username, username_key, display_name, password_hash, role) VALUES ($1, $1, $1, 'x', 'user') RETURNING id`, name).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

// play records a play of the track, minutes after a fixed start.
func (e *env) play(t *testing.T, user, track int64, minute int, skipped bool) {
	t.Helper()
	if _, err := e.pool.Exec(context.Background(), `
		INSERT INTO plays (user_id, track_id, title, artist, album, started_at, played_ms, duration_ms, skipped)
		VALUES ($1, $2, 't', 'a', 'b', timestamptz '2025-01-01 10:00:00+00' + make_interval(mins => $3), 1000, 1000, $4)`,
		user, track, minute, skipped); err != nil {
		t.Fatal(err)
	}
}

type simRow struct {
	Key, Name string
	Mbid      string
	ArtistID  *int64
	Score     float64
}

func (e *env) rows(t *testing.T, artist int64, source string) map[string]simRow {
	t.Helper()
	rows, err := e.pool.Query(context.Background(), `
		SELECT similar_key, similar_name, coalesce(similar_mbid::text, ''), similar_artist_id, score
		  FROM artist_similarity WHERE artist_id = $1 AND source = $2`, artist, source)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]simRow{}
	for rows.Next() {
		var r simRow
		if err := rows.Scan(&r.Key, &r.Name, &r.Mbid, &r.ArtistID, &r.Score); err != nil {
			t.Fatal(err)
		}
		out[r.Name] = r
	}
	return out
}

func near(a, b float64) bool { d := a - b; return d < 1e-4 && d > -1e-4 }

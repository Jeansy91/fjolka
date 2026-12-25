package playlistimport

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/acquisition"
	"github.com/jeansy91/fjolka/internal/library"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
	"github.com/jeansy91/fjolka/internal/playlists"
	"github.com/jeansy91/fjolka/internal/testdb"
	"github.com/jeansy91/fjolka/internal/textnorm"
)

// mbStub answers the MusicBrainz recording search from a table: the first
// entry whose key occurs in the query wins; nothing found is an empty answer.
type mbStub struct {
	mu      sync.Mutex
	answers []mbAnswer
	queries []string
	status  int // when not 0, every answer has this status
}

type mbAnswer struct{ contains, body string }

func (m *mbStub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	q := r.URL.Query().Get("query")
	m.queries = append(m.queries, q)
	if m.status != 0 {
		w.WriteHeader(m.status)
		return
	}
	for _, a := range m.answers {
		if strings.Contains(q, a.contains) {
			_, _ = w.Write([]byte(a.body))
			return
		}
	}
	_, _ = w.Write([]byte(`{"count":0,"recordings":[]}`))
}

func (m *mbStub) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.queries)
}

// recording builds a search hit of a recording on the releases given as
// "group-mbid|album title|disambiguation|type|date".
func recording(id, title, artist string, lengthMs int, releases ...string) string {
	var rels []string
	for i, r := range releases {
		p := strings.Split(r, "|")
		rels = append(rels, fmt.Sprintf(`{"id":"00000000-0000-4000-8000-%012d","title":%q,"status":"Official","date":%q,"disambiguation":%q,
			"release-group":{"id":%q,"title":%q,"primary-type":%q,"first-release-date":%q}}`, i+1, p[1], p[4], p[2], p[0], p[1], p[3], p[4]))
	}
	return fmt.Sprintf(`{"id":%q,"score":100,"title":%q,"length":%d,
		"artist-credit":[{"name":%q,"artist":{"id":"aaaaaaaa-0000-4000-8000-000000000001","name":%q}}],"releases":[%s]}`,
		id, title, lengthMs, artist, artist, strings.Join(rels, ","))
}

func recordings(items ...string) string {
	return `{"count":` + fmt.Sprint(len(items)) + `,"recordings":[` + strings.Join(items, ",") + `]}`
}

// fakeAcq is the acquisition service as the import sees it.
type fakeAcq struct {
	pool   *pgxpool.Pool
	mu     sync.Mutex
	can    map[int64]bool
	queued []acquisition.Album
	users  []int64
	// retried are the albums of every RetryAlbums call.
	retried [][]string
}

func (f *fakeAcq) RetryAlbums(_ context.Context, mbids []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.retried = append(f.retried, mbids)
	return nil
}

func (f *fakeAcq) CanFetch(_ context.Context, id int64) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.can[id], nil
}

func (f *fakeAcq) QueueAlbums(ctx context.Context, userID int64, albums []acquisition.Album) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, a := range albums {
		tag, err := f.pool.Exec(ctx, `
			INSERT INTO wanted_albums (release_group_mbid, title, artist_name, requested_by, source) VALUES ($1, $2, $3, $4, 'playlist')
			ON CONFLICT DO NOTHING`, a.MBID, a.Title, a.Artist, userID)
		if err != nil {
			return nil, err
		}
		if tag.RowsAffected() > 0 {
			f.queued = append(f.queued, a)
			f.users = append(f.users, userID)
		}
		out = append(out, a.MBID)
	}
	return out, nil
}

func (f *fakeAcq) queuedTitles() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, a := range f.queued {
		out = append(out, a.Title)
	}
	return out
}

// tProvider is a service whose list the test controls.
type tProvider struct {
	mu  sync.Mutex
	src Source
	err error
}

func (p *tProvider) ID() string      { return "fake" }
func (p *tProvider) Name() string    { return "Fake" }
func (p *tProvider) Example() string { return "fake:list" }
func (p *tProvider) Parse(raw string) (string, bool) {
	return strings.CutPrefix(raw, "fake:")
}
func (p *tProvider) Fetch(context.Context, string) (Source, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.src, p.err
}
func (p *tProvider) set(src Source, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.src, p.err = src, err
}

type env struct {
	t     *testing.T
	pool  *pgxpool.Pool
	svc   *Service
	pl    *playlists.Store
	mb    *mbStub
	acq   *fakeAcq
	prov  *tProvider
	clock *time.Time
	anna  int64
	bob   int64
	seq   int
}

func newEnv(t *testing.T) *env {
	t.Helper()
	pool := testdb.New(t)
	e := &env{t: t, pool: pool, mb: &mbStub{}, acq: &fakeAcq{pool: pool, can: map[int64]bool{}}, prov: &tProvider{}}
	srv := httptest.NewServer(e.mb)
	t.Cleanup(srv.Close)
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	e.clock = &now
	e.pl = playlists.New(pool, library.New(pool))
	reg := DefaultRegistry(ProviderOptions{})
	reg.Register(e.prov)
	e.svc = New(Options{
		Pool: pool, Playlists: e.pl, MB: musicbrainz.New(musicbrainz.Options{BaseURL: srv.URL, Retries: 1, Backoff: time.Millisecond}),
		Acquisition: e.acq, Registry: reg, Online: true, Now: func() time.Time { return *e.clock }, DeepEvery: -1,
	})
	e.anna = e.user("anna")
	e.bob = e.user("bob")
	return e
}

func (e *env) user(name string) int64 {
	e.t.Helper()
	var id int64
	if err := e.pool.QueryRow(context.Background(), `INSERT INTO users (username, username_key, display_name, password_hash, role) VALUES ($1, $1, $1, 'x', 'user') RETURNING id`, name).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	return id
}

// song puts a song in the library: its album (release group group, may be "") and recording mbid (may be "").
func (e *env) song(artist, title, album string, durationMs int, group, mbid string) int64 {
	e.t.Helper()
	ctx := context.Background()
	e.seq++
	var arID, alID, id int64
	key := textnorm.Fold(artist)
	if err := e.pool.QueryRow(ctx, `
		INSERT INTO artists (name, name_key, sort_key, search_key) VALUES ($1, $2, $2, $2)
		ON CONFLICT (name_key) DO UPDATE SET name = excluded.name RETURNING id`, artist, key).Scan(&arID); err != nil {
		e.t.Fatal(err)
	}
	albumKey := key + "\x1f" + textnorm.Fold(album) + "\x1f" + group
	if err := e.pool.QueryRow(ctx, `
		INSERT INTO albums (title, artist_id, album_key, sort_key, search_key, release_group_mbid) VALUES ($1, $2, $3, $1, $1, nullif($4, '')::uuid)
		ON CONFLICT (album_key) DO UPDATE SET title = excluded.title RETURNING id`, album, arID, albumKey, group).Scan(&alID); err != nil {
		e.t.Fatal(err)
	}
	if err := e.pool.QueryRow(ctx, `
		INSERT INTO tracks (path, size, mtime_us, title, album_id, artist_id, duration_ms, format, mbid, search_key)
		VALUES ($1, 1, 1, $2, $3, $4, $5, 'flac', nullif($6, '')::uuid, $7) RETURNING id`,
		fmt.Sprintf("/music/%d.flac", e.seq), title, alID, arID, durationMs, mbid, textnorm.Fold(title+" "+artist+" "+album)).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	return id
}

func (e *env) songs(playlistID int64) []int64 {
	e.t.Helper()
	ids, err := e.pl.SongIDs(context.Background(), playlistID)
	if err != nil {
		e.t.Fatal(err)
	}
	return ids
}

func (e *env) titlesOf(ids []int64) []string {
	e.t.Helper()
	var out []string
	for _, id := range ids {
		var title string
		if err := e.pool.QueryRow(context.Background(), `SELECT title FROM tracks WHERE id = $1`, id).Scan(&title); err != nil {
			e.t.Fatal(err)
		}
		out = append(out, title)
	}
	return out
}

func (e *env) statuses(importID int64) []string {
	e.t.Helper()
	page, err := e.svc.Tracks(context.Background(), e.owner(importID), importID, "", 1000, 0)
	if err != nil {
		e.t.Fatal(err)
	}
	var out []string
	for _, tr := range page.Items {
		out = append(out, tr.Status)
	}
	return out
}

func (e *env) owner(importID int64) int64 {
	var u int64
	if err := e.pool.QueryRow(context.Background(), `SELECT user_id FROM playlist_imports WHERE id = $1`, importID).Scan(&u); err != nil {
		e.t.Fatal(err)
	}
	return u
}

// run does rounds of the background job until nothing is pending (or fails).
func (e *env) run() {
	e.t.Helper()
	for i := 0; i < 50; i++ {
		e.svc.RunOnce(context.Background())
		var n int
		if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM playlist_import_tracks WHERE status = 'pending'`).Scan(&n); err != nil {
			e.t.Fatal(err)
		}
		if n == 0 {
			return
		}
	}
	e.t.Fatal("lookups did not finish")
}

func (e *env) create(user int64, src Source, o CreateOptions) Import {
	e.t.Helper()
	e.prov.set(src, nil)
	imp, err := e.svc.Create(context.Background(), user, "fake:list", o)
	if err != nil {
		e.t.Fatal(err)
	}
	return imp
}

func st(title, artist string, durSec int) SourceTrack {
	return SourceTrack{Title: title, Artists: []string{artist}, DurationMs: durSec * 1000, ExternalID: textnorm.SongKey(title)}
}

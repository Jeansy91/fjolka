package acquisition

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/library"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
	"github.com/jeansy91/fjolka/internal/settings"
	"github.com/jeansy91/fjolka/internal/testdb"
)

const (
	radiohead = "a74b1b7f-71a5-4011-9441-d0b5e4122711"
	okc       = "b1392450-e666-3926-a536-22c65f834433" // OK Computer
	kidA      = "c1392450-e666-3926-a536-22c65f834433"
	amnesiac  = "d1392450-e666-3926-a536-22c65f834433"
	creep     = "e1392450-e666-3926-a536-22c65f834433" // single
	liveAlb   = "f1392450-e666-3926-a536-22c65f834433" // album + Live
	ep        = "01392450-e666-3926-a536-22c65f834433"
	undated   = "02392450-e666-3926-a536-22c65f834433"
)

// fakeMB answers like MusicBrainz for one artist with seven release groups.
type fakeMB struct {
	*httptest.Server
	mu      sync.Mutex
	calls   map[string]int
	queries []string
	down    bool
	// extra are release groups the browse of Radiohead lists besides the seven.
	extra []string
	// releases are the releases, with tracks, of release groups.
	releases map[string][]string
}

func (f *fakeMB) count(key string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls[key]
}

// addGroup makes MusicBrainz list one more release group of Radiohead.
func (f *fakeMB) addGroup(id, title, primary, secondary, date string) {
	f.mu.Lock()
	f.extra = append(f.extra, group(id, title, primary, secondary, date))
	f.mu.Unlock()
}

func (f *fakeMB) setDown(v bool) {
	f.mu.Lock()
	f.down = v
	f.mu.Unlock()
}

func credit() string {
	return `"artist-credit":[{"name":"Radiohead","joinphrase":"","artist":{"id":"` + radiohead + `","name":"Radiohead"}}]`
}

func group(id, title, primary, secondary, date string) string {
	if secondary == "" {
		secondary = "[]"
	}
	return fmt.Sprintf(`{"id":%q,"title":%q,"primary-type":%q,"secondary-types":%s,"first-release-date":%q,"score":90,%s}`, id, title, primary, secondary, date, credit())
}

const (
	karma     = "11111111-aaaa-4000-8000-000000000001"
	karmaLive = "11111111-aaaa-4000-8000-000000000002"
	creepRec  = "11111111-aaaa-4000-8000-000000000003"
	loose     = "11111111-aaaa-4000-8000-000000000004"
	compil    = "21392450-e666-3926-a536-22c65f834433"
)

func rel(id, status, date, rg string) string {
	return fmt.Sprintf(`{"id":%q,"title":"x","status":%q,"date":%q,"release-group":%s}`, id, status, date, rg)
}

func rec(id, title string, length, score int, rels ...string) string {
	return fmt.Sprintf(`{"id":%q,"title":%q,"length":%d,"score":%d,%s,"releases":[%s]}`, id, title, length, score, credit(), strings.Join(rels, ","))
}

// recordings: Karma Police on a compilation (earlier) and on OK Computer; the
// same song live with a lower score; Creep on a single only; one without releases.
func recordings() []string {
	rg := func(id, title, primary, secondary string) string {
		return fmt.Sprintf(`{"id":%q,"title":%q,"primary-type":%q,"secondary-types":%s}`, id, title, primary, secondary)
	}
	return []string{
		rec(karma, "Karma Police", 261000, 100,
			rel("r1", "Official", "1996-01-01", rg(compil, "Best Of", "Album", `["Compilation"]`)),
			rel("r2", "Bootleg", "1997-01-01", rg(liveAlb, "Bootleg", "Album", "[]")),
			rel("r3", "Official", "1997-06-16", rg(okc, "OK Computer", "Album", "[]")),
			rel("r4", "Official", "1997-05-21", rg(okc, "OK Computer", "Album", "[]"))),
		rec(karmaLive, "Karma Police", 250000, 90, rel("r5", "Official", "2001-11-12", rg(liveAlb, "I Might Be Wrong", "Album", `["Live"]`))),
		rec(creepRec, "Creep", 238000, 95, rel("r6", "Official", "1992-09-21", rg(creep, "Creep", "Single", "[]"))),
		rec(loose, "Untitled Jam", 0, 70),
	}
}

func newFakeMB(t *testing.T) *fakeMB {
	t.Helper()
	f := &fakeMB{calls: map[string]int{}}
	groups := []string{
		group(okc, "OK Computer", "Album", "", "1997-05-21"),
		group(kidA, "Kid A", "Album", "", "2000-10-02"),
		group(amnesiac, "Amnesiac", "Album", "", "2001-06-05"),
		group(creep, "Creep", "Single", "", "1992-09-21"),
		group(liveAlb, "I Might Be Wrong", "Album", `["Live"]`, "2001-11-12"),
		group(ep, "Airbag / How Am I Driving?", "EP", "", "1998-03-23"),
		group(undated, "Mystery Tape", "Album", "", ""),
	}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.down {
			http.Error(w, "down", http.StatusInternalServerError)
			return
		}
		q := r.URL.Query()
		switch {
		case r.URL.Path == "/ws/2/artist" && q.Get("query") != "":
			f.calls["artist-search"]++
			f.queries = append(f.queries, q.Get("query"))
			_, _ = fmt.Fprintf(w, `{"count":1,"artists":[{"id":%q,"name":"Radiohead","sort-name":"Radiohead","type":"Group","score":100,"disambiguation":"UK rock band"}]}`, radiohead)
		case r.URL.Path == "/ws/2/recording" && q.Get("query") != "":
			f.calls["recording-search"]++
			f.queries = append(f.queries, q.Get("query"))
			_, _ = fmt.Fprintf(w, `{"count":4,"recordings":[%s]}`, strings.Join(recordings(), ","))
		case r.URL.Path == "/ws/2/release-group" && q.Get("query") != "":
			f.calls["group-search"]++
			f.queries = append(f.queries, q.Get("query"))
			_, _ = fmt.Fprintf(w, `{"count":2,"release-groups":[%s,%s]}`, groups[0], groups[1])
		case r.URL.Path == "/ws/2/release-group" && q.Get("artist") == radiohead:
			f.calls["browse"]++
			all := append(append([]string{}, groups...), f.extra...)
			_, _ = fmt.Fprintf(w, `{"release-group-count":%d,"release-groups":[%s]}`, len(all), strings.Join(all, ","))
		case r.URL.Path == "/ws/2/release" && q.Get("release-group") != "":
			f.calls["releases"]++
			list := f.releases[q.Get("release-group")]
			_, _ = fmt.Fprintf(w, `{"release-count":%d,"releases":[%s]}`, len(list), strings.Join(list, ","))
		case r.URL.Path == "/ws/2/artist/"+radiohead:
			f.calls["artist"]++
			_, _ = fmt.Fprintf(w, `{"id":%q,"name":"Radiohead","sort-name":"Radiohead","type":"Group","disambiguation":"UK rock band"}`, radiohead)
		case strings.HasPrefix(r.URL.Path, "/ws/2/release-group/"):
			f.calls["group"]++
			id := strings.TrimPrefix(r.URL.Path, "/ws/2/release-group/")
			for _, g := range groups {
				if strings.Contains(g, `"`+id+`"`) {
					_, _ = w.Write([]byte(g))
					return
				}
			}
			http.NotFound(w, r)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

type env struct {
	svc   *Service
	pool  *pgxpool.Pool
	mb    *fakeMB
	admin Actor
	anna  Actor
	now   *time.Time
}

func newEnv(t *testing.T, online bool) *env {
	t.Helper()
	pool := testdb.New(t)
	f := newFakeMB(t)
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	e := &env{pool: pool, mb: f, now: &now}
	e.svc = New(Options{
		Pool: pool, Settings: settings.New(pool), MB: musicbrainz.New(musicbrainz.Options{BaseURL: f.URL, Retries: 1, Backoff: time.Millisecond}),
		Online: online, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return now },
	})
	e.admin = Actor{ID: e.user(t, "jens", "admin"), Admin: true}
	e.anna = Actor{ID: e.user(t, "anna", "user")}
	return e
}

func (e *env) user(t *testing.T, name, role string) int64 {
	t.Helper()
	var id int64
	if err := e.pool.QueryRow(context.Background(), `
		INSERT INTO users (username, username_key, display_name, password_hash, role) VALUES ($1, $1, $1, 'x', $2) RETURNING id`, name, role).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func (e *env) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := e.pool.Exec(context.Background(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

// libraryAlbum adds an artist with one album; empty IDs stay NULL.
func (e *env) libraryAlbum(t *testing.T, artist, artistMBID, title, groupMBID string) int64 {
	t.Helper()
	var arID, alID int64
	err := e.pool.QueryRow(context.Background(), `
		INSERT INTO artists (name, name_key, sort_key, search_key, mbid) VALUES ($1, $1, $1, $1, nullif($2::text, '')::uuid)
		ON CONFLICT (name_key) DO UPDATE SET name = excluded.name RETURNING id`, artist, artistMBID).Scan(&arID)
	if err != nil {
		t.Fatal(err)
	}
	err = e.pool.QueryRow(context.Background(), `
		INSERT INTO albums (title, artist_id, album_key, sort_key, search_key, release_group_mbid) VALUES ($1, $2, gen_random_uuid()::text, $1, $1, nullif($3::text, '')::uuid) RETURNING id`,
		title, arID, groupMBID).Scan(&alID)
	if err != nil {
		t.Fatal(err)
	}
	return alID
}

func statuses(albums []Album) string {
	var s []string
	for _, a := range albums {
		s = append(s, a.Title+"="+a.Status)
	}
	return strings.Join(s, ",")
}

func titles(albums []Album) string {
	var s []string
	for _, a := range albums {
		s = append(s, a.Title)
	}
	return strings.Join(s, ",")
}

func TestSearchMarksWhatIsThere(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	e.libraryAlbum(t, "Radiohead", radiohead, "OK Computer", okc)
	e.exec(t, `INSERT INTO monitored_artists (artist_mbid, name) VALUES ($1, 'Radiohead')`, radiohead)
	// Kid A is waiting for approval.
	if _, err := e.svc.CreateRequest(ctx, e.anna, KindAlbum, kidA, false); err != nil {
		t.Fatal(err)
	}

	res, err := e.svc.Search(ctx, `Radiohead: "OK" (Computer)`, SearchOptions{Limit: 8})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Artists) != 1 {
		t.Fatalf("artists: %+v", res.Artists)
	}
	a := res.Artists[0]
	if a.MBID != radiohead || a.LibraryID == nil || !a.Monitored || a.Requested || a.Disambiguation != "UK rock band" {
		t.Errorf("artist: %+v", a)
	}
	if got := statuses(res.Albums); got != "OK Computer=library,Kid A=requested" {
		t.Errorf("albums: %s", got)
	}
	if res.Albums[0].Library == nil || res.Albums[0].Year == nil || *res.Albums[0].Year != 1997 || res.Albums[0].Artist != "Radiohead" {
		t.Errorf("first album: %+v", res.Albums[0])
	}
	// Special characters are escaped, every word has to match.
	q := e.mb.queries[slices.IndexFunc(e.mb.queries, func(q string) bool { return strings.HasPrefix(q, "(artist:") && strings.Contains(q, "alias:") })]
	if !strings.Contains(q, `(artist:Radiohead\: OR alias:Radiohead\: OR sortname:Radiohead\:) AND (artist:\"OK\" `) {
		t.Errorf("query: %s", q)
	}
	// Results are cached for later requests.
	var n int
	if err := e.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM catalog_artists) + (SELECT count(*) FROM catalog_release_groups)`).Scan(&n); err != nil || n != 3 {
		t.Errorf("catalog rows: %d %v", n, err)
	}

	// An empty query asks nobody; a wanted album shows as wanted.
	before := e.mb.count("artist-search")
	if r, err := e.svc.Search(ctx, "  ", SearchOptions{Limit: 8}); err != nil || len(r.Artists) != 0 || e.mb.count("artist-search") != before {
		t.Errorf("empty search: %+v %v", r, err)
	}
	e.exec(t, `INSERT INTO wanted_albums (release_group_mbid, title) VALUES ($1, 'Kid A')`, kidA)
	res, _ = e.svc.Search(ctx, "radiohead", SearchOptions{Limit: 8})
	if got := statuses(res.Albums); got != "OK Computer=library,Kid A=wanted" {
		t.Errorf("albums: %s", got)
	}

	// MusicBrainz down (a search that was not asked before).
	e.mb.setDown(true)
	if _, err := e.svc.Search(ctx, "portishead", SearchOptions{Limit: 8}); !errors.Is(err, ErrUnavailable) {
		t.Errorf("down: %v", err)
	}
}

// A search of one kind asks MusicBrainz once, by title only.
func TestSearchOneKind(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	for _, c := range []struct{ kind, call, query string }{
		{library.SearchArtists, "artist-search", "(artist:ok OR alias:ok OR sortname:ok)"},
		{library.SearchAlbums, "group-search", "(releasegroup:ok)"},
		{library.SearchTracks, "recording-search", "(recording:ok)"},
	} {
		before := len(e.mb.queries)
		res, err := e.svc.Search(ctx, "ok", SearchOptions{Limit: 8, Kind: c.kind})
		if err != nil {
			t.Fatal(err)
		}
		if got := e.mb.queries[before:]; len(got) != 1 || got[0] != c.query || e.mb.count(c.call) != 1 {
			t.Errorf("%s: queries %q", c.kind, got)
		}
		if res.Artists == nil || res.Albums == nil || res.Songs == nil ||
			(len(res.Artists) > 0) != (c.kind == library.SearchArtists) ||
			(len(res.Albums) > 0) != (c.kind == library.SearchAlbums) ||
			(len(res.Songs) > 0) != (c.kind == library.SearchTracks) {
			t.Errorf("%s: %+v", c.kind, res)
		}
	}
}

func TestSearchOffline(t *testing.T) {
	e := newEnv(t, false)
	if _, err := e.svc.Search(context.Background(), "radiohead", SearchOptions{Limit: 8}); !errors.Is(err, ErrOffline) {
		t.Errorf("offline: %v", err)
	}
	if e.svc.Online() {
		t.Error("Online")
	}
	if _, err := e.svc.CreateRequest(context.Background(), e.anna, KindAlbum, kidA, false); !errors.Is(err, ErrOffline) {
		t.Errorf("request of unknown album offline: %v", err)
	}
	if n := e.mb.count("group") + e.mb.count("browse") + e.mb.count("artist-search"); n != 0 {
		t.Errorf("%d calls to MusicBrainz while offline", n)
	}
}

func TestDiscography(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	// Library: OK Computer by ID; "Kid A (Deluxe Edition)" without a release group ID, found by title.
	e.libraryAlbum(t, "Radiohead", radiohead, "OK Computer", okc)
	e.libraryAlbum(t, "Radiohead", radiohead, "KID A (Deluxe Edition)", "")
	e.exec(t, `INSERT INTO wanted_albums (release_group_mbid, title) VALUES ($1, 'Creep')`, creep)

	d, err := e.svc.Discography(ctx, strings.ToUpper(radiohead), DiscographyOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if d.Artist.Name != "Radiohead" || d.Artist.LibraryID == nil || d.Artist.Monitored || !d.Online || d.Stale {
		t.Errorf("artist: %+v", d.Artist)
	}
	// Newest first, undated last; secondary types and other primary types are split off.
	if got := statuses(d.Groups.Albums); got != "Amnesiac=none,Kid A=library,OK Computer=library,Mystery Tape=none" {
		t.Errorf("albums: %s", got)
	}
	if got := statuses(d.Groups.Singles); got != "Creep=wanted" {
		t.Errorf("singles: %s", got)
	}
	if got := titles(d.Groups.EPs); got != "Airbag / How Am I Driving?" {
		t.Errorf("eps: %s", got)
	}
	if got := titles(d.Groups.Others); got != "I Might Be Wrong" || d.Groups.Others[0].SecondaryTypes[0] != "Live" {
		t.Errorf("others: %s", got)
	}
	if k := d.Groups.Albums[1]; k.Library == nil || k.Year == nil || *k.Year != 2000 {
		t.Errorf("Kid A: %+v", k)
	}
	if e.mb.count("browse") != 1 || e.mb.count("artist") != 1 {
		t.Fatalf("calls: %v", e.mb.calls)
	}

	// The second view comes from the cache.
	if _, err := e.svc.Discography(ctx, radiohead, DiscographyOptions{}); err != nil {
		t.Fatal(err)
	}
	if e.mb.count("browse") != 1 {
		t.Errorf("cache not used: %v", e.mb.calls)
	}
	// Only what is missing.
	m, err := e.svc.Discography(ctx, radiohead, DiscographyOptions{MissingOnly: true})
	if err != nil || m.Owned != 2 || titles(m.Groups.Albums) != "Amnesiac,Mystery Tape" {
		t.Errorf("missing: %+v %v", m.Groups.Albums, err)
	}
	if e.mb.count("browse") != 1 {
		t.Errorf("cache not used: %v", e.mb.calls)
	}

	// After a week MusicBrainz is asked again.
	*e.now = e.now.Add(DiscographyTTL + time.Hour)
	if _, err := e.svc.Discography(ctx, radiohead, DiscographyOptions{}); err != nil {
		t.Fatal(err)
	}
	if e.mb.count("browse") != 2 {
		t.Errorf("not refreshed: %v", e.mb.calls)
	}
	// An explicit refresh ignores the age.
	if _, err := e.svc.Discography(ctx, radiohead, DiscographyOptions{Refresh: true}); err != nil || e.mb.count("browse") != 3 {
		t.Errorf("forced refresh: %v %v", e.mb.calls, err)
	}

	// A stale cache is served while MusicBrainz is down; without lookups too.
	*e.now = e.now.Add(DiscographyTTL + time.Hour)
	e.mb.setDown(true)
	d, err = e.svc.Discography(ctx, radiohead, DiscographyOptions{})
	if err != nil || !d.Stale || len(d.Groups.Albums) != 4 {
		t.Errorf("stale: %+v %v", d.Stale, err)
	}
	off := New(Options{Pool: e.pool, Settings: settings.New(e.pool), MB: musicbrainz.New(musicbrainz.Options{BaseURL: e.mb.URL}), Online: false, Now: func() time.Time { return *e.now }})
	d, err = off.Discography(ctx, radiohead, DiscographyOptions{})
	if err != nil || !d.Stale || d.Online {
		t.Errorf("offline with cache: %+v %v", d.Stale, err)
	}
	// Unknown artist: nothing cached, MusicBrainz down.
	if _, err := e.svc.Discography(ctx, "11111111-1111-4111-8111-111111111111", DiscographyOptions{}); !errors.Is(err, ErrUnavailable) {
		t.Errorf("unknown while down: %v", err)
	}
	if _, err := off.Discography(ctx, "11111111-1111-4111-8111-111111111111", DiscographyOptions{}); !errors.Is(err, ErrOffline) {
		t.Errorf("unknown offline: %v", err)
	}
	e.mb.setDown(false)
	if _, err := e.svc.Discography(ctx, "11111111-1111-4111-8111-111111111111", DiscographyOptions{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown: %v", err)
	}
	if _, err := e.svc.Discography(ctx, "nope", DiscographyOptions{}); !errors.Is(err, ErrBadID) {
		t.Errorf("bad id: %v", err)
	}
}

func TestMissingForLibraryArtist(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	e.libraryAlbum(t, "Radiohead", radiohead, "OK Computer", okc)
	e.libraryAlbum(t, "Nobody", "", "Nothing", "")
	var rh, nobody int64
	_ = e.pool.QueryRow(ctx, `SELECT id FROM artists WHERE name = 'Radiohead'`).Scan(&rh)
	_ = e.pool.QueryRow(ctx, `SELECT id FROM artists WHERE name = 'Nobody'`).Scan(&nobody)

	d, err := e.svc.Missing(ctx, rh)
	if err != nil || d.Owned != 1 || titles(d.Groups.Albums) != "Amnesiac,Kid A,Mystery Tape" {
		t.Fatalf("missing: %+v %v", d.Groups.Albums, err)
	}
	if _, err := e.svc.Missing(ctx, nobody); !errors.Is(err, ErrNoMBID) {
		t.Errorf("no mbid: %v", err)
	}
	if _, err := e.svc.Missing(ctx, 9999); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown: %v", err)
	}
}

func TestRequestApprovalFlow(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()

	req, err := e.svc.CreateRequest(ctx, e.anna, KindAlbum, strings.ToUpper(amnesiac), false)
	if err != nil {
		t.Fatal(err)
	}
	// Title and artist come from MusicBrainz, not from the caller.
	if req.Status != RequestPending || req.Title != "Amnesiac" || req.Artist != "Radiohead" || req.User.Name != "anna" ||
		req.ReleaseGroupMBID == nil || *req.ReleaseGroupMBID != amnesiac || req.ArtistMBID == nil || *req.ArtistMBID != radiohead || req.DecidedBy != nil {
		t.Errorf("request: %+v", req)
	}
	if w, _ := e.svc.WantedAlbums(ctx); len(w) != 0 {
		t.Errorf("wanted before approval: %+v", w)
	}
	// Same thing again, by anybody, is refused while it is open.
	if _, err := e.svc.CreateRequest(ctx, e.anna, KindAlbum, amnesiac, false); !errors.Is(err, ErrRequested) {
		t.Errorf("duplicate: %v", err)
	}
	if _, err := e.svc.CreateRequest(ctx, e.admin, KindAlbum, amnesiac, false); !errors.Is(err, ErrRequested) {
		t.Errorf("duplicate by admin: %v", err)
	}
	in, _ := e.svc.Info(ctx, e.admin)
	if in.Pending != 1 || in.Remaining != -1 {
		t.Errorf("admin info: %+v", in)
	}

	got, err := e.svc.Decide(ctx, e.admin.ID, req.ID, true, "  enjoy  ")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != RequestApproved || got.DecidedBy == nil || got.DecidedBy.Name != "jens" || got.DecidedAt == nil || got.Note != "enjoy" {
		t.Errorf("approved: %+v", got)
	}
	w, _ := e.svc.WantedAlbums(ctx)
	if len(w) != 1 || w[0].MBID != amnesiac || w[0].Status != "wanted" || w[0].RequestedBy == nil || w[0].RequestedBy.Name != "anna" ||
		w[0].Year == nil || *w[0].Year != 2001 || w[0].PrimaryType != "Album" {
		t.Errorf("wanted: %+v", w)
	}
	// Decided requests can't be decided again; wanted ones can't be requested.
	if _, err := e.svc.Decide(ctx, e.admin.ID, req.ID, false, ""); !errors.Is(err, ErrNotPending) {
		t.Errorf("decide twice: %v", err)
	}
	if _, err := e.svc.CreateRequest(ctx, e.admin, KindAlbum, amnesiac, false); !errors.Is(err, ErrWanted) {
		t.Errorf("wanted: %v", err)
	}
	if _, err := e.svc.Decide(ctx, e.admin.ID, 9999, true, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown: %v", err)
	}

	// Rejection leaves nothing wanted and the album can be asked for again.
	e.exec(t, `DELETE FROM wanted_albums`)
	req, _ = e.svc.CreateRequest(ctx, e.anna, KindAlbum, amnesiac, false)
	if got, err = e.svc.Decide(ctx, e.admin.ID, req.ID, false, "not now"); err != nil || got.Status != RequestRejected || got.Note != "not now" {
		t.Fatalf("reject: %+v %v", got, err)
	}
	if w, _ := e.svc.WantedAlbums(ctx); len(w) != 0 {
		t.Errorf("wanted after rejection: %+v", w)
	}
	// Withdrawing: only the owner (or an admin).
	req, err = e.svc.CreateRequest(ctx, e.anna, KindAlbum, amnesiac, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Remove(ctx, Actor{ID: e.user(t, "bob", "user")}, req.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("cancel foreign: %v", err)
	}
	if err := e.svc.Remove(ctx, Actor{ID: e.anna.ID}, req.ID); err != nil {
		t.Errorf("cancel: %v", err)
	}
	if err := e.svc.Remove(ctx, Actor{ID: e.anna.ID}, 9999); !errors.Is(err, ErrNotFound) {
		t.Errorf("cancel unknown: %v", err)
	}

	// Lists: own, all, by status; newest first.
	mine, _ := e.svc.Requests(ctx, ListOptions{UserID: e.anna.ID})
	if len(mine) != 2 || mine[0].Status != RequestRejected || mine[1].Status != RequestApproved {
		t.Errorf("own: %+v", mine)
	}
	if none, _ := e.svc.Requests(ctx, ListOptions{UserID: e.admin.ID}); len(none) != 0 {
		t.Errorf("admin has requests: %+v", none)
	}
	if rej, _ := e.svc.Requests(ctx, ListOptions{Status: RequestRejected}); len(rej) != 1 {
		t.Errorf("rejected: %+v", rej)
	}
}

func TestAdminAndNoApproval(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()

	// Admins are approved right away, and the album is wanted.
	r, err := e.svc.CreateRequest(ctx, e.admin, KindAlbum, amnesiac, false)
	if err != nil || r.Status != RequestApproved || r.DecidedBy == nil || r.DecidedBy.ID != e.admin.ID {
		t.Fatalf("admin request: %+v %v", r, err)
	}
	if w, _ := e.svc.WantedAlbums(ctx); len(w) != 1 {
		t.Errorf("wanted: %+v", w)
	}

	// With approval off members are approved too (no decider).
	never := ApprovalNever
	if err := e.svc.SetSettings(ctx, &never, nil); err != nil {
		t.Fatal(err)
	}
	r, err = e.svc.CreateRequest(ctx, e.anna, KindArtist, radiohead, false)
	if err != nil || r.Status != RequestApproved || r.DecidedBy != nil || r.DecidedAt == nil {
		t.Fatalf("member request: %+v %v", r, err)
	}
	m, _ := e.svc.MonitoredArtists(ctx)
	if len(m) != 1 || m[0].MBID != radiohead || !m[0].MonitorNew || m[0].AddedBy == nil || m[0].AddedBy.Name != "anna" || m[0].LibraryID != nil {
		t.Errorf("monitored: %+v", m)
	}
	if _, err := e.svc.CreateRequest(ctx, e.anna, KindArtist, radiohead, false); !errors.Is(err, ErrMonitored) {
		t.Errorf("monitored again: %v", err)
	}
}

func TestRequestRefusals(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	e.libraryAlbum(t, "Radiohead", radiohead, "OK Computer", okc)
	e.exec(t, `INSERT INTO catalog_release_groups (mbid, title, artist_name) VALUES ($1, 'OK Computer', 'Radiohead')`, okc)

	if _, err := e.svc.CreateRequest(ctx, e.anna, KindAlbum, okc, false); !errors.Is(err, ErrInLibrary) {
		t.Errorf("in library: %v", err)
	}
	if _, err := e.svc.CreateRequest(ctx, e.anna, "track", okc, false); !errors.Is(err, ErrBadKind) {
		t.Errorf("kind: %v", err)
	}
	if _, err := e.svc.CreateRequest(ctx, e.anna, KindAlbum, "1234", false); !errors.Is(err, ErrBadID) {
		t.Errorf("id: %v", err)
	}
	if _, err := e.svc.CreateRequest(ctx, e.anna, KindAlbum, "11111111-1111-4111-8111-111111111111", false); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown: %v", err)
	}
	// A library artist can be monitored (that is how new releases are followed).
	req, err := e.svc.CreateRequest(ctx, e.anna, KindArtist, radiohead, false)
	if err != nil || req.Artist != "Radiohead" {
		t.Fatalf("artist request: %+v %v", req, err)
	}
	if _, err := e.svc.CreateRequest(ctx, e.admin, KindArtist, radiohead, false); !errors.Is(err, ErrRequested) {
		t.Errorf("artist duplicate: %v", err)
	}
	// Approving an album that reached the library meanwhile wants nothing.
	e.exec(t, `INSERT INTO catalog_release_groups (mbid, title, artist_name) VALUES ($1, 'Kid A', 'Radiohead')`, kidA)
	r2, err := e.svc.CreateRequest(ctx, e.anna, KindAlbum, kidA, false)
	if err != nil {
		t.Fatal(err)
	}
	e.libraryAlbum(t, "Radiohead", radiohead, "Kid A", kidA)
	if _, err := e.svc.Decide(ctx, e.admin.ID, r2.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	if w, _ := e.svc.WantedAlbums(ctx); len(w) != 0 {
		t.Errorf("wanted: %+v", w)
	}
}

func TestWeeklyQuota(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	two := 2
	if err := e.svc.SetSettings(ctx, nil, &two); err != nil {
		t.Fatal(err)
	}
	r1, err := e.svc.CreateRequest(ctx, e.anna, KindAlbum, amnesiac, false)
	if err != nil {
		t.Fatal(err)
	}
	*e.now = e.now.Add(24 * time.Hour)
	e.exec(t, `INSERT INTO catalog_release_groups (mbid, title, artist_name) VALUES ($1, 'Kid A', 'Radiohead'), ($2, 'Creep', 'Radiohead')`, kidA, creep)
	if _, err := e.svc.CreateRequest(ctx, e.anna, KindAlbum, kidA, false); err != nil {
		t.Fatal(err)
	}
	in, _ := e.svc.Info(ctx, e.anna)
	if in.Used != 2 || in.Remaining != 0 || in.WeeklyQuota != 2 || in.ResetsAt == nil || !in.ResetsAt.Equal(r1.CreatedAt.Add(QuotaWindow)) {
		t.Errorf("info: %+v", in)
	}
	_, err = e.svc.CreateRequest(ctx, e.anna, KindAlbum, creep, false)
	var qe *QuotaError
	if !errors.Is(err, ErrQuota) || !errors.As(err, &qe) || qe.Limit != 2 || qe.Used != 2 || !qe.ResetsAt.Equal(r1.CreatedAt.Add(QuotaWindow)) {
		t.Fatalf("quota: %v", err)
	}
	// Duplicates are reported before the quota; admins have none.
	if _, err := e.svc.CreateRequest(ctx, e.anna, KindAlbum, kidA, false); !errors.Is(err, ErrRequested) {
		t.Errorf("duplicate at quota: %v", err)
	}
	if _, err := e.svc.CreateRequest(ctx, e.admin, KindAlbum, creep, false); err != nil {
		t.Errorf("admin: %v", err)
	}
	e.exec(t, `DELETE FROM wanted_albums`)
	// Cancelling gives the request back; so does time.
	if err := e.svc.Remove(ctx, Actor{ID: e.anna.ID}, r1.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.CreateRequest(ctx, e.anna, KindAlbum, creep, false); err != nil {
		t.Errorf("after cancel: %v", err)
	}
	if _, err := e.svc.CreateRequest(ctx, e.anna, KindAlbum, amnesiac, false); !errors.Is(err, ErrQuota) {
		t.Errorf("full again: %v", err)
	}
	*e.now = e.now.Add(QuotaWindow)
	if _, err := e.svc.CreateRequest(ctx, e.anna, KindAlbum, amnesiac, false); err != nil {
		t.Errorf("a week later: %v", err)
	}
}

func TestSettings(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	st, err := e.svc.Settings(ctx)
	if err != nil || st.Approval != ApprovalAlways || st.WeeklyQuota != 0 {
		t.Fatalf("defaults: %+v %v", st, err)
	}
	never, five := ApprovalNever, 5
	if err := e.svc.SetSettings(ctx, &never, &five); err != nil {
		t.Fatal(err)
	}
	if st, _ = e.svc.Settings(ctx); st.Approval != ApprovalNever || st.WeeklyQuota != 5 {
		t.Errorf("stored: %+v", st)
	}
	bad, neg, big := "sometimes", -1, MaxWeeklyQuota+1
	for _, c := range []struct {
		a *string
		q *int
	}{{&bad, nil}, {nil, &neg}, {nil, &big}} {
		if err := e.svc.SetSettings(ctx, c.a, c.q); !errors.Is(err, ErrBadSettings) {
			t.Errorf("bad settings accepted: %v", err)
		}
	}
	if st, _ = e.svc.Settings(ctx); st.Approval != ApprovalNever || st.WeeklyQuota != 5 {
		t.Errorf("changed by bad update: %+v", st)
	}
	// Garbage in the table falls back to the defaults.
	e.exec(t, `INSERT INTO settings (key, value) VALUES ('requests.approval', 'x') ON CONFLICT (key) DO UPDATE SET value = 'x'`)
	e.exec(t, `INSERT INTO settings (key, value) VALUES ('requests.weekly_quota', 'many') ON CONFLICT (key) DO UPDATE SET value = 'many'`)
	if st, _ = e.svc.Settings(ctx); st.Approval != ApprovalAlways || st.WeeklyQuota != 0 {
		t.Errorf("garbage: %+v", st)
	}
}

func TestMonitoredAndWanted(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	e.exec(t, `INSERT INTO monitored_artists (artist_mbid, name, added_by) VALUES ($1, 'Radiohead', $2), ('11111111-1111-4111-8111-111111111111', 'Aphex Twin', NULL)`, radiohead, e.admin.ID)
	m, _ := e.svc.MonitoredArtists(ctx)
	if len(m) != 2 || m[0].Name != "Aphex Twin" || m[0].AddedBy != nil || m[1].AddedBy == nil {
		t.Errorf("monitored: %+v", m)
	}
	if err := e.svc.SetMonitorNew(ctx, radiohead, false); err != nil {
		t.Fatal(err)
	}
	if m, _ = e.svc.MonitoredArtists(ctx); m[1].MonitorNew {
		t.Error("monitorNew not changed")
	}
	if err := e.svc.RemoveMonitored(ctx, radiohead); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RemoveMonitored(ctx, radiohead); !errors.Is(err, ErrNotFound) {
		t.Errorf("remove twice: %v", err)
	}
	if err := e.svc.SetMonitorNew(ctx, radiohead, true); !errors.Is(err, ErrNotFound) {
		t.Errorf("set removed: %v", err)
	}
	if err := e.svc.RemoveMonitored(ctx, "x"); !errors.Is(err, ErrBadID) {
		t.Errorf("bad id: %v", err)
	}

	e.exec(t, `INSERT INTO wanted_albums (release_group_mbid, title, first_release_date) VALUES ($1, 'Kid A', '2000-10-02')`, kidA)
	w, _ := e.svc.WantedAlbums(ctx)
	if len(w) != 1 || w[0].Year == nil || *w[0].Year != 2000 || w[0].RequestedBy != nil {
		t.Errorf("wanted: %+v", w)
	}
	if err := e.svc.RemoveWanted(ctx, kidA); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RemoveWanted(ctx, kidA); !errors.Is(err, ErrNotFound) {
		t.Errorf("remove wanted twice: %v", err)
	}
	// A deleted account keeps what it requested, but its requests go.
	e.exec(t, `INSERT INTO wanted_albums (release_group_mbid, title, requested_by) VALUES ($1, 'Kid A', $2)`, kidA, e.anna.ID)
	e.exec(t, `DELETE FROM users WHERE id = $1`, e.anna.ID)
	if w, _ = e.svc.WantedAlbums(ctx); len(w) != 1 || w[0].RequestedBy != nil {
		t.Errorf("wanted after delete: %+v", w)
	}
}

// jpegHead is enough of a JPEG for content sniffing.
const jpegHead = "\xff\xd8\xff\xe0"

func TestCover(t *testing.T) {
	var hits int
	caa := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got, want := r.UserAgent(), "Fjolka/1 ( https://github.com/Jeansy91/fjolka )"; got != want {
			t.Errorf("user agent %q, want %q", got, want)
		}
		hits++
		switch r.URL.Path {
		case "/release-group/" + okc + "/front-250":
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write([]byte(jpegHead + "jpeg"))
		case "/release-group/" + okc + "/front-500":
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write([]byte(jpegHead + "bigger"))
		case "/release-group/" + kidA + "/front-500":
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(append([]byte(jpegHead), make([]byte, coverMaxBytes)...))
		case "/release-group/" + amnesiac + "/front-500":
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write([]byte("<html>not an image</html>"))
		case "/release-group/" + kidA + "/front-250":
			w.Header().Set("Content-Type", "image/svg+xml")
			_, _ = w.Write([]byte("<svg/>"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer caa.Close()
	ctx := context.Background()
	s := New(Options{Online: true, CoverArtURL: caa.URL + "/", Version: "1"})
	data, typ, err := s.Cover(ctx, strings.ToUpper(okc), 0)
	if err != nil || string(data) != jpegHead+"jpeg" || typ != "image/jpeg" {
		t.Fatalf("cover: %q %q %v", data, typ, err)
	}
	if _, _, err := s.Cover(ctx, okc, 250); err != nil || hits != 1 {
		t.Errorf("not cached: %d %v", hits, err)
	}
	if data, _, _ := s.Cover(ctx, okc, 500); string(data) != jpegHead+"bigger" {
		t.Errorf("500: %q", data)
	}
	if _, _, err := s.Cover(ctx, amnesiac, 250); !errors.Is(err, ErrNoCover) {
		t.Errorf("missing: %v", err)
	}
	if _, _, err := s.Cover(ctx, amnesiac, 250); !errors.Is(err, ErrNoCover) || hits != 3 {
		t.Errorf("miss not cached: %d %v", hits, err)
	}
	if _, _, err := s.Cover(ctx, kidA, 250); err == nil || errors.Is(err, ErrNoCover) {
		t.Errorf("svg accepted: %v", err)
	}
	if _, _, err := s.Cover(ctx, kidA, 500); err == nil || errors.Is(err, ErrNoCover) {
		t.Errorf("oversized cover accepted: %v", err)
	}
	if _, _, err := s.Cover(ctx, amnesiac, 500); err == nil || errors.Is(err, ErrNoCover) {
		t.Errorf("non-image body accepted: %v", err)
	}
	if _, _, err := s.Cover(ctx, "x", 250); !errors.Is(err, ErrBadID) {
		t.Errorf("bad id: %v", err)
	}
	off := New(Options{Online: false, CoverArtURL: caa.URL})
	if _, _, err := off.Cover(ctx, okc, 250); !errors.Is(err, ErrOffline) {
		t.Errorf("offline: %v", err)
	}
}

func TestTitleKey(t *testing.T) {
	for _, c := range [][2]string{
		{"OK Computer", "ok computer"}, {"Kid A (Deluxe Edition)", "kid a"}, {"  Björk  [2xCD] ", "bjork"},
		// A bracket at the start is part of the title.
		{"(What's the Story) Morning Glory?", "(what's the story) morning glory?"},
	} {
		if got := titleKey(c[0]); got != c[1] {
			t.Errorf("titleKey(%q) = %q, want %q", c[0], got, c[1])
		}
	}
	if got := titleKey("(untitled)"); got != "(untitled)" {
		t.Errorf("only brackets: %q", got)
	}
}

func TestUserOverrides(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	e.exec(t, `INSERT INTO catalog_release_groups (mbid, title, artist_name) VALUES ($1, 'Kid A', 'Radiohead'), ($2, 'Creep', 'Radiohead')`, kidA, creep)
	always, never, one, zero, two := ApprovalAlways, ApprovalNever, 1, 0, 2
	bella := Actor{ID: e.user(t, "bella", "user")}

	// NULL inherits the defaults.
	in, err := e.svc.Info(ctx, e.anna)
	if err != nil || in.Approval != ApprovalAlways || in.WeeklyQuota != 0 || in.Remaining != -1 {
		t.Fatalf("inherit: %+v %v", in, err)
	}
	if err := e.svc.SetSettings(ctx, &always, &two); err != nil {
		t.Fatal(err)
	}
	if in, _ = e.svc.Info(ctx, e.anna); in.WeeklyQuota != 2 || in.Remaining != 2 {
		t.Errorf("default quota: %+v", in)
	}

	// Override beats the default, in both directions; others are unaffected.
	if err := e.svc.SetUserOverride(ctx, e.anna.ID, Override{Approval: &never, WeeklyQuota: &one}); err != nil {
		t.Fatal(err)
	}
	in, _ = e.svc.Info(ctx, e.anna)
	if in.Approval != ApprovalNever || in.WeeklyQuota != 1 || in.Remaining != 1 {
		t.Errorf("override info: %+v", in)
	}
	if in, _ = e.svc.Info(ctx, bella); in.Approval != ApprovalAlways || in.WeeklyQuota != 2 {
		t.Errorf("bella: %+v", in)
	}
	r, err := e.svc.CreateRequest(ctx, e.anna, KindAlbum, amnesiac, false)
	if err != nil || r.Status != RequestApproved {
		t.Fatalf("auto-approved: %+v %v", r, err)
	}
	_, err = e.svc.CreateRequest(ctx, e.anna, KindAlbum, kidA, false)
	var qe *QuotaError
	if !errors.As(err, &qe) || qe.Limit != 1 || qe.Used != 1 || qe.ResetsAt.IsZero() {
		t.Fatalf("own limit: %v", err)
	}
	if r, err = e.svc.CreateRequest(ctx, bella, KindAlbum, kidA, false); err != nil || r.Status != RequestPending {
		t.Errorf("bella default approval: %+v %v", r, err)
	}

	// 0 = unlimited beats a default quota; "always" beats default "never".
	if err := e.svc.SetUserOverride(ctx, e.anna.ID, Override{Approval: &always, WeeklyQuota: &zero}); err != nil {
		t.Fatal(err)
	}
	if in, _ = e.svc.Info(ctx, e.anna); in.Remaining != -1 || in.WeeklyQuota != 0 || in.Approval != ApprovalAlways || in.Used != 1 {
		t.Errorf("unlimited: %+v", in)
	}
	if err := e.svc.SetSettings(ctx, &never, nil); err != nil {
		t.Fatal(err)
	}
	if r, err = e.svc.CreateRequest(ctx, e.anna, KindAlbum, creep, false); err != nil || r.Status != RequestPending {
		t.Errorf("needs approval despite default never: %+v %v", r, err)
	}

	// Admins ignore overrides.
	if err := e.svc.SetUserOverride(ctx, e.admin.ID, Override{Approval: &always, WeeklyQuota: &one}); err != nil {
		t.Fatal(err)
	}
	in, _ = e.svc.Info(ctx, e.admin)
	if in.Approval != ApprovalNever || in.WeeklyQuota != 0 || in.Remaining != -1 {
		t.Errorf("admin info: %+v", in)
	}
	for _, mbid := range []string{amnesiac, kidA} {
		e.exec(t, `DELETE FROM wanted_albums; DELETE FROM requests`)
		if r, err = e.svc.CreateRequest(ctx, e.admin, KindAlbum, mbid, false); err != nil || r.Status != RequestApproved {
			t.Errorf("admin: %+v %v", r, err)
		}
	}

	// Listing, reset to default, validation, unknown person.
	if l, err := e.svc.UserOverrides(ctx); err != nil || len(l) != 2 {
		t.Errorf("list: %+v %v", l, err)
	}
	if err := e.svc.SetUserOverride(ctx, e.anna.ID, Override{}); err != nil {
		t.Fatal(err)
	}
	if in, _ = e.svc.Info(ctx, e.anna); in.Approval != ApprovalNever || in.WeeklyQuota != 2 {
		t.Errorf("reset: %+v", in)
	}
	bad, neg := "maybe", -1
	if err := e.svc.SetUserOverride(ctx, e.anna.ID, Override{Approval: &bad}); !errors.Is(err, ErrBadSettings) {
		t.Errorf("bad approval: %v", err)
	}
	if err := e.svc.SetUserOverride(ctx, e.anna.ID, Override{WeeklyQuota: &neg}); !errors.Is(err, ErrBadSettings) {
		t.Errorf("bad quota: %v", err)
	}
	if err := e.svc.SetUserOverride(ctx, 99999, Override{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown: %v", err)
	}
}

// wantedStatus returns the status of a wanted album ("" when it is not wanted).
func (e *env) wantedStatus(t *testing.T, mbid string) string {
	t.Helper()
	var st string
	err := e.pool.QueryRow(context.Background(), `SELECT status FROM wanted_albums WHERE release_group_mbid = $1`, mbid).Scan(&st)
	if errors.Is(err, pgx.ErrNoRows) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func (e *env) requestRows(t *testing.T) int {
	t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), `SELECT count(*) FROM requests`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestRemoveWishes(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	e.exec(t, `INSERT INTO catalog_release_groups (mbid, title, artist_name) VALUES ($1, 'Kid A', 'Radiohead'), ($2, 'Creep', 'Radiohead')`, kidA, creep)
	bob := Actor{ID: e.user(t, "bob", "user")}
	never := ApprovalNever
	five, always := 5, ApprovalAlways
	if err := e.svc.SetSettings(ctx, &never, &five); err != nil {
		t.Fatal(err)
	}
	listed := func(u Actor) int {
		l, _ := e.svc.Requests(ctx, ListOptions{UserID: u.ID})
		return len(l)
	}

	// Approved album wish: the wanted album goes with it.
	r, err := e.svc.CreateRequest(ctx, e.anna, KindAlbum, kidA, false)
	if err != nil || r.Status != RequestApproved {
		t.Fatalf("create: %+v %v", r, err)
	}
	if e.wantedStatus(t, kidA) != "wanted" {
		t.Fatal("not wanted")
	}
	if err := e.svc.Remove(ctx, bob, r.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("foreign: %v", err)
	}
	if listed(e.anna) != 1 || e.wantedStatus(t, kidA) != "wanted" {
		t.Error("foreign removal changed something")
	}
	if err := e.svc.Remove(ctx, e.anna, r.ID); err != nil {
		t.Fatal(err)
	}
	if listed(e.anna) != 0 || e.wantedStatus(t, kidA) != "" {
		t.Errorf("after removal: %d wishes, wanted %q", listed(e.anna), e.wantedStatus(t, kidA))
	}
	if err := e.svc.Remove(ctx, e.anna, r.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("twice: %v", err)
	}
	// The row is kept hidden, so the quota stays used.
	if in, _ := e.svc.Info(ctx, e.anna); in.Used != 1 {
		t.Errorf("quota used after removal: %d", in.Used)
	}

	// Searching and failed albums go, downloading and imported ones stay.
	for st, gone := range map[string]bool{"searching": true, "failed": true, "downloading": false, "imported": false} {
		e.exec(t, `DELETE FROM wanted_albums`)
		r, err := e.svc.CreateRequest(ctx, e.anna, KindAlbum, creep, false)
		if err != nil {
			t.Fatalf("%s: %v", st, err)
		}
		e.exec(t, `UPDATE wanted_albums SET status = $2 WHERE release_group_mbid = $1`, creep, st)
		if err := e.svc.Remove(ctx, e.anna, r.ID); err != nil {
			t.Fatal(err)
		}
		if got := e.wantedStatus(t, creep); (got == "") != gone {
			t.Errorf("%s: wanted %q after removal", st, got)
		}
		e.exec(t, `DELETE FROM requests`)
	}

	// Another approved wish for the same album keeps it; so do monitoring and upgrades.
	e.exec(t, `DELETE FROM wanted_albums`)
	r1, _ := e.svc.CreateRequest(ctx, e.anna, KindAlbum, creep, false)
	e.exec(t, `INSERT INTO requests (user_id, kind, release_group_mbid, title, status) VALUES ($1, 'album', $2, 'Creep', 'approved')`, bob.ID, creep)
	if err := e.svc.Remove(ctx, e.anna, r1.ID); err != nil {
		t.Fatal(err)
	}
	if e.wantedStatus(t, creep) != "wanted" {
		t.Error("album of another person's wish was dropped")
	}
	for _, src := range []string{"new_release", "upgrade_manual"} {
		e.exec(t, `DELETE FROM wanted_albums`)
		e.exec(t, `DELETE FROM requests`)
		r, _ := e.svc.CreateRequest(ctx, e.anna, KindAlbum, creep, false)
		e.exec(t, `UPDATE wanted_albums SET source = $2, upgrade = ($2 = 'upgrade_manual') WHERE release_group_mbid = $1`, creep, src)
		if err := e.svc.Remove(ctx, e.anna, r.ID); err != nil {
			t.Fatal(err)
		}
		if e.wantedStatus(t, creep) != "wanted" {
			t.Errorf("%s album was dropped", src)
		}
	}
	e.exec(t, `DELETE FROM wanted_albums`)
	e.exec(t, `DELETE FROM requests`)

	// Artist wish: monitoring stays.
	ar, err := e.svc.CreateRequest(ctx, e.anna, KindArtist, radiohead, false)
	if err != nil || ar.Status != RequestApproved {
		t.Fatalf("artist: %+v %v", ar, err)
	}
	if err := e.svc.Remove(ctx, e.anna, ar.ID); err != nil {
		t.Fatal(err)
	}
	var n int
	_ = e.pool.QueryRow(ctx, `SELECT count(*) FROM monitored_artists`).Scan(&n)
	if n != 1 || listed(e.anna) != 0 {
		t.Errorf("monitored %d, wishes %d", n, listed(e.anna))
	}
	e.exec(t, `DELETE FROM requests`)

	// Pending: deleted, quota given back. An admin can remove somebody else's.
	if err := e.svc.SetSettings(ctx, &always, &five); err != nil {
		t.Fatal(err)
	}
	p, _ := e.svc.CreateRequest(ctx, e.anna, KindAlbum, creep, false)
	if p.Status != RequestPending {
		t.Fatalf("pending: %+v", p)
	}
	if err := e.svc.Remove(ctx, e.admin, p.ID); err != nil {
		t.Fatal(err)
	}
	if e.requestRows(t) != 0 {
		t.Error("pending row kept")
	}
	if in, _ := e.svc.Info(ctx, e.anna); in.Used != 0 {
		t.Errorf("withdrawn wish counts: %d", in.Used)
	}
	// Rejected: hidden, still counts. Old cancelled rows are just deleted.
	p, _ = e.svc.CreateRequest(ctx, e.anna, KindAlbum, creep, false)
	if _, err := e.svc.Decide(ctx, e.admin.ID, p.ID, false, ""); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Remove(ctx, e.admin, p.ID); err != nil {
		t.Fatal(err)
	}
	if in, _ := e.svc.Info(ctx, e.anna); in.Used != 1 || listed(e.anna) != 0 {
		t.Errorf("rejected removal: used %d, listed %d", in.Used, listed(e.anna))
	}
	e.exec(t, `INSERT INTO requests (user_id, kind, release_group_mbid, title, status) VALUES ($1, 'album', $2, 'Creep', 'cancelled')`, e.anna.ID, creep)
	var cid int64
	_ = e.pool.QueryRow(ctx, `SELECT max(id) FROM requests`).Scan(&cid)
	if err := e.svc.Remove(ctx, e.anna, cid); err != nil {
		t.Fatal(err)
	}
	if e.requestRows(t) != 1 {
		t.Errorf("rows: %d", e.requestRows(t))
	}
	// A week later the hidden row is gone for good.
	*e.now = e.now.Add(QuotaWindow + time.Hour)
	p, _ = e.svc.CreateRequest(ctx, e.anna, KindAlbum, kidA, false)
	if err := e.svc.Remove(ctx, e.anna, p.ID); err != nil {
		t.Fatal(err)
	}
	if e.requestRows(t) != 0 {
		t.Errorf("old hidden rows kept: %d", e.requestRows(t))
	}
}

func TestRemoveQuotaNotBypassed(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	e.exec(t, `INSERT INTO catalog_release_groups (mbid, title, artist_name) VALUES ($1, 'Kid A', 'Radiohead'), ($2, 'Creep', 'Radiohead')`, kidA, creep)
	never, one := ApprovalNever, 1
	if err := e.svc.SetSettings(ctx, &never, &one); err != nil {
		t.Fatal(err)
	}
	r, err := e.svc.CreateRequest(ctx, e.anna, KindAlbum, kidA, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Remove(ctx, e.anna, r.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.CreateRequest(ctx, e.anna, KindAlbum, creep, false); !errors.Is(err, ErrQuota) {
		t.Errorf("quota after removing an approved wish: %v", err)
	}
	if n, err := e.svc.RemoveDone(ctx, e.anna.ID); err != nil || n != 0 {
		t.Errorf("hidden wishes removed again: %d %v", n, err)
	}
	if _, err := e.svc.CreateRequest(ctx, e.anna, KindAlbum, creep, false); !errors.Is(err, ErrQuota) {
		t.Errorf("quota after clearing: %v", err)
	}
}

func TestRemoveDone(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	bob := Actor{ID: e.user(t, "bob", "user")}
	ins := func(u Actor, kind, mbid, status string) {
		if kind == "album" {
			e.exec(t, `INSERT INTO requests (user_id, kind, release_group_mbid, title, status) VALUES ($1, 'album', $2, 'X', $3)`, u.ID, mbid, status)
		} else {
			e.exec(t, `INSERT INTO requests (user_id, kind, artist_mbid, title, status) VALUES ($1, 'artist', $2, 'X', $3)`, u.ID, mbid, status)
		}
	}
	ins(e.anna, "album", kidA, "rejected")
	ins(e.anna, "album", creep, "cancelled")
	ins(e.anna, "artist", radiohead, "approved")
	ins(e.anna, "album", amnesiac, "approved")                               // downloading
	ins(e.anna, "album", "c0000000-0000-4000-8000-000000000003", "approved") // imported
	ins(e.anna, "album", "c0000000-0000-4000-8000-000000000004", "pending")
	ins(bob, "album", kidA, "rejected")
	e.exec(t, `INSERT INTO wanted_albums (release_group_mbid, title, status) VALUES ($1, 'Amnesiac', 'downloading'), ('c0000000-0000-4000-8000-000000000003', 'Imp', 'imported')`, amnesiac)
	n, err := e.svc.RemoveDone(ctx, e.anna.ID)
	if err != nil || n != 4 {
		t.Fatalf("removed %d: %v", n, err)
	}
	left, _ := e.svc.Requests(ctx, ListOptions{UserID: e.anna.ID})
	if len(left) != 2 {
		t.Errorf("left: %+v", left)
	}
	if other, _ := e.svc.Requests(ctx, ListOptions{UserID: bob.ID}); len(other) != 1 {
		t.Errorf("bob's wishes touched: %+v", other)
	}
}

func TestSearchSongs(t *testing.T) {
	e := newEnv(t, true)
	ctx := context.Background()
	e.libraryAlbum(t, "Radiohead", radiohead, "Creep", creep)
	var arID int64
	if err := e.pool.QueryRow(ctx, `SELECT id FROM artists LIMIT 1`).Scan(&arID); err != nil {
		t.Fatal(err)
	}
	var alID, trID int64
	if err := e.pool.QueryRow(ctx, `SELECT id FROM albums LIMIT 1`).Scan(&alID); err != nil {
		t.Fatal(err)
	}
	if err := e.pool.QueryRow(ctx, `
		INSERT INTO tracks (album_id, artist_id, title, path, size, mtime_us, format, search_key, mbid) VALUES ($1, $2, 'Creep', '/x/creep.mp3', 1, 1, 'mp3', 'creep', $3::uuid) RETURNING id`,
		alID, arID, creepRec).Scan(&trID); err != nil {
		t.Fatal(err)
	}
	// OK Computer is wanted.
	e.exec(t, `INSERT INTO wanted_albums (release_group_mbid, title) VALUES ($1, 'OK Computer')`, okc)

	// Songs are only searched when asked.
	res, err := e.svc.Search(ctx, "radiohead", SearchOptions{Limit: 8})
	if err != nil || len(res.Songs) != 0 || e.mb.count("recording-search") != 0 {
		t.Fatalf("without songs: %+v %v", res.Songs, err)
	}
	res, err = e.svc.Search(ctx, "karma police", SearchOptions{Limit: 8, Songs: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Songs) != 3 {
		t.Fatalf("songs: %+v", res.Songs)
	}
	k := res.Songs[0]
	if k.MBID != karma || k.Title != "Karma Police" || k.Artist != "Radiohead" || k.LengthMs != 261000 || k.Score != 100 || k.LibraryTrackID != nil {
		t.Errorf("karma: %+v", k)
	}
	if k.Album == nil || k.Album.MBID != okc || k.Album.Status != StatusWanted || k.Album.Year == nil || *k.Album.Year != 1997 || k.Album.Artist != "Radiohead" {
		t.Errorf("karma album: %+v", k.Album)
	}
	c := res.Songs[1]
	if c.MBID != creepRec || c.LibraryTrackID == nil || *c.LibraryTrackID != trID || c.Album == nil || c.Album.Status != StatusLibrary {
		t.Errorf("creep: %+v", c)
	}
	if j := res.Songs[2]; j.Album != nil || j.ArtistMBID == nil || *j.ArtistMBID != radiohead {
		t.Errorf("jam: %+v", j)
	}
	if !slices.ContainsFunc(e.mb.queries, func(q string) bool { return strings.Contains(q, "recording:karma OR artist:karma") }) {
		t.Errorf("queries: %q", e.mb.queries)
	}
	// The album is cached so it can be requested.
	var n int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM catalog_release_groups WHERE mbid = $1`, okc).Scan(&n); err != nil || n != 1 {
		t.Errorf("cached groups: %d %v", n, err)
	}
	// Limit applies after dropping duplicates.
	if res, _ = e.svc.Search(ctx, "karma", SearchOptions{Limit: 1, Songs: true}); len(res.Songs) != 1 {
		t.Errorf("limit: %d", len(res.Songs))
	}
}

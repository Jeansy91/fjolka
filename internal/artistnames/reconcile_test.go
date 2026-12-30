package artistnames_test

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/artistnames"
	"github.com/jeansy91/fjolka/internal/library"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
	"github.com/jeansy91/fjolka/internal/scanner"
	"github.com/jeansy91/fjolka/internal/testaudio"
	"github.com/jeansy91/fjolka/internal/testdb"
)

const (
	callboy = "cf075492-d880-4afc-b87b-d6b03e33dacc"
	other   = "11111111-1111-4111-8111-111111111111"
	oldName = "Eskimo Callboy"
	newName = "Electric Callboy"
	feat    = "Eskimo Callboy feat. Someone"
)

var names = musicbrainz.Artist{Name: newName, Aliases: []musicbrainz.Alias{
	{Name: oldName, Type: "Artist name", End: "2022-03-09"},
	{Name: newName, Type: "Artist name", Begin: "2022-03-09"},
	{Name: "Die Callboys", Type: "Legal name"},
}}

type env struct {
	t    *testing.T
	ctx  context.Context
	pool *pgxpool.Pool
	root string
	scan *scanner.Scanner
	lib  *library.Library
}

func newEnv(t *testing.T) *env {
	t.Helper()
	pool := testdb.New(t)
	root := t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	return &env{t: t, ctx: context.Background(), pool: pool, root: root,
		scan: scanner.New(pool, root, 2, log), lib: library.New(pool)}
}

// song adds a file of the artist and scans.
func (e *env) song(album, title, artist string) {
	e.t.Helper()
	testaudio.Write(e.t, filepath.Join(e.root, artist, album, title+".mp3"),
		map[string]string{"title": title, "artist": artist, "album": album})
}

func (e *env) run() {
	e.t.Helper()
	if err := e.scan.Run(e.ctx, false); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) exec(q string, args ...any) {
	e.t.Helper()
	if _, err := e.pool.Exec(e.ctx, q, args...); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) strings(q string, args ...any) []string {
	e.t.Helper()
	rows, err := e.pool.Query(e.ctx, q, args...)
	if err != nil {
		e.t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		e.t.Fatal(err)
	}
	return out
}

func (e *env) id(name string) int64 {
	e.t.Helper()
	var id int64
	if err := e.pool.QueryRow(e.ctx, `SELECT id FROM artists WHERE name = $1`, name).Scan(&id); err != nil {
		e.t.Fatalf("artist %q: %v", name, err)
	}
	return id
}

func (e *env) reconcile() {
	e.t.Helper()
	if err := artistnames.Reconcile(e.ctx, e.pool); err != nil {
		e.t.Fatal(err)
	}
}

// identify gives the rows the Callboy ID and stores its names.
func (e *env) identify() {
	e.t.Helper()
	e.exec(`UPDATE artists SET mbid = $1 WHERE name ILIKE '%callboy%'`, callboy)
	if err := artistnames.Save(e.ctx, e.pool, callboy, names); err != nil {
		e.t.Fatal(err)
	}
	e.reconcile()
}

// versions are the row versions of everything Reconcile may write.
func (e *env) versions() []string {
	e.t.Helper()
	return e.strings(`SELECT 'ar' || id || ':' || xmin::text FROM artists
		UNION ALL SELECT 'al' || id || ':' || xmin::text FROM albums
		UNION ALL SELECT 'tr' || id || ':' || xmin::text FROM tracks ORDER BY 1`)
}

func (e *env) list() []string {
	e.t.Helper()
	page, err := e.lib.Artists(e.ctx, "", 0)
	if err != nil {
		e.t.Fatal(err)
	}
	var out []string
	for _, a := range page.Items {
		out = append(out, a.Name)
	}
	return out
}

func (e *env) found(q, kind string) []string {
	e.t.Helper()
	res, err := e.lib.SearchPage(e.ctx, q, kind, 20, 0, 0)
	if err != nil {
		e.t.Fatal(err)
	}
	var out []string
	for _, a := range res.Artists {
		out = append(out, a.Name)
	}
	if kind == library.SearchArtists && res.Total != len(out) {
		e.t.Errorf("search %q: total %d for %v", q, res.Total, out)
	}
	if kind == "" {
		for _, a := range res.Albums {
			out = append(out, "album:"+a.Title)
		}
		for _, tr := range res.Tracks {
			out = append(out, "song:"+tr.Title)
		}
	}
	slices.Sort(out)
	return out
}

func want(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("%s: got %q, want %q", what, got, want)
	}
}

func TestMergeOfARenamedArtist(t *testing.T) {
	e := newEnv(t)
	e.song("Bury Me", "Old Song", oldName)
	e.song("Tekkno", "New Song", newName)
	e.song("Guests", "Guest Song", feat)
	e.run()
	var user int64
	if err := e.pool.QueryRow(e.ctx, `INSERT INTO users (username, username_key, display_name, password_hash, role)
		VALUES ('u', 'u', 'u', 'x', 'user') RETURNING id`).Scan(&user); err != nil {
		t.Fatal(err)
	}
	oldID, newID, featID := e.id(oldName), e.id(newName), e.id(feat)
	e.exec(`INSERT INTO artist_likes (user_id, artist_id) VALUES ($1, $2)`, user, oldID)
	e.exec(`INSERT INTO artist_ratings (user_id, artist_id, rating) VALUES ($1, $2, 4), ($1, $3, 2)`, user, oldID, newID)
	e.exec(`INSERT INTO mixes (user_id, kind, position, artist_ids, range_used) VALUES ($1, 'daily', 0, $2, 2)`, user, []int64{oldID, featID, newID})
	e.identify()

	// The "feat." row has the ID too but is none of the names.
	want(t, "list", e.list(), newName, feat)
	want(t, "likes", e.strings(`SELECT artist_id::text FROM artist_likes`), itoa(newID))
	want(t, "ratings", e.strings(`SELECT artist_id || ':' || rating FROM artist_ratings`), itoa(newID)+":2")
	want(t, "mix", e.strings(`SELECT artist_ids::text FROM mixes`), "{"+itoa(newID)+","+itoa(featID)+"}")
	want(t, "credits", e.strings(`SELECT t.title || ':' || t.artist_id || ':' || coalesce(t.credited_artist_id, 0) FROM tracks t`),
		"Old Song:"+itoa(newID)+":"+itoa(oldID), "New Song:"+itoa(newID)+":0", "Guest Song:"+itoa(featID)+":0")
	want(t, "album credits", e.strings(`SELECT title || ':' || artist_id || ':' || coalesce(credited_artist_id, 0) FROM albums`),
		"Bury Me:"+itoa(newID)+":"+itoa(oldID), "Tekkno:"+itoa(newID)+":0", "Guests:"+itoa(featID)+":0")

	for _, q := range []string{"eskimo callboy", "electric"} {
		got := e.found(q, library.SearchArtists)
		if !slices.Contains(got, newName) || slices.Contains(got, oldName) {
			t.Errorf("artist search %q: %v", q, got)
		}
	}
	// An exact other name ranks like the exact name.
	res, err := e.lib.SearchPage(e.ctx, "eskimo callboy", library.SearchArtists, 1, 0, 0)
	if err != nil || len(res.Artists) != 1 || res.Artists[0].ID != newID {
		t.Errorf("ranking: %+v %v", res.Artists, err)
	}
	want(t, "new name finds old songs", e.found("electric bury", ""), "album:Bury Me", "song:Old Song")
	want(t, "old name finds new songs", e.found("eskimo tekkno", ""), "album:Tekkno", "song:New Song")

	// Old links open the artist.
	for _, id := range []int64{oldID, newID} {
		d, err := e.lib.Artist(e.ctx, id, user)
		if err != nil {
			t.Fatal(err)
		}
		if d.ID != newID || d.AlbumCount != 2 || d.TrackCount != 2 || !slices.Equal(d.FormerNames, []string{oldName}) ||
			d.CurrentName != nil || d.OtherNames == nil || len(d.OtherNames) != 0 {
			t.Errorf("detail of %d: %+v", id, d)
		}
		songs, err := e.lib.AllArtistTracks(e.ctx, id, user)
		if err != nil || len(songs) != 2 {
			t.Errorf("songs of %d: %v %v", id, songs, err)
		}
	}
	d, err := e.lib.Artist(e.ctx, featID, user)
	if err != nil || d.CurrentName != nil || len(d.FormerNames) != 0 {
		t.Errorf("feat detail: %+v %v", d, err)
	}

	// Nothing to do: no row is written, also not by a scan.
	before := e.versions()
	e.reconcile()
	e.run()
	want(t, "idempotent", e.versions(), before...)

	// A full scan writes the tags' names; the merge and the search stay.
	if err := e.scan.Run(e.ctx, true); err != nil {
		t.Fatal(err)
	}
	want(t, "after rescan", e.list(), newName, feat)
	want(t, "credits after rescan", e.strings(`SELECT coalesce(credited_artist_id, 0)::text FROM tracks WHERE title = 'Old Song'`), itoa(oldID))
	want(t, "search after rescan", e.found("eskimo tekkno", ""), "album:Tekkno", "song:New Song")

	// The ID of the old row changes: the merge is undone, the names gone.
	e.exec(`UPDATE artists SET mbid = $2 WHERE id = $1`, oldID, other)
	e.reconcile()
	want(t, "unmerged", e.list(), newName, oldName, feat)
	want(t, "credits undone", e.strings(`SELECT artist_id || ':' || coalesce(credited_artist_id, 0) FROM tracks WHERE title = 'Old Song'`), itoa(oldID)+":0")
	want(t, "search keys undone", e.strings(`SELECT search_key FROM tracks WHERE title = 'Old Song'`), "old song eskimo callboy bury me")
}

func TestCurrentNameArrivingLater(t *testing.T) {
	e := newEnv(t)
	e.song("Bury Me", "Old Song", oldName)
	e.run()
	e.identify()
	oldID := e.id(oldName)

	// Only old albums: found under the current name, which the page names.
	want(t, "search", e.found("electric", library.SearchArtists), oldName)
	want(t, "songs", e.found("electric bury", ""), "album:Bury Me", "song:Old Song")
	d, err := e.lib.Artist(e.ctx, oldID, 0)
	if err != nil || d.CurrentName == nil || *d.CurrentName != newName || len(d.FormerNames) != 0 {
		t.Fatalf("detail: %+v %v", d, err)
	}

	// The first album under the new name: its row becomes the artist.
	e.song("Tekkno", "New Song", newName)
	e.run()
	e.exec(`UPDATE artists SET mbid = $1 WHERE name = $2`, callboy, newName)
	e.run()
	want(t, "list", e.list(), newName)
	if d, err = e.lib.Artist(e.ctx, oldID, 0); err != nil || d.ID != e.id(newName) || d.CurrentName != nil {
		t.Errorf("detail after: %+v %v", d, err)
	}

	// The files under the old name go: the row goes, the name is still known.
	if err := removeAll(filepath.Join(e.root, oldName)); err != nil {
		t.Fatal(err)
	}
	e.run()
	want(t, "rows", e.strings(`SELECT name FROM artists`), newName)
	if key := e.strings(`SELECT search_key FROM tracks`); len(key) != 1 || !strings.HasSuffix(key[0], "eskimo callboy") {
		t.Errorf("search key: %q", key)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func removeAll(dir string) error { return os.RemoveAll(dir) }

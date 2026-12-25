package scanner

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/testaudio"
	"github.com/jeansy91/fjolka/internal/testdb"
)

func TestFoldKey(t *testing.T) {
	for _, p := range [][2]string{{"/m/Bring Me the Horizon/a.mp3", "/m/Bring Me The Horizon/A.MP3"}, {"ſKς", "s\u212aΣ"}, {"Ä", "ä"}, {"/m/kiss ä", "/m/\u212aIſS Ä"}} {
		if !strings.EqualFold(p[0], p[1]) || foldKey(p[0]) != foldKey(p[1]) {
			t.Errorf("%q and %q differ", p[0], p[1])
		}
	}
	if foldKey("straße") == foldKey("STRASSE") {
		t.Error("folded more than EqualFold does")
	}
}

// Linux tells spellings apart, so these tests rename on disk: the old path is
// gone, or a link makes it the same file again.
type respellTest struct {
	t    *testing.T
	pool *pgxpool.Pool
	root string
	s    *Scanner
}

func newRespellTest(t *testing.T) *respellTest {
	pool := testdb.New(t)
	root := t.TempDir()
	r := &respellTest{t: t, pool: pool, root: root, s: New(pool, root, 2, slog.New(slog.NewTextHandler(io.Discard, nil)))}
	r.exec(`INSERT INTO users (username, username_key, display_name, password_hash, role) VALUES ('a', 'a', 'a', 'x', 'user')`)
	return r
}

func (r *respellTest) exec(q string, args ...any) {
	r.t.Helper()
	if _, err := r.pool.Exec(context.Background(), q, args...); err != nil {
		r.t.Fatal(err)
	}
}

func (r *respellTest) num(q string, args ...any) (n int64) {
	r.t.Helper()
	if err := r.pool.QueryRow(context.Background(), q, args...).Scan(&n); err != nil {
		r.t.Fatal(err)
	}
	return n
}

func (r *respellTest) path(parts ...string) string {
	return filepath.Join(append([]string{r.root}, parts...)...)
}

func (r *respellTest) add(parts ...string) string {
	r.t.Helper()
	p := r.path(parts...)
	testaudio.Write(r.t, p, map[string]string{"title": "Song", "artist": "Band", "album": "Record"})
	return p
}

func (r *respellTest) scan(dir ...string) Status {
	r.t.Helper()
	var err error
	if len(dir) == 0 {
		err = r.s.Run(context.Background(), false)
	} else {
		err = r.s.RunPath(context.Background(), r.path(dir...))
	}
	if err != nil {
		r.t.Fatal(err)
	}
	return r.s.Status()
}

func (r *respellTest) rename(old, path string) {
	r.t.Helper()
	if err := os.Rename(old, path); err != nil {
		r.t.Fatal(err)
	}
}

func (r *respellTest) id(path string) int64 {
	r.t.Helper()
	return r.num(`SELECT id FROM tracks WHERE path = $1`, path)
}

// use gives the track a like, a play, a playlist entry and a queue.
func (r *respellTest) use(id int64) {
	r.t.Helper()
	r.exec(`INSERT INTO likes (user_id, track_id) SELECT id, $1 FROM users`, id)
	r.exec(`INSERT INTO plays (user_id, track_id, title, artist, album, started_at, played_ms, duration_ms, skipped)
		SELECT id, $1, 'Song', 'Band', 'Record', now(), 1, 1, false FROM users`, id)
	r.exec(`INSERT INTO playlists (user_id, name) SELECT id, 'p' FROM users`)
	r.exec(`INSERT INTO playlist_tracks (playlist_id, position, track_id) SELECT max(id), 0, $1 FROM playlists`, id)
	r.exec(`INSERT INTO play_queues (user_id, track_ids) SELECT id, ARRAY[$1::bigint] FROM users
		ON CONFLICT (user_id) DO UPDATE SET track_ids = play_queues.track_ids || excluded.track_ids`, id)
}

// used checks that the track has the user data of n calls of use, the like once.
func (r *respellTest) used(id, n int64) {
	r.t.Helper()
	for q, want := range map[string]int64{
		`SELECT count(*) FROM likes WHERE track_id = $1`:                     1,
		`SELECT count(*) FROM plays WHERE track_id = $1`:                     n,
		`SELECT count(*) FROM playlist_tracks WHERE track_id = $1`:           n,
		`SELECT count(*) FROM play_queues, unnest(track_ids) i WHERE i = $1`: n,
	} {
		if got := r.num(q, id); got != want {
			r.t.Errorf("%s = %d, want %d", q, got, want)
		}
	}
}

// quiet checks that another scan finds nothing to do.
func (r *respellTest) quiet(dir ...string) {
	r.t.Helper()
	before := r.num(`SELECT sum(xmin::text::bigint)::bigint FROM tracks`)
	if st := r.scan(dir...); st.Added != 0 || st.Updated != 0 || st.Removed != 0 {
		r.t.Errorf("another scan: %+v", st)
	}
	if after := r.num(`SELECT sum(xmin::text::bigint)::bigint FROM tracks`); after != before {
		r.t.Error("another scan wrote tracks")
	}
}

func TestScanRespellsRow(t *testing.T) {
	for name, linked := range map[string]bool{"old path gone": false, "same file": true} {
		t.Run(name, func(t *testing.T) {
			r := newRespellTest(t)
			old := r.add("Bring Me the Horizon", "Record", "01.mp3")
			write(t, r.path("Bring Me the Horizon", "Record", "cover.png"), picture(t, 600))
			r.scan()
			id := r.id(old)
			r.use(id)

			r.rename(r.path("Bring Me the Horizon"), r.path("Bring Me The Horizon"))
			if linked {
				if err := os.Symlink("Bring Me The Horizon", r.path("Bring Me the Horizon")); err != nil {
					t.Fatal(err)
				}
			}
			if st := r.scan(); st.Added != 0 || st.Updated != 0 || st.Removed != 0 {
				t.Errorf("scan: %+v", st)
			}
			if got := r.id(r.path("Bring Me The Horizon", "Record", "01.mp3")); got != id {
				t.Errorf("id %d, was %d", got, id)
			}
			r.used(id, 1)
			cover := r.path("Bring Me The Horizon", "Record", "cover.png")
			for _, table := range []string{"tracks", "albums"} {
				if n := r.num(`SELECT count(*) FROM `+table+` WHERE cover_path = $1`, cover); n != 1 {
					t.Errorf("%s: cover not respelled", table)
				}
			}
			r.quiet()
		})
	}
}

// twin makes two rows for one file, as an earlier folder scan left them: one
// under the old spelling and, with a higher id, one under the spelling on disk.
func (r *respellTest) twin(old string) (first, second int64) {
	r.t.Helper()
	path := r.add("band", "01.mp3")
	r.scan()
	r.exec(`UPDATE tracks SET path = $2 WHERE path = $1`, path, old)
	r.exec(`INSERT INTO tracks (path, size, mtime_us, title, album_id, artist_id, duration_ms, format, search_key)
		SELECT $1, size, mtime_us, title, album_id, artist_id, duration_ms, format, search_key FROM tracks`, path)
	return r.id(old), r.id(path)
}

func TestScanMergesBothRows(t *testing.T) {
	for name, on := range map[string]struct{ old, new bool }{"data on old": {true, false}, "data on new": {false, true}, "data on both": {true, true}} {
		t.Run(name, func(t *testing.T) {
			r := newRespellTest(t)
			first, second := r.twin(r.path("Band", "01.mp3"))
			var n int64
			for id, used := range map[int64]bool{first: on.old, second: on.new} {
				if used {
					r.use(id)
					n++
				}
			}
			r.exec(`UPDATE tracks SET title = 'stale'`)
			if st := r.scan(); st.Added != 0 || st.Updated != 1 || st.Removed != 1 {
				t.Errorf("scan: %+v", st)
			}
			if got := r.id(r.path("band", "01.mp3")); got != min(first, second) {
				t.Errorf("kept %d of %d and %d", got, first, second)
			}
			if r.num(`SELECT count(*) FROM tracks`) != 1 || r.num(`SELECT count(*) FROM tracks WHERE title = 'Song'`) != 1 {
				t.Error("want one row, read again")
			}
			r.used(first, n)
			r.quiet()
		})
	}
}

func TestScanKeepsSeparateFiles(t *testing.T) {
	r := newRespellTest(t)
	a, b := r.add("Band", "a.mp3"), r.add("Band", "A.mp3")
	r.scan()
	if r.num(`SELECT count(*) FROM tracks`) != 2 {
		t.Skip("case-insensitive file system")
	}
	ida, idb := r.id(a), r.id(b)
	r.quiet()
	if st := r.s.Run(context.Background(), true); st != nil {
		t.Fatal(st)
	}
	if r.id(a) != ida || r.id(b) != idb {
		t.Error("rows changed")
	}

	// A third spelling that could be either of two files is left alone.
	r.exec(`UPDATE tracks SET path = $2 WHERE id = $1`, ida, r.path("Band", "a.MP3"))
	if st := r.scan(); st.Added != 1 || st.Removed != 1 {
		t.Errorf("ambiguous: %+v", st)
	}
}

func TestFolderScanOtherSpelling(t *testing.T) {
	for name, linked := range map[string]bool{"old path gone": false, "same folder": true} {
		t.Run(name, func(t *testing.T) {
			r := newRespellTest(t)
			old := r.add("band", "Record", "01.mp3")
			r.scan()
			id := r.id(old)
			r.use(id)
			r.rename(r.path("band"), r.path("Band"))
			if linked {
				if err := os.Symlink("Band", r.path("band")); err != nil {
					t.Fatal(err)
				}
			}
			if st := r.scan("Band", "Record"); st.Added != 0 || st.Removed != 0 {
				t.Errorf("scan: %+v", st)
			}
			if r.id(r.path("Band", "Record", "01.mp3")) != id {
				t.Error("row replaced")
			}
			r.used(id, 1)
			r.quiet("Band", "Record")
			r.quiet()
		})
	}
}

// On a case-sensitive file system a folder spelled otherwise is another one.
func TestFolderScanLeavesOtherFolder(t *testing.T) {
	r := newRespellTest(t)
	other := r.add("band", "01.mp3")
	r.add("Band", "02.mp3")
	r.scan()
	if r.num(`SELECT count(*) FROM tracks`) != 2 {
		t.Skip("case-insensitive file system")
	}
	if st := r.scan("Band"); st.Removed != 0 {
		t.Errorf("existing other folder: %+v", st)
	}
	if err := os.RemoveAll(filepath.Dir(other)); err != nil {
		t.Fatal(err)
	}
	if st := r.scan("Band"); st.Removed != 0 {
		t.Errorf("deleted other folder: %+v", st)
	}
	r.id(other)
}

package cleanup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/jackc/pgx/v5"
)

const (
	delGroup   = "aaaaaaaa-0000-4000-8000-000000000001"
	otherGrp   = "aaaaaaaa-0000-4000-8000-000000000002"
	delDir     = "A/Best (2002)/"
	guestSong  = delDir + "02 Two.flac"
	firstSong  = delDir + "01 One.flac"
	stayingDir = "A/Other (2003)/"
)

type albumEnv struct {
	*singleEnv
	other         int64 // a second person
	album         int64
	list          int64
	hooked        []string
	one, two, far int64 // tracks
}

func (a *albumEnv) scalar(q string, args ...any) int64 {
	a.t.Helper()
	var n int64
	if err := a.pool.QueryRow(context.Background(), q, args...).Scan(&n); err != nil {
		a.t.Fatalf("%s: %v", q, err)
	}
	return n
}

// newAlbumEnv is a library with an album everybody did something with: a song
// of a guest artist on it, who has nothing else, and another album that stays.
func newAlbumEnv(t *testing.T) *albumEnv {
	t.Helper()
	a := &albumEnv{singleEnv: newSingleEnv(t)}
	a.svc.albumDeleted = func(_ context.Context, group string) { a.hooked = append(a.hooked, group) }
	a.song(firstSong, "One", "Best", delGroup, "1")
	a.audio(guestSong, map[string]string{"title": "Two", "artist": "Guest", "albumartist": "A", "album": "Best", "date": "2000", "track": "2", "MUSICBRAINZ_RELEASEGROUPID": delGroup})
	a.write(delDir+"01 One.lrc", "words")
	a.write(delDir+"cover.jpg", "jpeg")
	a.song(stayingDir+"01 Far.flac", "Far", "Other", otherGrp, "1")
	a.index()
	a.one, a.two, a.far = a.trackID(firstSong), a.trackID(guestSong), a.trackID(stayingDir+"01 Far.flac")
	a.album = a.scalar(`SELECT album_id FROM tracks WHERE id = $1`, a.one)
	a.other = a.scalar(`INSERT INTO users (username, username_key, display_name, password_hash, role) VALUES ('b','b','B','x','user') RETURNING id`)
	a.list = a.scalar(`INSERT INTO playlists (user_id, name) VALUES ($1, 'p') RETURNING id`, a.user)
	a.exec(`INSERT INTO playlist_tracks (playlist_id, position, track_id) VALUES ($1, 0, $2), ($1, 1, $3), ($1, 2, $4)`, a.list, a.one, a.far, a.two)
	a.exec(`INSERT INTO likes (user_id, track_id) VALUES ($1, $2)`, a.user, a.one)
	a.exec(`INSERT INTO dislikes (user_id, track_id) VALUES ($1, $2)`, a.other, a.one)
	a.exec(`INSERT INTO track_ratings (user_id, track_id, rating) VALUES ($1, $2, 4)`, a.user, a.two)
	a.exec(`INSERT INTO bookmarks (user_id, track_id, position_ms) VALUES ($1, $2, 7)`, a.user, a.two)
	a.exec(`INSERT INTO album_likes (user_id, album_id) VALUES ($1, $2)`, a.user, a.album)
	a.exec(`INSERT INTO album_ratings (user_id, album_id, rating) VALUES ($1, $2, 5)`, a.other, a.album)
	guest := a.scalar(`SELECT artist_id FROM tracks WHERE id = $1`, a.two)
	a.exec(`INSERT INTO artist_likes (user_id, artist_id) VALUES ($1, $2)`, a.user, guest)
	a.exec(`INSERT INTO artist_info (artist_id, bio_en) VALUES ($1, 'bio')`, guest)
	a.exec(`INSERT INTO artist_genres (artist_id, name, weight, source) VALUES ($1, 'pop', 1, 'lastfm')`, guest)
	a.exec(`INSERT INTO plays (user_id, track_id, title, artist, album, started_at, played_ms, duration_ms, skipped) VALUES ($1, $2, 't', 'a', 'b', now(), 1, 1, false)`, a.user, a.one)
	a.exec(`INSERT INTO play_queues (user_id, track_ids) VALUES ($1, ARRAY[$2, $3]::bigint[])`, a.user, a.one, a.far)
	a.exec(`INSERT INTO lyrics (track_id, synced, source) SELECT $1, false, 'none' WHERE NOT EXISTS (SELECT 1 FROM lyrics WHERE track_id = $1)`, a.one)
	a.exec(`INSERT INTO cover_reviews (album_id, art_rev, reviewed_by) VALUES ($1, 0, $2)`, a.album, a.other)
	a.exec(`INSERT INTO playback_devices (user_id, device_id, name, kind, track_id) VALUES ($1, 'd', 'n', 'phone', $2)`, a.user, a.two)
	a.exec(`INSERT INTO wanted_albums (release_group_mbid, title, artist_name, status, requested_by) VALUES ($1, 'Best', 'A', 'imported', $2)`, delGroup, a.user)
	a.exec(`INSERT INTO downloads (release_group_mbid, title, guid, protocol, status) VALUES ($1, 'x', 'g', 'usenet', 'imported')`, delGroup)
	return a
}

// data is everything people did, and the rows it hangs on.
func (a *albumEnv) data() string {
	a.t.Helper()
	var parts []string
	for _, q := range []string{
		`SELECT id, path, album_id, artist_id FROM tracks`,
		`SELECT id, title, artist_id FROM albums`,
		`SELECT id, name FROM artists`,
		`SELECT * FROM likes`, `SELECT * FROM dislikes`, `SELECT * FROM track_ratings`, `SELECT * FROM bookmarks`,
		`SELECT * FROM album_likes`, `SELECT * FROM album_ratings`, `SELECT * FROM artist_likes`,
		`SELECT * FROM playlist_tracks`, `SELECT id, track_id FROM plays`, `SELECT user_id, track_ids FROM play_queues`,
		`SELECT track_id, source FROM lyrics`, `SELECT artist_id, bio_en FROM artist_info`, `SELECT * FROM artist_genres`,
		`SELECT * FROM cover_reviews`, `SELECT user_id, track_id FROM playback_devices`,
		`SELECT release_group_mbid, status FROM wanted_albums`, `SELECT id, status FROM downloads`, `SELECT release_group_mbid FROM deleted_albums`,
	} {
		var out string
		if err := a.pool.QueryRow(context.Background(), `SELECT coalesce(jsonb_agg(to_jsonb(x) ORDER BY to_jsonb(x)::text), '[]')::text FROM (`+q+`) x`).Scan(&out); err != nil {
			a.t.Fatalf("%s: %v", q, err)
		}
		parts = append(parts, q+" "+strings.ReplaceAll(out, a.root+"/", ""))
	}
	return strings.Join(parts, "\n")
}

func (a *albumEnv) delete() AlbumDeletion {
	a.t.Helper()
	d, err := a.svc.DeleteAlbum(context.Background(), a.album, a.user)
	if err != nil {
		a.t.Fatal(err)
	}
	return d
}

func (a *albumEnv) restore(run int64) {
	a.t.Helper()
	id, err := a.svc.RestoreAlbum(context.Background(), run)
	if err != nil || id != a.album {
		a.t.Fatalf("restore: %d %v", id, err)
	}
}

func (a *albumEnv) removedAlbums() []DeletedAlbum {
	a.t.Helper()
	l, err := a.svc.DeletedAlbums(context.Background())
	if err != nil {
		a.t.Fatal(err)
	}
	return l
}

func (a *albumEnv) unchanged(data string, files []string) {
	a.t.Helper()
	if got := a.data(); got != data {
		a.t.Errorf("data:\n%s\nwant\n%s", got, data)
	}
	if got := a.files(); !slices.Equal(got, files) {
		a.t.Errorf("files: %v, want %v", got, files)
	}
}

func TestDeleteAlbumAndRestore(t *testing.T) {
	a := newAlbumEnv(t)
	ctx := context.Background()
	data, files := a.data(), a.files()
	p, err := a.svc.AlbumDeletionPreview(ctx, a.album)
	if err != nil || p.Tracks != 2 || p.Bytes <= 0 || p.Playlists != 1 || p.Likes != 2 {
		t.Fatalf("preview: %+v %v", p, err)
	}
	if _, err := a.svc.AlbumDeletionPreview(ctx, 999999); !errors.Is(err, ErrNoAlbum) {
		t.Errorf("preview of nothing: %v", err)
	}
	if _, err := a.svc.DeleteAlbum(ctx, 999999, a.user); !errors.Is(err, ErrNoAlbum) {
		t.Errorf("delete nothing: %v", err)
	}
	d := a.delete()
	if d.ArtistGone {
		t.Error("the album artist has another album")
	}
	a.wantFiles(stayingDir+"01 Far.flac", TrashDir+"/"+itoa(d.RunID)+"/"+firstSong, TrashDir+"/"+itoa(d.RunID)+"/"+guestSong,
		TrashDir+"/"+itoa(d.RunID)+"/"+delDir+"01 One.lrc", TrashDir+"/"+itoa(d.RunID)+"/"+delDir+"cover.jpg")
	for q, want := range map[string]int64{
		`SELECT count(*) FROM tracks`: 1, `SELECT count(*) FROM albums`: 1, `SELECT count(*) FROM artists`: 1,
		`SELECT count(*) FROM likes`: 0, `SELECT count(*) FROM wanted_albums`: 0, `SELECT count(*) FROM deleted_albums`: 1,
		`SELECT count(*) FROM plays WHERE track_id IS NULL`: 1, `SELECT count(*) FROM playlist_tracks`: 1,
	} {
		if got := a.scalar(q); got != want {
			t.Errorf("%s: %d, want %d", q, got, want)
		}
	}
	if !slices.Equal(a.hooked, []string{delGroup}) {
		t.Errorf("hook: %v", a.hooked)
	}
	list := a.removedAlbums()
	if len(list) != 1 || list[0].ID != d.RunID || list[0].Title != "Best" || list[0].Artist != "A" || list[0].Tracks != 2 || list[0].Bytes != p.Bytes || list[0].RemovedBy != "A" {
		t.Errorf("list: %+v", list)
	}
	// It is not the admin's last run.
	if st, err := a.svc.Status(ctx); err != nil || st.Run != nil {
		t.Errorf("status: %+v %v", st.Run, err)
	}
	if err := a.svc.Undo(ctx); !errors.Is(err, ErrNothingToDo) {
		t.Errorf("undo: %v", err)
	}
	a.restore(d.RunID)
	a.unchanged(data, files)
	a.consistent()
	if len(a.removedAlbums()) != 0 {
		t.Error("still listed")
	}
	if _, err := a.svc.RestoreAlbum(ctx, d.RunID); !errors.Is(err, ErrNothingToDo) {
		t.Errorf("twice: %v", err)
	}
}

func TestRestoreAlbumKeepsWhatChangedSince(t *testing.T) {
	a := newAlbumEnv(t)
	artist := a.scalar(`SELECT artist_id FROM albums WHERE id = $1`, a.album)
	// Nothing else of the artist stays, so the artist goes too.
	a.exec(`DELETE FROM tracks WHERE id = $1`, a.far)
	a.exec(`DELETE FROM albums WHERE id <> $1`, a.album)
	if err := os.RemoveAll(a.path(stayingDir)); err != nil {
		t.Fatal(err)
	}
	a.exec(`INSERT INTO artist_ratings (user_id, artist_id, rating) VALUES ($1, $2, 3)`, a.user, artist)
	d := a.delete()
	if !d.ArtistGone {
		t.Fatal("the artist stayed")
	}
	// The artist is loaded again and the playlist is rewritten.
	a.song("A/New (2005)/01 New.flac", "New", "New", "", "1")
	a.index()
	now := a.scalar(`SELECT id FROM artists WHERE name = 'A'`)
	fresh := a.trackID("A/New (2005)/01 New.flac")
	a.exec(`DELETE FROM playlist_tracks`)
	a.exec(`INSERT INTO playlist_tracks (playlist_id, position, track_id) VALUES ($1, 0, $2)`, a.list, fresh)
	a.restore(d.RunID)
	if n := a.scalar(`SELECT artist_id FROM albums WHERE id = $1`, a.album); n != now || now == artist {
		t.Errorf("album artist %d, want the new one %d", n, now)
	}
	if n := a.scalar(`SELECT count(*) FROM artist_ratings WHERE artist_id = $1`, now); n != 1 {
		t.Errorf("artist rating: %d", n)
	}
	// Position 0 is taken: at the end. Position 2 is free.
	var got []int64
	rows, err := a.pool.Query(context.Background(), `SELECT track_id FROM playlist_tracks ORDER BY position`)
	if err != nil {
		t.Fatal(err)
	}
	got, err = pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil || !slices.Equal(got, []int64{fresh, a.one, a.two}) {
		t.Errorf("playlist: %v %v, want %v", got, err, []int64{fresh, a.one, a.two})
	}
}

// The same album was loaded again under other file names: the restored songs
// join it, and a play that was given to another song since stays there.
func TestRestoreAlbumJoinsItsSuccessor(t *testing.T) {
	a := newAlbumEnv(t)
	d := a.delete()
	a.exec(`UPDATE plays SET track_id = $1`, a.far)
	a.song("A/Best (2002) new/09 Nine.flac", "Nine", "Best", delGroup, "9")
	a.index()
	now := a.scalar(`SELECT album_id FROM tracks WHERE id = $1`, a.trackID("A/Best (2002) new/09 Nine.flac"))
	id, err := a.svc.RestoreAlbum(context.Background(), d.RunID)
	if err != nil || id != now || now == a.album {
		t.Fatalf("restore: %d %v, want %d", id, err, now)
	}
	if n := a.scalar(`SELECT count(*) FROM tracks WHERE album_id = $1`, now); n != 3 {
		t.Errorf("tracks: %d", n)
	}
	if n := a.scalar(`SELECT count(*) FROM album_likes WHERE album_id = $1`, now); n != 1 {
		t.Errorf("album likes: %d", n)
	}
	if n := a.scalar(`SELECT track_id FROM plays`); n != a.far {
		t.Errorf("a play set since was overwritten: %d", n)
	}
}

func TestRestoreAlbumRefusesATakenPlace(t *testing.T) {
	a := newAlbumEnv(t)
	d := a.delete()
	a.write(delDir+"cover.jpg", "other")
	data, files := a.data(), a.files()
	if _, err := a.svc.RestoreAlbum(context.Background(), d.RunID); !errors.Is(err, ErrExists) {
		t.Fatalf("restore: %v", err)
	}
	a.unchanged(data, files)
	if len(a.removedAlbums()) != 1 {
		t.Error("not restorable any more")
	}
}

func TestDeleteAlbumSharingAFolder(t *testing.T) {
	a := newAlbumEnv(t)
	a.song(delDir+"03 Else.flac", "Else", "Else", otherGrp, "3")
	a.index()
	data, files := a.data(), a.files()
	d := a.delete()
	for _, f := range []string{delDir + "03 Else.flac", delDir + "cover.jpg"} {
		if !a.exists(f) {
			t.Errorf("%s went", f)
		}
	}
	a.restore(d.RunID)
	a.unchanged(data, files)
}

func TestDeleteAlbumWithAMissingFile(t *testing.T) {
	a := newAlbumEnv(t)
	if err := os.Remove(a.path(guestSong)); err != nil {
		t.Fatal(err)
	}
	files := a.files()
	d := a.delete()
	if n := a.scalar(`SELECT count(*) FROM tracks`); n != 1 {
		t.Errorf("tracks: %d", n)
	}
	if _, err := a.svc.RestoreAlbum(context.Background(), d.RunID); err != nil {
		t.Fatal(err)
	}
	if got := a.files(); !slices.Equal(got, files) {
		t.Errorf("files: %v, want %v", got, files)
	}
}

func TestDeleteAlbumRefusesPathsItCannotMove(t *testing.T) {
	a := newAlbumEnv(t)
	a.exec(`UPDATE tracks SET path = '/etc/hostname' WHERE id = $1`, a.two)
	data, files := a.data(), a.files()
	if _, err := a.svc.DeleteAlbum(context.Background(), a.album, a.user); !errors.Is(err, ErrFileProblem) {
		t.Fatalf("delete: %v", err)
	}
	a.unchanged(data, files)
	if n := a.scalar(`SELECT count(*) FROM cleanup_runs`); n != 0 {
		t.Errorf("runs: %d", n)
	}
}

// failingFS refuses to move what fails names.
type failingFS struct {
	osFS
	fails func(from string) bool
}

func (f failingFS) Link(a, b string) error {
	if f.fails(a) {
		return syscall.EIO
	}
	return os.Link(a, b)
}

func (f failingFS) Rename(a, b string) error {
	if f.fails(a) {
		return syscall.EIO
	}
	return os.Rename(a, b)
}

func TestDeleteAlbumIsAllOrNothing(t *testing.T) {
	a := newAlbumEnv(t)
	data, files := a.data(), a.files()
	a.svc.disk = failingFS{fails: func(from string) bool { return from == a.path(guestSong) }}
	if _, err := a.svc.DeleteAlbum(context.Background(), a.album, a.user); err == nil {
		t.Fatal("no error")
	}
	a.unchanged(data, files)
	if n := a.scalar(`SELECT count(*) FROM cleanup_runs WHERE kind = 'delete' AND status = 'failed'`); n != 1 {
		t.Errorf("failed runs: %d", n)
	}
	if n := a.scalar(`SELECT count(*) FROM cleanup_undo`); n != 0 || len(a.hooked) != 0 {
		t.Errorf("%d steps, hook %v", n, a.hooked)
	}

	// A restore that fails leaves the album deleted and restorable.
	a.svc.disk = osFS{}
	d := a.delete()
	data2, files2 := a.data(), a.files()
	a.svc.disk = failingFS{fails: func(from string) bool { return strings.HasSuffix(from, "01 One.flac") && a.svc.inTrash(from) }}
	if _, err := a.svc.RestoreAlbum(context.Background(), d.RunID); err == nil {
		t.Fatal("no error")
	}
	a.unchanged(data2, files2)
	a.svc.disk = osFS{}
	a.restore(d.RunID)
	a.unchanged(data, files)
}

// die runs f until the nth file it moves, where the server dies.
func (a *albumEnv) die(n int, f func()) *foldFS {
	a.t.Helper()
	disk := &foldFS{root: a.root, native: true}
	disk.crash = func(string, string) {
		if n--; n == 0 {
			runtime.Goexit()
		}
	}
	a.svc.disk = disk
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
		a.t.Error("the server did not die")
	}()
	<-done
	return disk
}

func TestDeleteAlbumRecoversAfterACrash(t *testing.T) {
	for n := 1; n <= 4; n++ {
		a := newAlbumEnv(t)
		data, files := a.data(), a.files()
		a.restart(a.die(n, func() { _, _ = a.svc.DeleteAlbum(context.Background(), a.album, a.user) }))
		a.unchanged(data, files)
		if got := a.scalar(`SELECT count(*) FROM cleanup_runs WHERE status = 'failed'`); got != 1 {
			t.Errorf("crash at %d: failed runs %d", n, got)
		}
	}
}

func TestRestoreAlbumFinishesAfterACrash(t *testing.T) {
	a := newAlbumEnv(t)
	data, files := a.data(), a.files()
	d := a.delete()
	a.restart(a.die(3, func() { _, _ = a.svc.RestoreAlbum(context.Background(), d.RunID) }))
	a.unchanged(data, files)
	if got := a.scalar(`SELECT count(*) FROM cleanup_runs WHERE status = 'undone'`); got != 1 {
		t.Errorf("undone runs %d", got)
	}
	if got := a.scalar(`SELECT count(*) FROM cleanup_undo`); got != 0 {
		t.Errorf("%d steps left", got)
	}
}

func TestEmptiedTrashEndsRestore(t *testing.T) {
	a := newAlbumEnv(t)
	d := a.delete()
	if err := a.svc.EmptyTrash(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(a.removedAlbums()) != 0 {
		t.Error("still listed")
	}
	if _, err := a.svc.RestoreAlbum(context.Background(), d.RunID); !errors.Is(err, ErrNothingToDo) {
		t.Errorf("restore: %v", err)
	}
}

func TestDeletedAlbumsOutliveOtherRuns(t *testing.T) {
	a := newAlbumEnv(t)
	d := a.delete()
	for range 6 {
		a.exec(`INSERT INTO cleanup_runs (kind, category, status) VALUES ('apply', 'tags', 'done')`)
	}
	a.scan(false) // a new plan forgets old runs
	if len(a.removedAlbums()) != 1 {
		t.Fatal("the deleted album is gone")
	}
	a.restore(d.RunID)
	a.scan(false)
	if n := a.scalar(`SELECT count(*) FROM cleanup_runs WHERE kind = 'delete'`); n != 0 {
		t.Errorf("%d finished deletions kept", n)
	}
}

func TestDeleteAlbumWaitsForItsImport(t *testing.T) {
	a := newAlbumEnv(t)
	data, files := a.data(), a.files()
	a.exec(`UPDATE downloads SET status = 'importing'`)
	if _, err := a.svc.DeleteAlbum(context.Background(), a.album, a.user); !errors.Is(err, ErrBusy) {
		t.Errorf("while importing: %v", err)
	}
	a.exec(`UPDATE downloads SET status = 'imported'`)
	a.unchanged(data, files)
}

func TestDeleteOneOfTwoCopiesKeepsItWanted(t *testing.T) {
	a := newAlbumEnv(t)
	a.song("A/Best again (2002)/01 One.flac", "One", "Best again", delGroup, "1")
	a.index()
	d := a.delete()
	if n := a.scalar(`SELECT count(*) FROM wanted_albums`); n != 1 {
		t.Errorf("wanted: %d", n)
	}
	if n := a.scalar(`SELECT count(*) FROM deleted_albums`); n != 0 || len(a.hooked) != 0 {
		t.Errorf("blocked %d, hook %v", n, a.hooked)
	}
	a.restore(d.RunID)
	if n := a.scalar(`SELECT count(*) FROM downloads`); n != 1 {
		t.Errorf("downloads: %d", n)
	}
}

// Every table that points at tracks, albums or artists has to be looked at when
// an album is deleted: a new one has to be added to the snapshot, or here.
func TestAlbumSnapshotCoversEveryReference(t *testing.T) {
	e := newEnv(t)
	// artists.merged_into is worked out again from the names (artistnames).
	derived := []string{"track_similarity", "track_similarity_checked", "track_popularity", "mix_tracks", "artist_similarity", "artists"}
	known := append([]string{"tracks", "albums", "lyrics"}, derived...)
	for _, p := range perUser {
		known = append(known, p.table)
	}
	for _, p := range placed {
		known = append(known, p.table)
	}
	known = append(append(known, albumTables...), artistTables...)
	rows, err := e.pool.Query(context.Background(), `
		SELECT DISTINCT conrelid::regclass::text FROM pg_constraint
		 WHERE contype = 'f' AND confrelid IN ('tracks'::regclass, 'albums'::regclass, 'artists'::regclass)`)
	if err != nil {
		t.Fatal(err)
	}
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range tables {
		if !slices.Contains(known, filepath.Base(table)) {
			t.Errorf("%s is not covered", table)
		}
	}
}

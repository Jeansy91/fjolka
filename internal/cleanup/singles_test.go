package cleanup

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jeansy91/fjolka/internal/settings"
)

func TestCoverSingle(t *testing.T) {
	track := func(id int64, title string, ms int, mod ...func(*song)) *song {
		s := &song{id: id, title: title, artist: "A", durationMS: ms}
		for _, m := range mod {
			m(s)
		}
		return s
	}
	lossless := func(s *song) { s.lossless = true }
	recording := func(id string) func(*song) { return func(s *song) { s.mbid = id } }
	al := func(id int64, primary string, songs ...*song) *libAlbum {
		return &libAlbum{id: id, title: "Album", artistID: 1, artist: "A", primary: primary, songs: songs}
	}
	with := func(a *libAlbum, mod func(*libAlbum)) *libAlbum { mod(a); return a }
	one := func() *libAlbum { return al(1, "Single", track(1, "One", 200000)) }
	for _, c := range []struct {
		name   string
		single *libAlbum
		albums []*libAlbum
		want   []int64 // album tracks, nil: the single stays
	}{
		{"same song", one(), []*libAlbum{al(2, "Album", track(10, "One (Remastered)", 203000))}, []int64{10}},
		{"b-side keeps", al(1, "Single", track(1, "One", 200000), track(2, "B-Side", 100000)), []*libAlbum{al(2, "Album", track(10, "One", 200000))}, nil},
		{"remix keeps", al(1, "Single", track(1, "One", 200000), track(2, "One (Club Remix)", 200000)), []*libAlbum{al(2, "Album", track(10, "One", 200000))}, nil},
		{"length differs", one(), []*libAlbum{al(2, "Album", track(10, "One", 205001))}, nil},
		{"length unknown", one(), []*libAlbum{al(2, "Album", track(10, "One", 0))}, nil},
		{"lossless single, lossy album", al(1, "Single", track(1, "One", 200000, lossless)), []*libAlbum{al(2, "Album", track(10, "One", 200000))}, nil},
		{"live album", one(), []*libAlbum{with(al(2, "Album", track(10, "One", 200000)), func(a *libAlbum) { a.secondary = []string{"live"} })}, nil},
		{"compilation counts", one(), []*libAlbum{with(al(2, "Album", track(10, "One", 200000)), func(a *libAlbum) { a.secondary = []string{"Compilation"} })}, []int64{10}},
		{"other artist", one(), []*libAlbum{with(al(2, "Album", track(10, "One", 200000)), func(a *libAlbum) { a.artistID = 2 })}, nil},
		{"same artist by id", with(one(), func(a *libAlbum) { a.artistMBID = "x" }), []*libAlbum{with(al(2, "Album", track(10, "One", 200000)), func(a *libAlbum) { a.artistID, a.artistMBID = 2, "x" })}, []int64{10}},
		{"two albums", al(1, "Single", track(1, "One", 200000), track(2, "Two", 100000)),
			[]*libAlbum{al(2, "Album", track(10, "One", 200000)), al(3, "Album", track(20, "Two", 100000))}, []int64{10, 20}},
		{"recording first", al(1, "Single", track(1, "One", 200000, recording("r"))),
			[]*libAlbum{al(2, "Album", track(10, "One", 200000), track(11, "Other name", 204000, recording("r")))}, []int64{11}},
		{"one album track serves one", al(1, "Single", track(1, "One", 200000), track(2, "One", 204000)), []*libAlbum{al(2, "Album", track(10, "One", 202000))}, nil},
		{"the second moves over", al(1, "Single", track(1, "One", 200000), track(2, "One", 196000)),
			[]*libAlbum{al(2, "Album", track(10, "One", 200000), track(11, "One", 204000))}, []int64{11, 10}},
		{"unknown type", with(one(), func(a *libAlbum) { a.primary = "" }), []*libAlbum{al(2, "Album", track(10, "One", 200000))}, nil},
		{"EP is no album", one(), []*libAlbum{al(2, "EP", track(10, "One", 200000))}, nil},
		{"EP on an album", al(1, "EP", track(1, "One", 200000)), []*libAlbum{al(2, "Album", track(10, "One", 200000))}, []int64{10}},
		{"EP on an EP", al(1, "EP", track(1, "One", 200000)), []*libAlbum{al(2, "EP", track(10, "One", 200000))}, nil},
		{"album is never covered", al(1, "Album", track(1, "One", 200000)), []*libAlbum{al(2, "Album", track(10, "One", 200000))}, nil},
		{"clean album, explicit single", with(one(), func(a *libAlbum) { a.title = "One (Explicit)" }),
			[]*libAlbum{with(al(2, "Album", track(10, "One", 200000)), func(a *libAlbum) { a.title = "Album (Clean Version)" })}, nil},
		{"clean track, explicit track", al(1, "Single", track(1, "One (Explicit)", 200000)), []*libAlbum{al(2, "Album", track(10, "One (Clean)", 200000))}, nil},
		{"no tracks", al(1, "Single"), []*libAlbum{al(2, "Album", track(10, "One", 200000))}, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			pairs, ok := coverSingle(c.single, c.albums)
			var got []int64
			for _, p := range pairs {
				got = append(got, p.track.id)
			}
			if ok != (c.want != nil) || !slices.Equal(got, c.want) {
				t.Errorf("got %v %v, want %v", ok, got, c.want)
			}
		})
	}
}

const (
	singleGroup = "aaaaaaaa-0000-4000-8000-000000000001"
	albumGroup  = "aaaaaaaa-0000-4000-8000-000000000002"
	otherGroup  = "aaaaaaaa-0000-4000-8000-000000000003"

	singleDir = "A/One (2001)/"
	albumDir  = "A/Best (2002)/"
)

type singleEnv struct {
	*env
	user  int64
	types map[string]string // what "MusicBrainz" knows
}

func newSingleEnv(t *testing.T) *singleEnv {
	t.Helper()
	d := &singleEnv{types: map[string]string{singleGroup: "Single", albumGroup: "Album", otherGroup: "Single"}}
	e := newEnv(t, func(o *Options) {
		o.Settings = settings.New(o.Pool)
		o.SinglesRetry = 20 * time.Millisecond
		o.OriginalDate = func(ctx context.Context, group string, cachedOnly bool) (string, bool) {
			if typ := d.types[group]; typ != "" && !cachedOnly {
				if _, err := o.Pool.Exec(ctx, `INSERT INTO catalog_release_groups (mbid, title, primary_type) VALUES ($1, 't', $2) ON CONFLICT DO NOTHING`, group, typ); err != nil {
					t.Error(err)
				}
			}
			return "", false
		}
	})
	d.env = e
	if err := e.pool.QueryRow(context.Background(), `INSERT INTO users (username, username_key, display_name, password_hash, role) VALUES ('a','a','A','x','user') RETURNING id`).Scan(&d.user); err != nil {
		t.Fatal(err)
	}
	return d
}

func (d *singleEnv) exec(q string, args ...any) {
	d.t.Helper()
	if _, err := d.pool.Exec(context.Background(), q, args...); err != nil {
		d.t.Fatal(err)
	}
}

func (d *singleEnv) song(rel, title, album, group, track string) {
	d.t.Helper()
	d.audio(rel, map[string]string{"title": title, "artist": "A", "album": album, "date": "2000", "track": track, "MUSICBRAINZ_RELEASEGROUPID": group})
}

// theSingle is a liked, played, listed two track single with a cover.
func (d *singleEnv) theSingle() {
	d.t.Helper()
	d.song(singleDir+"01 One.flac", "One", "One", singleGroup, "1")
	d.song(singleDir+"02 Two.flac", "Two", "One", singleGroup, "2")
	d.write(singleDir+"cover.jpg", "jpeg")
	d.write(singleDir+"01 One.lrc", "words")
	d.index()
	id := d.trackID(singleDir + "01 One.flac")
	d.exec(`INSERT INTO likes (user_id, track_id) VALUES ($1, $2)`, d.user, id)
	d.exec(`INSERT INTO plays (user_id, track_id, title, artist, album, started_at, played_ms, duration_ms, skipped) VALUES ($1, $2, 't', 'a', 'b', now(), 1, 1, false)`, d.user, id)
	var list int64
	if err := d.pool.QueryRow(context.Background(), `INSERT INTO playlists (user_id, name) VALUES ($1, 'p') RETURNING id`, d.user).Scan(&list); err != nil {
		d.t.Fatal(err)
	}
	d.exec(`INSERT INTO playlist_tracks (playlist_id, position, track_id) VALUES ($1, 0, $2)`, list, id)
	d.exec(`INSERT INTO album_likes (user_id, album_id) SELECT $1, album_id FROM tracks WHERE id = $2`, d.user, id)
}

func (d *singleEnv) theAlbum() {
	d.t.Helper()
	d.song(albumDir+"01 One.flac", "One", "Best", albumGroup, "1")
	d.song(albumDir+"02 Two.flac", "Two", "Best", albumGroup, "2")
	d.index()
}

func (d *singleEnv) knownTypes() {
	d.exec(`INSERT INTO catalog_release_groups (mbid, title, primary_type) VALUES ($1, 's', 'Single'), ($2, 'a', 'Album') ON CONFLICT DO NOTHING`, singleGroup, albumGroup)
}

// state is what hangs on the library's tracks and albums.
func (d *singleEnv) state() string {
	d.t.Helper()
	var out string
	err := d.pool.QueryRow(context.Background(), `SELECT jsonb_build_object(
		'likes', (SELECT jsonb_agg(t.path) FROM likes x JOIN tracks t ON t.id = x.track_id),
		'plays', (SELECT jsonb_agg(t.path) FROM plays x JOIN tracks t ON t.id = x.track_id),
		'playlist', (SELECT jsonb_agg(t.path) FROM playlist_tracks x JOIN tracks t ON t.id = x.track_id),
		'albumLikes', (SELECT jsonb_agg(al.title) FROM album_likes x JOIN albums al ON al.id = x.album_id),
		'albums', (SELECT jsonb_agg(jsonb_build_array(title, track_count) ORDER BY title) FROM albums),
		'tracks', (SELECT jsonb_agg(jsonb_build_array(id, path, album_id) ORDER BY id) FROM tracks))::text`).Scan(&out)
	if err != nil {
		d.t.Fatal(err)
	}
	return strings.ReplaceAll(out, d.root+"/", "")
}

// removed checks that the single is gone and its data on the album.
func (d *singleEnv) removed() {
	d.t.Helper()
	for _, f := range []string{singleDir + "01 One.flac", singleDir + "02 Two.flac", singleDir + "cover.jpg", "A/One (2001)", albumDir + "cover.jpg"} {
		if d.exists(f) {
			d.t.Errorf("%s is there: %v", f, d.files())
		}
	}
	state := d.state()
	for _, want := range []string{
		`"likes": ["` + albumDir + `01 One.flac"]`, `"plays": ["` + albumDir + `01 One.flac"]`,
		`"playlist": ["` + albumDir + `01 One.flac"]`, `"albumLikes": ["Best"]`, `["Best", 2]`,
	} {
		if !strings.Contains(state, want) {
			d.t.Errorf("want %s in %s", want, state)
		}
	}
	if strings.Contains(state, `["One", `) {
		d.t.Errorf("the single's album row is still there: %s", state)
	}
	if b, _ := os.ReadFile(d.path(albumDir + "01 One.lrc")); string(b) != "words" {
		d.t.Errorf("lyrics: %v", d.files())
	}
	d.consistent()
}

func (d *singleEnv) asBefore(state string, files []string) {
	d.t.Helper()
	if got := d.files(); !slices.Equal(got, files) {
		d.t.Errorf("files: %v, want %v", got, files)
	}
	if got := d.state(); got != state {
		d.t.Errorf("data:\n%s\nwant\n%s", got, state)
	}
}

// arrive tells the service about an album folder and works off the queue.
func (d *singleEnv) arrive(dirs ...string) {
	d.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); d.svc.RunSingles(ctx) }()
	for _, dir := range dirs {
		d.svc.AlbumArrived(ctx, d.path(strings.TrimSuffix(dir, "/")))
	}
	d.drained()
	cancel()
	<-done
}

func (d *singleEnv) queued() (n int) {
	d.t.Helper()
	if err := d.pool.QueryRow(context.Background(), `SELECT count(*) FROM singles_queue`).Scan(&n); err != nil {
		d.t.Fatal(err)
	}
	return n
}

func (d *singleEnv) drained() {
	d.t.Helper()
	for range 500 {
		if d.queued() == 0 {
			d.idle()
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	d.t.Fatal("the queue was not worked off")
}

func (d *singleEnv) list() Singles {
	d.t.Helper()
	l, err := d.svc.Singles(context.Background())
	if err != nil {
		d.t.Fatal(err)
	}
	return l
}

func TestSinglesScanApplyUndo(t *testing.T) {
	for _, c := range []struct{ typ, category, other string }{{"Single", CatSingles, CatEPs}, {"EP", CatEPs, CatSingles}} {
		t.Run(c.typ, func(t *testing.T) { testScanApplyUndo(t, c.typ, c.category, c.other) })
	}
}

// notes are the EPs that automatic downloads leave out.
func (d *singleEnv) notes() (out string) {
	d.t.Helper()
	if err := d.pool.QueryRow(context.Background(), `SELECT coalesce(string_agg(concat_ws(' ', title, artist_name, removed, albums->0->>'title', jsonb_array_length(albums)), ';'), '') FROM skipped_eps`).Scan(&out); err != nil {
		d.t.Fatal(err)
	}
	return out
}

// testScanApplyUndo runs theSingle as a release of the type typ.
func testScanApplyUndo(t *testing.T, typ, category, other string) {
	d := newSingleEnv(t)
	d.types[singleGroup] = typ
	d.theSingle()
	d.theAlbum()
	// Enough more songs that the album looks like one before its type is known.
	for i, title := range []string{"Three", "Four", "Five", "Six", "Seven"} {
		d.song(albumDir+"0"+itoa(int64(i+3))+" "+title+".flac", title, "Best", albumGroup, itoa(int64(i+3)))
	}
	d.index()
	state, files := d.state(), d.files()
	d.scan(false) // the types are looked up
	if got := d.items(other, ""); len(got) != 0 {
		t.Fatalf("%s: %+v", other, got)
	}
	items := d.items(category, "")
	if len(items) != 1 || items[0].Path != strings.TrimSuffix(singleDir, "/") {
		t.Fatalf("items: %+v", items)
	}
	det := detailOf(t, items[0])
	if det["title"] != "One" || det["artist"] != "A" || det["bytes"].(float64) <= 0 || len(det["songs"].([]any)) != 2 ||
		det["songs"].([]any)[0].(map[string]any)["album"] != "Best" {
		t.Errorf("detail: %v", det)
	}
	d.apply(category)
	if d.exists("A/One (2001)") || d.exists(albumDir+"cover.jpg") || strings.Contains(d.state(), `["One", `) ||
		!strings.Contains(d.state(), `"albumLikes": ["Best"]`) || !strings.Contains(d.state(), `"likes": ["`+albumDir+`01 One.flac"]`) {
		t.Errorf("after apply: %v %s", d.files(), d.state())
	}
	d.consistent()
	st, _ := d.svc.Status(context.Background())
	if st.Counts[category].Applied != 1 || !st.Run.Undoable || !strings.Contains(string(st.Run.Summary), `"`+category+`": 1`) ||
		!strings.Contains(string(st.Run.Summary), `"`+other+`": 0`) {
		t.Errorf("status: %+v %s", st.Counts[category], st.Run.Summary)
	}
	want := ""
	if category == CatEPs {
		want = "One A t Best 1"
	}
	if got := d.notes(); got != want {
		t.Errorf("noted: %q, want %q", got, want)
	}
	d.undo()
	if got := d.notes(); got != "" {
		t.Errorf("noted after the undo: %q", got)
	}
	d.asBefore(state, files)
	d.consistent()
}

func TestSinglesApplyIsAllOrNothing(t *testing.T) {
	for _, c := range []struct {
		name  string
		spoil func(d *singleEnv)
	}{
		{"an album file is missing", func(d *singleEnv) {
			if err := os.Remove(d.path(albumDir + "02 Two.flac")); err != nil {
				d.t.Fatal(err)
			}
		}},
		// The trash has no room for the cover, after both tracks went.
		{"a later step fails", func(d *singleEnv) { d.write(TrashDir+"/1/"+singleDir+"cover.jpg", "in the way") }},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := newSingleEnv(t)
			d.theSingle()
			d.theAlbum()
			d.scan(false)
			c.spoil(d)
			state, files := d.state(), d.files()
			d.apply(CatSingles)
			st, _ := d.svc.Status(context.Background())
			if st.Counts[CatSingles].Failed != 1 || st.Run.Undoable {
				t.Errorf("counts: %+v, run %+v", st.Counts[CatSingles], st.Run)
			}
			d.asBefore(state, files)
		})
	}
}

func TestSinglesAfterAnImport(t *testing.T) {
	d := newSingleEnv(t)
	d.theSingle()
	d.theAlbum()
	// An older single that the arriving album has nothing of.
	d.song("A/Older/01 Old.flac", "Old", "Older", otherGroup, "1")
	d.song("A/Back (1999)/01 Old.flac", "Old", "Back", "aaaaaaaa-0000-4000-8000-000000000004", "1")
	d.types["aaaaaaaa-0000-4000-8000-000000000004"] = "Album"
	d.index()
	d.exec(`INSERT INTO catalog_release_groups (mbid, title, primary_type) VALUES ('aaaaaaaa-0000-4000-8000-000000000004', 'b', 'Album')`)
	d.scan(false)
	// The admin's own run.
	d.write("A/Best (2002)/99 Gone.lrc", "x")
	d.scan(false)
	withGone := d.files()
	d.apply(CatOrphans)
	state := d.state()

	d.arrive(albumDir)
	d.removed()
	if !d.exists("A/Older/01 Old.flac") {
		t.Fatal("an older single was touched")
	}
	l := d.list()
	if !l.Auto || len(l.Removed) != 1 {
		t.Fatalf("list: %+v", l)
	}
	if r := l.Removed[0]; r.Title != "One" || r.Artist != "A" || r.Album != "Best" || r.AlbumID == 0 || r.Tracks != 2 || r.RemovedAt.IsZero() {
		t.Errorf("removed: %+v", r)
	}
	st, _ := d.svc.Status(context.Background())
	if st.Run == nil || st.Run.Category != CatOrphans || !st.Run.Undoable {
		t.Errorf("the admin's run: %+v", st.Run)
	}
	d.undo()
	if !d.exists("A/Best (2002)/99 Gone.lrc") {
		t.Error("the admin's run was not undone")
	}

	if err := d.svc.RestoreSingle(context.Background(), l.Removed[0].ID); err != nil {
		t.Fatal(err)
	}
	d.idle()
	d.asBefore(state, withGone)
	d.consistent()
	if got := d.list().Removed; len(got) != 0 {
		t.Errorf("still listed: %+v", got)
	}
	if err := d.svc.RestoreSingle(context.Background(), l.Removed[0].ID); !errors.Is(err, ErrNothingToDo) {
		t.Errorf("restored twice: %v", err)
	}
	// Not removed again, also after a new scan dropped old runs.
	d.scan(false)
	d.arrive(albumDir, singleDir)
	d.asBefore(state, withGone)
}

func TestArrivingSingle(t *testing.T) {
	d := newSingleEnv(t)
	d.theAlbum()
	d.theSingle()
	d.arrive(singleDir)
	d.removed()
	if err := d.svc.EmptyTrash(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := d.list().Removed; len(got) != 0 {
		t.Errorf("restorable after emptying the trash: %+v", got)
	}
	var n int
	if err := d.pool.QueryRow(context.Background(), `SELECT count(*) FROM cleanup_undo`).Scan(&n); err != nil || n != 0 {
		t.Errorf("%d undo steps left, %v", n, err)
	}
}

// The removal of EPs after imports is off until switched on, and has its own
// list and restore.
func TestEPsAfterAnImport(t *testing.T) {
	d := newSingleEnv(t)
	d.types[singleGroup] = "EP"
	d.theSingle()
	d.theAlbum()
	ctx := context.Background()
	state, files := d.state(), d.files()
	d.arrive(albumDir, singleDir)
	d.asBefore(state, files)
	eps := func() Singles {
		t.Helper()
		l, err := d.svc.EPs(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	if eps().Auto || !d.list().Auto {
		t.Fatalf("defaults: eps %v, singles %v", eps().Auto, d.list().Auto)
	}
	if err := d.svc.SetAutoEPs(ctx, true); err != nil {
		t.Fatal(err)
	}
	// One somebody asked for stays; one that was loaded automatically goes.
	d.exec(`INSERT INTO wanted_albums (release_group_mbid, title, status, source) VALUES ($1, 'One', 'imported', 'request')`, singleGroup)
	for _, source := range []string{"request", "playlist"} {
		d.exec(`UPDATE wanted_albums SET source = $1`, source)
		d.arrive(albumDir, singleDir)
		d.asBefore(state, files)
	}
	d.exec(`UPDATE wanted_albums SET source = 'new_release'`)
	d.arrive(albumDir)
	d.removed()
	l := eps()
	if !l.Auto || len(l.Removed) != 1 || l.Removed[0].Album != "Best" || l.Removed[0].Tracks != 2 || len(d.list().Removed) != 0 {
		t.Fatalf("lists: %+v %+v", l, d.list())
	}
	if got := d.notes(); got != "One A t Best 1" {
		t.Errorf("noted: %q", got)
	}
	if err := d.svc.RestoreSingle(ctx, l.Removed[0].ID); !errors.Is(err, ErrNothingToDo) {
		t.Errorf("restored as a single: %v", err)
	}
	if err := d.svc.RestoreEP(ctx, l.Removed[0].ID); err != nil {
		t.Fatal(err)
	}
	d.idle()
	d.asBefore(state, files)
	if got := d.notes(); got != "" {
		t.Errorf("noted after the restore: %q", got)
	}
	d.arrive(albumDir, singleDir)
	d.asBefore(state, files)

	// The songs of an EP that is not here are looked up on the albums.
	refs := []SongRef{{Title: "Two", Artist: "A", DurationMS: d.lengthOf("Two")}, {Title: "One", Artist: "A", DurationMS: d.lengthOf("One")}}
	d.exec(`UPDATE artists SET mbid = $1`, otherGroup)
	on, ok, err := d.svc.CoveredBy(ctx, otherGroup, "Some EP", "A", refs)
	if err != nil || !ok || len(on) != 1 || on[0].Title != "Best" || on[0].ID == 0 {
		t.Errorf("covered: %+v %v %v", on, ok, err)
	}
	refs = append(refs, SongRef{Title: "Bonus", Artist: "A", DurationMS: 1000})
	if _, ok, err := d.svc.CoveredBy(ctx, otherGroup, "Some EP", "A", refs); err != nil || ok {
		t.Errorf("with a song of its own: %v %v", ok, err)
	}
}

func (d *singleEnv) lengthOf(title string) (ms int) {
	d.t.Helper()
	if err := d.pool.QueryRow(context.Background(), `SELECT max(duration_ms) FROM tracks WHERE title = $1`, title).Scan(&ms); err != nil {
		d.t.Fatal(err)
	}
	return ms
}

func TestSinglesSettingOffAndIgnored(t *testing.T) {
	d := newSingleEnv(t)
	d.theSingle()
	d.theAlbum()
	state, files := d.state(), d.files()
	ctx := context.Background()
	if err := d.svc.SetAutoSingles(ctx, false); err != nil {
		t.Fatal(err)
	}
	d.arrive(albumDir)
	d.asBefore(state, files)
	if d.list().Auto {
		t.Error("still on")
	}
	if err := d.svc.SetAutoSingles(ctx, true); err != nil {
		t.Fatal(err)
	}
	d.scan(false)
	if err := d.svc.Ignore(ctx, []int64{d.items(CatSingles, "")[0].ID}, true); err != nil {
		t.Fatal(err)
	}
	d.arrive(albumDir)
	d.asBefore(state, files)
}

func TestSinglesWaitForTheScanner(t *testing.T) {
	d := newSingleEnv(t)
	d.theSingle()
	d.theAlbum()
	release, err := d.sc.Hold()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); d.svc.RunSingles(ctx) }()
	defer func() { cancel(); <-done }()
	d.svc.AlbumArrived(ctx, d.path("A/Best (2002)"))
	time.Sleep(300 * time.Millisecond)
	var tries int
	if err := d.pool.QueryRow(ctx, `SELECT tries FROM singles_queue`).Scan(&tries); err != nil || tries != 0 {
		t.Fatalf("tries %d, %v", tries, err)
	}
	release()
	d.drained()
	d.removed()
}

func TestSinglesRecoverAfterACrash(t *testing.T) {
	d := newSingleEnv(t)
	d.theSingle()
	d.theAlbum()
	d.knownTypes()
	state, files := d.state(), d.files()
	d.arrive(albumDir)
	d.removed()
	// As if the server had died before the run was finished.
	d.exec(`UPDATE cleanup_runs SET status = 'running' WHERE kind = 'auto'`)
	d.exec(`INSERT INTO skipped_eps (release_group_mbid, removed, run_id) SELECT $1, true, id FROM cleanup_runs`, singleGroup)
	d.restart(&foldFS{root: d.root})
	d.asBefore(state, files)
	var status string
	var n int
	if err := d.pool.QueryRow(context.Background(), `SELECT status, (SELECT count(*) FROM cleanup_undo) FROM cleanup_runs`).Scan(&status, &n); err != nil || status != "failed" || n != 0 {
		t.Errorf("run %s, %d steps, %v", status, n, err)
	}
	if got := d.notes(); got != "" {
		t.Errorf("noted: %q", got)
	}
}

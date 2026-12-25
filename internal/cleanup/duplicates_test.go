package cleanup

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

const (
	wrong = "Old/X (2000)/"
	right = "A/X (2000)/"
)

type dupEnv struct {
	*env
	source, target int64
	user           int64
}

// duplicate builds a title twice: in a wrong folder, and at the place the
// template wants (with the extension ext), and gives both some history.
func duplicate(t *testing.T, ext string, targetSeconds string) *dupEnv {
	t.Helper()
	e := newEnv(t)
	tags := map[string]string{"title": "One", "artist": "A", "album": "X", "date": "2000", "track": "1"}
	e.audio(wrong+"one.flac", tags)
	if targetSeconds == "" {
		e.audio(right+"01 One"+ext, tags)
	} else {
		e.audio(right+"01 One"+ext, tags, "-af", "apad=whole_dur="+targetSeconds)
	}
	e.write(wrong+"one.lrc", "source lyrics")
	e.write(wrong+"cover.jpg", "jpeg")
	e.index()
	d := &dupEnv{env: e, source: e.trackID(wrong + "one.flac"), target: e.trackID(right + "01 One" + ext)}
	ctx := context.Background()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := e.pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.pool.QueryRow(ctx, `INSERT INTO users (username, username_key, display_name, password_hash, role) VALUES ('a','a','A','x','user') RETURNING id`).Scan(&d.user); err != nil {
		t.Fatal(err)
	}
	var list int64
	if err := e.pool.QueryRow(ctx, `INSERT INTO playlists (user_id, name) VALUES ($1, 'p') RETURNING id`, d.user).Scan(&list); err != nil {
		t.Fatal(err)
	}
	// The source is liked, rated, played and in a playlist with the other one.
	exec(`INSERT INTO likes (user_id, track_id) VALUES ($1, $2)`, d.user, d.source)
	exec(`INSERT INTO track_ratings (user_id, track_id, rating) VALUES ($1, $2, 5), ($1, $3, 2)`, d.user, d.source, d.target)
	exec(`INSERT INTO plays (user_id, track_id, title, artist, album, started_at, played_ms, duration_ms, skipped) VALUES ($1, $2, 't', 'a', 'b', now(), 1, 1, false)`, d.user, d.source)
	exec(`INSERT INTO playlist_tracks (playlist_id, position, track_id) VALUES ($1, 0, $2), ($1, 1, $3)`, list, d.source, d.target)
	exec(`INSERT INTO play_queues (user_id, track_ids) VALUES ($1, ARRAY[$2::bigint, $3::bigint])`, d.user, d.source, d.target)
	exec(`INSERT INTO album_likes (user_id, album_id) SELECT $1, album_id FROM tracks WHERE id = $2`, d.user, d.source)
	d.scan(false)
	return d
}

// userData is everything that hangs on the two tracks.
func (d *dupEnv) userData() string {
	d.t.Helper()
	var out string
	err := d.pool.QueryRow(context.Background(), `SELECT jsonb_build_object(
		'likes', (SELECT jsonb_agg(to_jsonb(x) ORDER BY track_id) FROM likes x),
		'ratings', (SELECT jsonb_agg(to_jsonb(x) ORDER BY track_id) FROM track_ratings x),
		'plays', (SELECT jsonb_agg(track_id ORDER BY id) FROM plays),
		'playlist', (SELECT jsonb_agg(track_id ORDER BY position) FROM playlist_tracks),
		'queue', (SELECT track_ids FROM play_queues),
		'albumLikes', (SELECT jsonb_agg(al.title ORDER BY al.id) FROM album_likes x JOIN albums al ON al.id = x.album_id),
		'tracks', (SELECT jsonb_agg(jsonb_build_array(id, path, album_id) ORDER BY id) FROM tracks))::text`).Scan(&out)
	if err != nil {
		d.t.Fatal(err)
	}
	return out
}

func (d *dupEnv) item() Item {
	d.t.Helper()
	items := d.items(CatRename, StatusDuplicate)
	if len(items) != 1 || items[0].Duplicate == nil {
		d.t.Fatalf("duplicates: %+v", items)
	}
	return items[0]
}

func (d *dupEnv) resolve(req Resolution) {
	d.t.Helper()
	if _, err := d.svc.Resolve(context.Background(), req); err != nil {
		d.t.Fatal(err)
	}
	d.idle()
}

// kept checks that one track is left, with everything on it.
func (d *dupEnv) kept(id int64, path string) {
	d.t.Helper()
	tr := d.tracks()
	if len(tr) != 1 || tr[id] != d.path(path) {
		d.t.Fatalf("tracks: %v, want %d at %s", tr, id, path)
	}
	var n int
	if err := d.pool.QueryRow(context.Background(), `SELECT (SELECT count(*) FROM likes WHERE track_id = $1) + (SELECT count(*) FROM plays WHERE track_id = $1)
		+ (SELECT count(*) FROM playlist_tracks WHERE track_id = $1) + (SELECT count(*) FROM track_ratings WHERE track_id = $1)
		+ (SELECT count(*) FROM album_likes JOIN tracks USING (album_id) WHERE tracks.id = $1)`, id).Scan(&n); err != nil {
		d.t.Fatal(err)
	}
	if n != 6 {
		d.t.Errorf("%d of 6 entries on the kept track: %s", n, d.userData())
	}
	d.consistent()
	d.sameRows(tr) // the scanner brings nothing back
}

func TestDuplicates(t *testing.T) {
	for _, c := range []struct{ name, ext, keep string }{
		{"keep source", ".flac", KeepSource},
		{"keep target", ".flac", KeepTarget},
		{"other format, keep source", ".mp3", KeepSource},
		{"other format, keep target", ".mp3", KeepTarget},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := duplicate(t, c.ext, "")
			it := d.item()
			want := map[string]string{".flac": "exists", ".mp3": "other_format"}[c.ext]
			cmp := it.Duplicate
			if cmp.Kind != want || cmp.Source.TrackID != d.source || cmp.Target.TrackID != d.target || cmp.Source.Size == 0 || cmp.Target.DurationMS == 0 || cmp.LengthDiffers {
				t.Errorf("comparison: %+v", cmp)
			}
			if c.ext == ".mp3" && cmp.Suggest != KeepSource || c.ext == ".flac" && cmp.Suggest != KeepTarget {
				t.Errorf("suggested %s", cmp.Suggest)
			}
			st, _ := d.svc.Status(context.Background())
			if st.Counts[CatRename].Duplicate != 1 || st.Counts[CatRename].Pending != 0 {
				t.Errorf("counts: %+v", st.Counts[CatRename])
			}
			if _, err := d.svc.Apply(context.Background(), CatRename, nil); !errors.Is(err, ErrNothingToDo) {
				t.Errorf("apply all took a duplicate: %v", err)
			}
			data, files := d.userData(), d.files()
			d.resolve(Resolution{IDs: []int64{it.ID}, Keep: c.keep})
			if c.keep == KeepSource {
				d.kept(d.source, right+"01 One.flac")
				if b, _ := os.ReadFile(d.path(right + "01 One.lrc")); string(b) != "source lyrics" {
					t.Error("the lyrics did not move along")
				}
				if !d.exists(right + "cover.jpg") {
					t.Error("the cover stayed behind")
				}
			} else {
				d.kept(d.target, right+"01 One"+c.ext)
				// The kept file had no lyrics, so it got the other's.
				if b, _ := os.ReadFile(d.path(right + "01 One.lrc")); string(b) != "source lyrics" {
					t.Errorf("lyrics: %v", d.files())
				}
			}
			if d.exists(wrong + "one.flac") {
				t.Error("the source is still there")
			}
			d.undo()
			if got := d.files(); !slices.Equal(got, files) {
				t.Errorf("after undo: %v, want %v", got, files)
			}
			if got := d.userData(); got != data {
				t.Errorf("data after undo:\n%s\nwant\n%s", got, data)
			}
			d.consistent()
			d.item() // a duplicate again
		})
	}
}

func TestKeptLyricsStay(t *testing.T) {
	d := duplicate(t, ".flac", "")
	d.write(right+"01 One.lrc", "target lyrics")
	d.resolve(Resolution{IDs: []int64{d.item().ID}, Keep: KeepTarget})
	if b, _ := os.ReadFile(d.path(right + "01 One.lrc")); string(b) != "target lyrics" {
		t.Error("the kept lyrics changed")
	}
	if b, err := os.ReadFile(d.path(TrashDir + "/1/" + wrong + "one.lrc")); err != nil || string(b) != "source lyrics" {
		t.Errorf("the other lyrics are not in the trash: %v", d.files())
	}
}

func TestDifferentLengthNeedsTheItem(t *testing.T) {
	d := duplicate(t, ".flac", "9")
	it := d.item()
	if !it.Duplicate.LengthDiffers {
		t.Fatalf("%+v", it.Duplicate)
	}
	folder := Resolution{From: "Old/X (2000)", To: "A/X (2000)", Keep: KeepTarget}
	for _, req := range []Resolution{folder, {IDs: []int64{it.ID}, Keep: KeepTarget}} {
		if _, err := d.svc.Resolve(context.Background(), req); !errors.Is(err, ErrNothingToDo) {
			t.Errorf("%+v: %v", req, err)
		}
	}
	folder.DifferentLength = true // a folder never takes it
	if _, err := d.svc.Resolve(context.Background(), folder); !errors.Is(err, ErrNothingToDo) {
		t.Errorf("folder: %v", err)
	}
	d.resolve(Resolution{IDs: []int64{it.ID}, Keep: KeepTarget, DifferentLength: true})
	d.kept(d.target, right+"01 One.flac")
}

func TestKeepFileWithoutTrack(t *testing.T) {
	d := duplicate(t, ".flac", "")
	ctx := context.Background()
	if _, err := d.pool.Exec(ctx, `DELETE FROM tracks WHERE id = $1`, d.target); err != nil {
		t.Fatal(err)
	}
	it := d.item()
	if it.Duplicate.Target.TrackID != 0 || it.Duplicate.Target.Size == 0 || it.Duplicate.Target.DurationMS == 0 {
		t.Errorf("target: %+v", it.Duplicate.Target)
	}
	d.resolve(Resolution{IDs: []int64{it.ID}, Keep: KeepTarget})
	tr := d.tracks()
	if len(tr) != 1 || tr[d.source] != d.path(right+"01 One.flac") {
		t.Fatalf("the track did not take over the file: %v", tr)
	}
	d.consistent()
	d.undo()
	if d.tracks()[d.source] != d.path(wrong+"one.flac") || !d.exists(wrong+"one.flac") {
		t.Errorf("after undo: %v %v", d.tracks(), d.files())
	}
}

func TestCrashWhileDiscarding(t *testing.T) {
	d := duplicate(t, ".flac", "")
	f := &foldFS{root: d.root}
	d.svc.disk = f
	data, files := d.userData(), d.files()
	it := d.item()
	// The audio is in the trash, its lyrics are about to follow to the kept file.
	f.crash = func(from, _ string) {
		if filepath.Ext(from) == ".lrc" {
			runtime.Goexit()
		}
	}
	d.write(right+"01 One.lrc", "kept")
	files = append(files, right+"01 One.lrc")
	slices.Sort(files)
	d.resolve(Resolution{IDs: []int64{it.ID}, Keep: KeepTarget})
	d.restart(f)
	if got := d.files(); !slices.Equal(got, files) {
		t.Errorf("after the restart: %v, want %v", got, files)
	}
	if got := d.userData(); got != data {
		t.Errorf("data:\n%s\nwant\n%s", got, data)
	}
	d.consistent()
}

func TestAnAlbumIsNotMixedWithAnotherFormat(t *testing.T) {
	e := newEnv(t)
	// Both targets are free at the scan; the second rename would mix the folder.
	tags := map[string]string{"title": "One", "artist": "A", "album": "X", "date": "2000", "track": "1"}
	e.audio("mp3/one.mp3", tags)
	e.audio("flac/one.flac", tags)
	// Two formats that lie together move together.
	two := map[string]string{"title": "Two", "artist": "A", "album": "X", "date": "2000", "track": "2"}
	e.audio("both/two.mp3", two)
	e.audio("both/two.flac", two)
	e.index()
	e.scan(false)
	e.apply(CatRename)
	st, _ := e.svc.Status(context.Background())
	if c := st.Counts[CatRename]; c.Applied != 3 || c.Duplicate != 1 {
		t.Errorf("counts %+v: %v", c, e.files())
	}
	items := e.items(CatRename, StatusDuplicate)
	if len(items) != 1 || items[0].Error != "other_format" {
		t.Fatalf("%+v", items)
	}
}

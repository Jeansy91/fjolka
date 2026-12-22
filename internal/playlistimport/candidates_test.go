package playlistimport

import (
	"context"
	"errors"
	"testing"

	"github.com/jeansy91/fjolka/internal/library"
)

func TestCandidates(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	imp := e.gapImport(2)
	e.setRow(imp.ID, 0, `status = 'not_found'`)
	lib := e.song("Band", "Song 0", "Live Album", 200000, rgTwo, "")
	e.setRow(imp.ID, 1, `status = 'missing', release_group_mbid = $3::uuid, rg_title = 'Album A', rg_artist = 'Band', rg_type = 'Album', rg_date = '2001-05-01'`, rgOne)
	if _, err := e.pool.Exec(ctx, `INSERT INTO wanted_albums (release_group_mbid, title, status) VALUES ($1, 'Wanted', 'wanted')`, rgN(5)); err != nil {
		t.Fatal(err)
	}
	e.mb.answers = []mbAnswer{{"Song", recordings(
		recording(recB, "Song 0", "Band",
			200000,
			rgN(7)+"|Clean Album|clean|Album|2000",
			rgN(5)+"|Wanted|explicit|Album|2002",
			rgOne+"|Album A||Single|2001-05-01",
			rgTwo+"|Live Album||Album|2003"),
	)}}

	res, err := e.svc.Candidates(ctx, e.anna, imp.ID, 0, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Query != "Band Song 0" || res.Current != nil {
		t.Errorf("%+v", res)
	}
	if len(res.Library) != 1 || res.Library[0].SongID != lib || res.Library[0].Album != "Live Album" || res.Library[0].AlbumID == 0 {
		t.Errorf("library %+v", res.Library)
	}
	if len(res.MusicBrainz) != 1 || res.MusicBrainz[0].MBID != recB {
		t.Fatalf("%+v", res.MusicBrainz)
	}
	var order []string
	st := map[string]CandidateGroup{}
	for _, g := range res.MusicBrainz[0].Groups {
		order = append(order, g.MBID)
		st[g.MBID] = g
	}
	// Albums before the single, explicit before plain, the clean edition last.
	want := []string{rgN(5), rgTwo, rgOne, rgN(7)}
	for i := range want {
		if i >= len(order) || order[i] != want[i] {
			t.Fatalf("order %v, want %v", order, want)
		}
	}
	if !st[rgN(5)].Explicit || st[rgN(5)].Status != "wanted" || !st[rgN(7)].Clean || st[rgTwo].Status != "library" || st[rgTwo].AlbumID == nil || st[rgOne].Status != "none" {
		t.Errorf("%+v", st)
	}
	// The second row has an album: it is the current one.
	res, err = e.svc.Candidates(ctx, e.anna, imp.ID, 1, "Song")
	if err != nil {
		t.Fatal(err)
	}
	if res.Query != "Song" || res.Current == nil || res.Current.MBID != rgOne || res.Current.Title != "Album A" || res.Current.Year == nil || *res.Current.Year != 2001 {
		t.Errorf("%+v", res.Current)
	}
	for _, g := range res.MusicBrainz[0].Groups {
		if g.Current != (g.MBID == rgOne) {
			t.Errorf("current %+v", g)
		}
	}

	// Only the owner; MusicBrainz trouble has its own errors.
	if _, err := e.svc.Candidates(ctx, e.bob, imp.ID, 0, ""); !errors.Is(err, library.ErrNotFound) {
		t.Errorf("other person: %v", err)
	}
	if _, err := e.svc.Candidates(ctx, e.anna, imp.ID, 9, ""); !errors.Is(err, library.ErrNotFound) {
		t.Errorf("unknown row: %v", err)
	}
	e.mb.status = 503
	if _, err := e.svc.Candidates(ctx, e.anna, imp.ID, 0, "Other words"); !errors.Is(err, ErrMBBusy) {
		t.Errorf("busy: %v", err)
	}
	e.mb.status = 500
	if _, err := e.svc.Candidates(ctx, e.anna, imp.ID, 0, "More words"); !errors.Is(err, ErrLookupFailed) {
		t.Errorf("failed: %v", err)
	}
	e.svc.online = false
	if _, err := e.svc.Candidates(ctx, e.anna, imp.ID, 0, "Third words"); !errors.Is(err, ErrOffline) {
		t.Errorf("offline: %v", err)
	}
}

func rowOf(t *testing.T, e *env, id int64, pos int) (status string, song *int64, rec, group *string, inserted bool, title string) {
	t.Helper()
	if err := e.pool.QueryRow(context.Background(), `
		SELECT status, song_id, recording_mbid::text, release_group_mbid::text, inserted, rg_title
		  FROM playlist_import_tracks WHERE import_id = $1 AND position = $2`, id, pos).Scan(&status, &song, &rec, &group, &inserted, &title); err != nil {
		t.Fatal(err)
	}
	return
}

func TestChoose(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	imp := e.gapImport(6)
	for i := 0; i < 5; i++ {
		e.setRow(imp.ID, i, `status = 'not_found', attempts = 3`)
	}
	e.setRow(imp.ID, 5, `status = 'matched', inserted = true, song_id = $3`, e.song("Band", "Song 5", "Al", 1000, "", ""))
	e.mb.answers = []mbAnswer{{recB, recordings(recording(recB, "Song 0", "Band", 200000,
		rgOne+"|Album A||Album|2001", rgTwo+"|Album B||Album|2002", rgN(9)+"|Album C||Album|2003"))}}

	// A song of the library.
	song := e.song("Band", "Other title", "Al", 200000, "", recC)
	if err := e.svc.Choose(ctx, e.anna, imp.ID, 0, Choice{SongID: song}); err != nil {
		t.Fatal(err)
	}
	status, sid, rec, group, ins, _ := rowOf(t, e, imp.ID, 0)
	if status != StatusMatched || sid == nil || *sid != song || rec == nil || *rec != recC || group != nil || ins {
		t.Errorf("song: %s %v %v %v %v", status, sid, rec, group, ins)
	}
	// The worker puts it in the playlist.
	e.svc.RunOnce(ctx)
	if got := e.songs(imp.PlaylistID); len(got) != 1 || got[0] != song {
		t.Errorf("playlist %v", got)
	}
	if err := e.svc.Choose(ctx, e.anna, imp.ID, 0, Choice{SongID: song}); !errors.Is(err, ErrNotEditable) {
		t.Errorf("in place: %v", err)
	}
	if err := e.svc.Choose(ctx, e.anna, imp.ID, 1, Choice{SongID: song + 99}); !errors.Is(err, library.ErrNotFound) {
		t.Errorf("unknown song: %v", err)
	}

	// A recording and an album that is missing; the server takes the album data from MusicBrainz.
	if err := e.svc.Choose(ctx, e.anna, imp.ID, 1, Choice{RecordingMBID: recB, ReleaseGroupMBID: rgTwo}); err != nil {
		t.Fatal(err)
	}
	status, _, rec, group, _, title := rowOf(t, e, imp.ID, 1)
	if status != StatusMissing || rec == nil || *rec != recB || group == nil || *group != rgTwo || title != "Album B" {
		t.Errorf("missing: %s %v %v %q", status, rec, group, title)
	}
	n := e.mb.count()
	// The recording is known now: no second request.
	if err := e.svc.Choose(ctx, e.anna, imp.ID, 2, Choice{RecordingMBID: recB, ReleaseGroupMBID: rgOne}); err != nil {
		t.Fatal(err)
	}
	if e.mb.count() != n {
		t.Error("recording asked again")
	}
	// The album is in the library, the song isn't on it: not found, with the album.
	e.song("Band", "Another", "Album C", 1000, rgN(9), "")
	if err := e.svc.Choose(ctx, e.anna, imp.ID, 3, Choice{RecordingMBID: recB, ReleaseGroupMBID: rgN(9)}); err != nil {
		t.Fatal(err)
	}
	if status, _, _, group, _, _ := rowOf(t, e, imp.ID, 3); status != StatusNotFound || group == nil || *group != rgN(9) {
		t.Errorf("album in library: %s %v", status, group)
	}
	// The song is on the album in the library: matched.
	e.song("Band", "Song 4", "Album A", 200000, rgOne, "")
	if err := e.svc.Choose(ctx, e.anna, imp.ID, 4, Choice{RecordingMBID: recB, ReleaseGroupMBID: rgOne}); err != nil {
		t.Fatal(err)
	}
	if status, sid, _, _, _, _ := rowOf(t, e, imp.ID, 4); status != StatusMatched || sid == nil {
		t.Errorf("song on album: %s", status)
	}

	// Albums the recording is not on, bad ids, other people.
	if err := e.svc.Choose(ctx, e.anna, imp.ID, 2, Choice{RecordingMBID: recB, ReleaseGroupMBID: rgN(77)}); !errors.Is(err, ErrGroupMismatch) {
		t.Errorf("mismatch: %v", err)
	}
	if err := e.svc.Choose(ctx, e.anna, imp.ID, 2, Choice{RecordingMBID: "x", ReleaseGroupMBID: rgOne}); !errors.Is(err, library.ErrBadRequest) {
		t.Errorf("bad id: %v", err)
	}
	if err := e.svc.Choose(ctx, e.anna, imp.ID, 2, Choice{RecordingMBID: recC, ReleaseGroupMBID: rgOne}); !errors.Is(err, ErrRecordingNotFound) {
		t.Errorf("unknown recording: %v", err)
	}
	if err := e.svc.Choose(ctx, e.bob, imp.ID, 2, Choice{SongID: song}); !errors.Is(err, library.ErrNotFound) {
		t.Errorf("other person: %v", err)
	}
	if err := e.svc.Choose(ctx, e.anna, imp.ID, 5, Choice{SongID: song}); !errors.Is(err, ErrNotEditable) {
		t.Errorf("matched and inserted: %v", err)
	}
}

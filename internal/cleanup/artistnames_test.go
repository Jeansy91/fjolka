package cleanup

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/jeansy91/fjolka/internal/artistnames"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
)

const (
	oldSong = "Eskimo Callboy/Bury Me (2012)/01 Old.flac"
	newSong = "Electric Callboy/Tekkno (2022)/01 New.flac"
)

// renamedBand adds an album under each name of a band that kept its ID.
func renamedBand(e *env) {
	for rel, t := range map[string][3]string{oldSong: {"Old", "Eskimo Callboy", "Bury Me"}, newSong: {"New", "Electric Callboy", "Tekkno"}} {
		e.audio(rel, map[string]string{"title": t[0], "artist": t[1], "album": t[2], "track": "1",
			"MUSICBRAINZ_ALBUMARTISTID": callboyMBID, "MUSICBRAINZ_ARTISTID": callboyMBID})
	}
	if err := e.sc.Run(context.Background(), false); err != nil {
		e.t.Fatal(err)
	}
}

// merged stores the names of the band and merges its rows.
func merged(e *env) {
	e.t.Helper()
	ctx := context.Background()
	if err := artistnames.Save(ctx, e.pool, callboyMBID, musicbrainz.Artist{Name: "Electric Callboy",
		Aliases: []musicbrainz.Alias{{Name: "Eskimo Callboy", Ended: true}}}); err != nil {
		e.t.Fatal(err)
	}
	if err := artistnames.Reconcile(ctx, e.pool); err != nil {
		e.t.Fatal(err)
	}
}

// plan is what a cleanup scan proposes, without the ids.
func plan(e *env) []string {
	e.t.Helper()
	e.scan(false)
	var out []string
	for _, cat := range Categories {
		for _, it := range e.items(cat, "") {
			it.ID = 0
			b, err := json.Marshal(it)
			if err != nil {
				e.t.Fatal(err)
			}
			out = append(out, string(b))
		}
	}
	slices.Sort(out)
	return out
}

func TestMergeChangesNothingInTheCleanup(t *testing.T) {
	e := newEnv(t)
	renamedBand(e)
	before := plan(e)
	merged(e)
	if after := plan(e); !slices.Equal(before, after) {
		t.Errorf("plan changed:\n%v\nwant\n%v", after, before)
	}
}

func TestDeleteAndRestoreOfAMergedArtist(t *testing.T) {
	e := newEnv(t)
	renamedBand(e)
	merged(e)
	ctx := context.Background()
	scalar := func(q string, args ...any) (n int64) {
		t.Helper()
		if err := e.pool.QueryRow(ctx, q, args...).Scan(&n); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		return n
	}
	user := scalar(`INSERT INTO users (username, username_key, display_name, password_hash, role) VALUES ('a','a','A','x','admin') RETURNING id`)
	current := scalar(`SELECT id FROM artists WHERE name = 'Electric Callboy'`)
	refs := `SELECT artist_id * 1000 + coalesce(credited_artist_id, 0) FROM albums WHERE title = 'Bury Me'`
	wantRefs := scalar(refs)
	if wantRefs/1000 != current || wantRefs%1000 == 0 {
		t.Fatalf("not merged: %d", wantRefs)
	}

	for _, oldSnapshot := range []bool{false, true} {
		album := scalar(`SELECT id FROM albums WHERE title = 'Bury Me'`)
		d, err := e.svc.DeleteAlbum(ctx, album, user)
		if err != nil {
			t.Fatal(err)
		}
		// The row of the old name had nothing else; the artist stays.
		if d.ArtistGone || scalar(`SELECT count(*) FROM artists`) != 1 {
			t.Errorf("after delete: %+v", d)
		}
		if oldSnapshot {
			// As before this version: no new columns, rows of the old name.
			if _, err := e.pool.Exec(ctx, `UPDATE cleanup_undo SET data = data
				|| jsonb_build_object('artists', (SELECT jsonb_agg(x - 'merged_into' - 'alt_keys') FROM jsonb_array_elements(data->'artists') x))
				|| jsonb_build_object('albums', (SELECT jsonb_agg(x - 'credited_artist_id' || jsonb_build_object('artist_id', x->'credited_artist_id')) FROM jsonb_array_elements(data->'albums') x))
				|| jsonb_build_object('tracks', (SELECT jsonb_agg(x - 'credited_artist_id' || jsonb_build_object('artist_id', x->'credited_artist_id')) FROM jsonb_array_elements(data->'tracks') x))
				WHERE op = 'album' AND run_id = $1`, d.RunID); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := e.svc.RestoreAlbum(ctx, d.RunID); err != nil {
			t.Fatalf("restore (old %t): %v", oldSnapshot, err)
		}
		e.idle()
		if err := artistnames.Reconcile(ctx, e.pool); err != nil {
			t.Fatal(err)
		}
		if got := scalar(refs); got/1000 != current || got%1000 == 0 {
			t.Errorf("restored (old %t): %d", oldSnapshot, got)
		}
		if scalar(`SELECT count(*) FROM artists WHERE merged_into = $1`, current) != 1 {
			t.Errorf("restored (old %t): not merged", oldSnapshot)
		}
	}
}

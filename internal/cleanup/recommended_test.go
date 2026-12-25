package cleanup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"testing"
)

// pairs builds four duplicates, one in each of the albums W, X, Y and Z: the
// source is better, both are equal, the lengths differ, and the source file is
// gone after the scan.
func pairs(t *testing.T) *env {
	t.Helper()
	e := newEnv(t)
	for _, p := range []struct {
		album, targetExt string
		targetOpts       []string
	}{{"W", ".mp3", nil}, {"X", ".flac", nil}, {"Y", ".flac", []string{"-af", "apad=whole_dur=9"}}, {"Z", ".flac", nil}} {
		tags := map[string]string{"title": "One", "artist": "A", "album": p.album, "date": "2000", "track": "1"}
		e.audio("Old/"+p.album+"/one.flac", tags)
		e.audio("A/"+p.album+" (2000)/01 One"+p.targetExt, tags, p.targetOpts...)
	}
	e.index()
	e.scan(false)
	return e
}

// states are the rename items of the sources by album: status and reason.
func (e *env) states() map[string]string {
	e.t.Helper()
	out := map[string]string{}
	rows, err := e.pool.Query(context.Background(), `SELECT split_part(path, '/', 2), status || ' ' || error FROM cleanup_items WHERE category = 'rename' AND path LIKE 'Old/%'`)
	if err != nil {
		e.t.Fatal(err)
	}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			e.t.Fatal(err)
		}
		out[k] = v
	}
	return out
}

func TestKeepRecommendedForAll(t *testing.T) {
	e := pairs(t)
	ctx := context.Background()
	if err := os.Remove(e.path("Old/Z/one.flac")); err != nil {
		t.Fatal(err)
	}
	files, tracks := e.files(), e.tracks()
	if _, err := e.svc.Resolve(ctx, Resolution{All: true, Keep: KeepRecommended}); err != nil {
		t.Fatal(err)
	}
	e.idle()
	want := map[string]string{"W": "applied ", "X": "applied ", "Y": "pending different_length", "Z": "skipped missing"}
	if got := e.states(); !maps.Equal(got, want) {
		t.Errorf("items: %v, want %v", got, want)
	}
	// W keeps the lossless source under the target name, X the target.
	after := e.files()
	for _, f := range []string{"A/W (2000)/01 One.flac", "A/X (2000)/01 One.flac", "Old/Y/one.flac", "A/Y (2000)/01 One.flac"} {
		if !slices.Contains(after, f) {
			t.Errorf("%s is missing: %v", f, after)
		}
	}
	for _, f := range []string{"A/W (2000)/01 One.mp3", "Old/W/one.flac", "Old/X/one.flac"} {
		if slices.Contains(after, f) {
			t.Errorf("%s is still there", f)
		}
	}
	st, err := e.svc.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var sum struct{ Trashed, DifferentLength, Skipped, Failed int }
	if err := json.Unmarshal(st.Run.Summary, &sum); err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprintf("%+v", sum); got != "{Trashed:2 DifferentLength:1 Skipped:2 Failed:0}" {
		t.Errorf("summary %s", got)
	}
	if st.Counts[CatRename].Duplicate != 1 {
		t.Errorf("counts: %+v", st.Counts[CatRename])
	}
	if err := e.svc.Undo(ctx); err != nil {
		t.Fatal(err)
	}
	e.idle()
	if got := e.files(); !slices.Equal(got, files) {
		t.Errorf("after undo: %v, want %v", got, files)
	}
	// The scan after the undo drops the track whose file was gone before.
	for id, p := range tracks {
		if p == e.path("Old/Z/one.flac") {
			delete(tracks, id)
		}
	}
	if got := e.tracks(); !maps.Equal(got, tracks) {
		t.Errorf("tracks after undo: %v, want %v", got, tracks)
	}
}

func TestRecommendedNeedsAComparison(t *testing.T) {
	e := pairs(t)
	id := func(album string) int64 {
		var n int64
		if err := e.pool.QueryRow(context.Background(), `SELECT id FROM cleanup_items WHERE category = 'rename' AND path = $1`, "Old/"+album+"/one.flac").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if err := os.Remove(e.path("Old/Z/one.flac")); err != nil {
		t.Fatal(err)
	}
	for _, req := range []Resolution{
		{IDs: []int64{id("Z")}, Keep: KeepRecommended},
		{IDs: []int64{id("Z")}, Keep: KeepRecommended, DifferentLength: true},
		{IDs: []int64{id("Y")}, Keep: KeepRecommended},
		{From: "Old/Y", To: "A/Y (2000)", Keep: KeepRecommended, DifferentLength: true},
	} {
		if _, err := e.svc.Resolve(context.Background(), req); !errors.Is(err, ErrNothingToDo) {
			t.Errorf("%+v: %v", req, err)
		}
	}
	// A run with nothing but open pairs is fine; all never takes the length.
	if _, err := e.pool.Exec(context.Background(), `UPDATE cleanup_items SET status = 'ignored' WHERE id <> $1`, id("Y")); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Resolve(context.Background(), Resolution{All: true, Keep: KeepSource, DifferentLength: true}); err != nil {
		t.Fatal(err)
	}
	e.idle()
	if got := e.states()["Y"]; got != "pending different_length" || !e.exists("Old/Y/one.flac") {
		t.Errorf("Y: %s", got)
	}
	if _, err := e.svc.Resolve(context.Background(), Resolution{IDs: []int64{id("Y")}, Keep: KeepRecommended, DifferentLength: true}); err != nil {
		t.Fatal(err)
	}
	e.idle()
	if got := e.states()["Y"]; got != "applied " || e.exists("Old/Y/one.flac") {
		t.Errorf("Y by id: %s", got)
	}
}

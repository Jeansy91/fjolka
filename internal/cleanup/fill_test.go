package cleanup

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/jeansy91/fjolka/internal/importer"
)

const (
	groupA = "aaaaaaaa-1111-4111-8111-111111111111"
	groupB = "bbbbbbbb-2222-4222-8222-222222222222"
	groupC = "cccccccc-3333-4333-8333-333333333333"
)

func (e *env) add(rel string, tags map[string]string) {
	e.t.Helper()
	all := map[string]string{"title": "Song", "artist": "Band", "track": "1"}
	for k, v := range tags {
		all[k] = v
	}
	e.audio(rel, all)
}

// retag writes tags the way the library has them, also those ffmpeg can't.
func (e *env) retag(rel string, set map[string]string) {
	e.t.Helper()
	tags := tagsOf(e.t, e.path(rel))
	for k, v := range set {
		tags[k] = []string{v}
	}
	if err := importer.WriteTags(e.path(rel), tags); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) library() {
	e.t.Helper()
	if err := e.sc.Run(context.Background(), false); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) originalDates() map[string]string {
	e.t.Helper()
	rows, err := e.pool.Query(context.Background(), `SELECT title, original_date FROM albums`)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var title, d string
		if err := rows.Scan(&title, &d); err != nil {
			e.t.Fatal(err)
		}
		out[title] = d
	}
	return out
}

func (e *env) renames() map[string]string {
	e.t.Helper()
	out := map[string]string{}
	for _, it := range e.items(CatRename, "") {
		d := detailOf(e.t, it)
		out[d["from"].(string)] = d["to"].(string)
	}
	return out
}

func TestYearsPhasePriority(t *testing.T) {
	e := newEnv(t)
	cached := map[string]string{groupA: "1991-03-04"}
	online := map[string]string{groupA: "1800", groupB: "1801", groupC: "1993"}
	var asked []string
	e.svc.origDate = func(_ context.Context, mbid string, cachedOnly bool) (string, bool) {
		if d := cached[mbid]; d != "" {
			return d, true
		}
		if cachedOnly {
			return "", false
		}
		asked = append(asked, mbid)
		return online[mbid], online[mbid] != ""
	}
	// Cache before tags, tags before a lookup, a lookup last.
	e.add("A/1.flac", map[string]string{"album": "Cached", "date": "2016", "ORIGINALDATE": "1980", "MUSICBRAINZ_RELEASEGROUPID": groupA})
	e.add("B/1.flac", map[string]string{"album": "Tagged", "date": "2016", "MUSICBRAINZ_RELEASEGROUPID": groupB})
	e.retag("B/1.flac", map[string]string{"ORIG YEAR": "1992"})
	e.add("B/2.flac", map[string]string{"album": "Tagged", "date": "2016", "track": "2", "ORIGINALDATE": "1970", "MUSICBRAINZ_RELEASEGROUPID": groupB})
	e.add("C/1.flac", map[string]string{"album": "Looked up", "date": "2016", "MUSICBRAINZ_RELEASEGROUPID": groupC})
	e.add("D/1.flac", map[string]string{"album": "Unknown", "date": "2016"})
	e.library()
	e.scan(false)
	want := map[string]string{"Cached": "1991-03-04", "Tagged": "1992", "Looked up": "1993", "Unknown": ""}
	got := e.originalDates()
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: %q, want %q", k, got[k], v)
		}
	}
	if !slices.Equal(asked, []string{groupC}) {
		t.Errorf("looked up: %v", asked)
	}
	r := e.renames()
	for from, to := range map[string]string{
		"A/1.flac": "Band/Cached (1991)/01 Song.flac",
		"B/2.flac": "Band/Tagged (1992)/02 Song.flac",
		"C/1.flac": "Band/Looked up (1993)/01 Song.flac",
		"D/1.flac": "Band/Unknown (2016)/01 Song.flac",
	} {
		if r[from] != to {
			t.Errorf("%s: %q, want %q", from, r[from], to)
		}
	}
}

func TestYearsPhaseResumes(t *testing.T) {
	e := newEnv(t)
	calls, pause := 0, true
	e.svc.origDate = func(_ context.Context, mbid string, cachedOnly bool) (string, bool) {
		if cachedOnly {
			return "", false
		}
		if calls++; calls == 2 && pause {
			e.svc.Pause()
		}
		return map[string]string{groupA: "1991", groupB: "1992", groupC: "1993"}[mbid], true
	}
	for i, g := range []string{groupA, groupB, groupC} {
		n := string(rune('A' + i))
		e.add(n+"/1.flac", map[string]string{"album": n, "date": "2016", "MUSICBRAINZ_RELEASEGROUPID": g,
			"albumartist": "Eskimo Callboy", "MUSICBRAINZ_ALBUMARTISTID": callboyMBID})
	}
	e.library()
	ctx := context.Background()
	if err := e.svc.StartScan(ctx, false); err != nil {
		t.Fatal(err)
	}
	e.idle()
	st, err := e.svc.Status(ctx)
	if err != nil || st.Scan.Status != "paused" || st.Scan.Phase != "years" {
		t.Fatalf("paused: %+v %v", st.Scan, err)
	}
	if d := e.originalDates(); d["B"] != "" {
		t.Errorf("an interrupted lookup was stored: %v", d)
	}
	pause = false
	if err := e.svc.Resume(ctx); err != nil {
		t.Fatal(err)
	}
	e.idle()
	if d := e.originalDates(); d["A"] != "1991" || d["B"] != "1992" || d["C"] != "1993" {
		t.Errorf("after resume: %v", d)
	}
	// The present artist name survives the resume.
	if to := e.renames()["B/1.flac"]; to != "Electric Callboy/B (1992)/01 Song.flac" {
		t.Errorf("rename after resume: %q", to)
	}
}

func TestEditionsAreNotMerged(t *testing.T) {
	e := newEnv(t)
	const mbid1, mbid2 = "11111111-aaaa-4aaa-8aaa-111111111111", "22222222-bbbb-4bbb-8bbb-222222222222"
	e.add("one/1.flac", map[string]string{"album": "OK Computer", "date": "1997", "ORIGINALDATE": "1997", "MUSICBRAINZ_ALBUMID": mbid1})
	e.add("two/1.flac", map[string]string{"album": "OK computer", "date": "2016", "ORIGINALDATE": "1997", "MUSICBRAINZ_ALBUMID": mbid2})
	e.library()
	e.scan(false)
	r := e.renames()
	if r["one/1.flac"] != "Band/OK Computer (1997)/01 Song.flac" || r["two/1.flac"] != "Band/OK computer (2016)/01 Song.flac" {
		t.Errorf("editions: %v", r)
	}
}

func TestFillApplyAndUndo(t *testing.T) {
	e := newEnv(t)
	e.cfg.Policy.Remove = nil
	e.cfg.Policy.RemoveUnknown = false
	e.svc.origDate = func(context.Context, string, bool) (string, bool) { return "1997-05-21", true }
	files := []string{"A/1.flac", "A/2.mp3"}
	for i, f := range files {
		e.add(f, map[string]string{"album": "OK Computer", "date": "2016", "track": string(rune('1' + i)), "MUSICBRAINZ_RELEASEGROUPID": groupA})
		e.retag(f, map[string]string{"DISK": "2/3"})
	}
	e.library()
	before := []map[string][]string{tagsOf(t, e.path(files[0])), tagsOf(t, e.path(files[1]))}
	st := e.scan(false)
	if st.Counts[CatFill].Pending != 2 {
		t.Fatalf("counts: %+v", st.Counts)
	}
	added := detailOf(t, e.items(CatFill, "")[0])["added"].([]any)
	var keys []string
	for _, a := range added {
		keys = append(keys, a.(map[string]any)["key"].(string))
	}
	if !slices.Equal(keys, []string{"DISCNUMBER", "DISCTOTAL", "ORIGINALDATE", "ORIGINALYEAR"}) {
		t.Errorf("added: %v", keys)
	}
	disc := func() (n int) {
		_ = e.pool.QueryRow(context.Background(), `SELECT coalesce(disc_no, 0) FROM tracks WHERE path = $1`, e.path(files[0])).Scan(&n)
		return n
	}
	e.apply(CatFill)
	for _, f := range files {
		got := tagsOf(t, e.path(f))
		for k, v := range map[string]string{"ORIGINALDATE": "1997-05-21", "ORIGINALYEAR": "1997", "DISCNUMBER": "2", "DISCTOTAL": "3"} {
			if !slices.Equal(got[k], []string{v}) {
				t.Errorf("%s: %s = %v", f, k, got[k])
			}
		}
		if got["DISK"] != nil {
			t.Errorf("%s: DISK stayed", f)
		}
	}
	if disc() != 2 {
		t.Errorf("the database doesn't know the disc: %d", disc())
	}
	if err := e.svc.Undo(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.idle()
	for i, f := range files {
		got := tagsOf(t, e.path(f))
		if !sameTags(got, before[i]) {
			t.Errorf("%s not restored: %v, was %v", f, got, before[i])
		}
	}
	if disc() != 0 {
		t.Errorf("disc after undo: %d", disc())
	}

	// A value changed since the run stays.
	e.apply(CatFill)
	e.retag(files[0], map[string]string{"ORIGINALYEAR": "1999"})
	if err := e.svc.Undo(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.idle()
	got := tagsOf(t, e.path(files[0]))
	if !slices.Equal(got["ORIGINALYEAR"], []string{"1999"}) || got["ORIGINALDATE"] != nil || got["DISK"] == nil {
		t.Errorf("undo after a change: %v", got)
	}
}

func sameTags(a, b map[string][]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if !slices.Equal(v, b[k]) {
			return false
		}
	}
	return true
}

func TestTagsCategoryCarriesAliasesAndUndoes(t *testing.T) {
	e := newEnv(t)
	e.add("A/1.flac", map[string]string{"album": "X", "date": "2016"})
	e.retag("A/1.flac", map[string]string{"ORIGYEAR": "1997", "SAMPLINGRATE": "44100"})
	e.library()
	before := tagsOf(t, e.path("A/1.flac"))
	e.scan(false)
	items := e.items(CatTags, "")
	if len(items) != 1 {
		t.Fatalf("items: %+v", items)
	}
	if d := string(items[0].Detail); !strings.Contains(d, "ORIGINALYEAR") || !strings.Contains(d, "SAMPLINGRATE") {
		t.Errorf("detail: %s", d)
	}
	e.apply(CatTags)
	got := tagsOf(t, e.path("A/1.flac"))
	if !slices.Equal(got["ORIGINALYEAR"], []string{"1997"}) || got["ORIGYEAR"] != nil || got["SAMPLINGRATE"] != nil {
		t.Errorf("applied: %v", got)
	}
	if err := e.svc.Undo(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.idle()
	if got := tagsOf(t, e.path("A/1.flac")); !sameTags(got, before) {
		t.Errorf("undo: %v, was %v", got, before)
	}
}

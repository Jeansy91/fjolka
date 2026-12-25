package similarity

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

func lbRow(mbid, name string, score int) string {
	return fmt.Sprintf(`{"artist_mbid":%q,"name":%q,"score":%d,"reference_mbid":%q}`, mbid, name, score, mbBjork)
}

func TestRunStoresSimilarArtistsAndPopularity(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, lfKey, true)
	bjork := e.artist(t, "Björk", mbBjork)
	radiohead := e.artist(t, "Radiohead", mbRadiohead)
	portishead := e.artist(t, "Portishead", "")
	e.artist(t, "Various Artists", "")
	army := e.track(t, bjork, "Army of Me", mbArmy)
	e.track(t, bjork, "Hunter", "")
	e.track(t, bjork, "Army of Me (again)", mbArmy)
	e.track(t, bjork, "Unknown", mbKarma)

	e.similar[mbBjork] = `[{"type":"dataset","data":[` + lbRow(mbBjork, "Björk", 9999) + `,` + lbRow(mbRadiohead, "Radiohead", 300) + `,` +
		lbRow(mbSigurRos, "Sigur Rós", 600) + `]}]`
	e.similar[mbRadiohead] = `{"data":[` + lbRow(mbBjork, "Björk", 40) + `]}`
	e.pop[mbArmy] = [2]int{123456, 7890}
	e.lfArtists[mbBjork] = `{"similarartists":{"artist":[{"name":"Portishead","mbid":"","match":"0.8"},{"name":"Sigur Rós","mbid":"` + mbSigurRos + `","match":"1"},
		{"name":"Björk","mbid":"` + mbBjork + `","match":"1"}]}}`
	e.lfArtists["Portishead"] = `{"similarartists":{"artist":[{"name":"Björk","mbid":"","match":"0.5"}]}}`

	if err := e.svc.Run(ctx); err != nil {
		t.Fatal(err)
	}

	lb := e.rows(t, bjork, SourceListenBrainz)
	if len(lb) != 2 || !near(lb["Sigur Rós"].Score, 1) || !near(lb["Radiohead"].Score, 0.5) || lb["Björk"].Name != "" {
		t.Errorf("listenbrainz rows: %+v", lb)
	}
	if lb["Radiohead"].ArtistID == nil || *lb["Radiohead"].ArtistID != radiohead || lb["Sigur Rós"].ArtistID != nil || lb["Sigur Rós"].Key != mbSigurRos {
		t.Errorf("library resolution: %+v", lb)
	}
	lf := e.rows(t, bjork, SourceLastfm)
	if len(lf) != 2 || lf["Portishead"].ArtistID == nil || *lf["Portishead"].ArtistID != portishead ||
		lf["Portishead"].Key != "portishead" || !near(lf["Portishead"].Score, 0.8) || !near(lf["Sigur Rós"].Score, 1) {
		t.Errorf("lastfm rows: %+v", lf)
	}
	// Portishead has no MBID: Last.fm is asked by name, ListenBrainz not at all.
	if rows := e.rows(t, portishead, SourceLastfm); len(rows) != 1 || rows["Björk"].ArtistID == nil || *rows["Björk"].ArtistID != bjork {
		t.Errorf("by name: %+v", rows)
	}
	if rows := e.rows(t, portishead, SourceListenBrainz); len(rows) != 0 {
		t.Errorf("listenbrainz for an artist without MBID: %+v", rows)
	}
	if n := e.count("lb-similar"); n != 2 {
		t.Errorf("listenbrainz similar requests: %d", n)
	}

	// Only artists with recording IDs are asked about, each ID once.
	if len(e.popAsked) != 1 || !slices.Equal(e.popAsked[0], []string{mbArmy, mbKarma}) {
		t.Errorf("popularity requests: %v", e.popAsked)
	}

	var listeners int
	var listens int64
	if err := e.pool.QueryRow(ctx, `SELECT listeners, listens FROM track_popularity WHERE track_id = $1`, army).Scan(&listeners, &listens); err != nil ||
		listeners != 7890 || listens != 123456 {
		t.Errorf("popularity: %d %d %v", listeners, listens, err)
	}
	var pops int
	_ = e.pool.QueryRow(ctx, `SELECT count(*) FROM track_popularity`).Scan(&pops)
	if pops != 2 { // both tracks of the recording; none for the unknown one
		t.Errorf("popular tracks: %d", pops)
	}

	st, err := e.svc.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Various Artists is not counted.
	if c := st.Counts; c.ArtistsTotal != 3 || c.ArtistsChecked != 3 || c.ArtistEdges != 6 || c.PopularTracks != 2 {
		t.Errorf("counts: %+v", c)
	}
	if !st.Online || !st.Lastfm || st.Running || st.FinishedAt == nil || st.Processed != 3 || st.Failed != 0 || st.Error != "" {
		t.Errorf("status: %+v", st)
	}
	for k := range e.keys {
		if k != lfKey {
			t.Errorf("unexpected key %q", k)
		}
	}

	// Nothing is due now: no more requests.
	before := e.total()
	if err := e.svc.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if e.total() != before {
		t.Errorf("second run made %d requests", e.total()-before)
	}

	// Due again after 30 days; the rows of a source are replaced as a whole.
	if _, err := e.pool.Exec(ctx, `UPDATE artists SET similarity_checked_at = now() - interval '31 days' WHERE id = $1`, bjork); err != nil {
		t.Fatal(err)
	}
	e.similar[mbBjork] = `[` + lbRow(mbMum, "Múm", 10) + `]`
	delete(e.lfArtists, mbBjork) // Last.fm no longer knows her: empty answer, rows go away
	if err := e.svc.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if lb := e.rows(t, bjork, SourceListenBrainz); len(lb) != 1 || !near(lb["Múm"].Score, 1) || lb["Múm"].Key != mbMum {
		t.Errorf("replaced rows: %+v", lb)
	}
	if lf := e.rows(t, bjork, SourceLastfm); len(lf) != 0 {
		t.Errorf("lastfm after refresh: %+v", lf)
	}
}

func TestFailureKeepsOldDataAndArtistDue(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "", true)
	bjork := e.artist(t, "Björk", mbBjork)
	e.similar[mbBjork] = `[` + lbRow(mbRadiohead, "Radiohead", 5) + `]`
	if err := e.svc.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `UPDATE artists SET similarity_checked_at = now() - interval '31 days' WHERE id = $1`, bjork); err != nil {
		t.Fatal(err)
	}
	e.lbFail[mbBjork] = true
	err := e.svc.Run(ctx)
	if err != nil {
		t.Fatal(err) // one failed artist doesn't fail the run
	}
	st, _ := e.svc.Status(ctx)
	if st.Failed != 1 {
		t.Errorf("failed: %d", st.Failed)
	}
	if rows := e.rows(t, bjork, SourceListenBrainz); len(rows) != 1 {
		t.Errorf("old rows lost: %+v", rows)
	}
	var due bool
	_ = e.pool.QueryRow(ctx, `SELECT similarity_checked_at < now() - interval '30 days' FROM artists WHERE id = $1`, bjork).Scan(&due)
	if !due {
		t.Error("failed artist should stay due")
	}
	if e.count("lf-artist") != 0 {
		t.Error("Last.fm used without a key")
	}
}

func TestPopularityUnauthorized(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "", true)
	var logs bytes.Buffer
	e.svc.log = slog.New(slog.NewTextHandler(&logs, nil))
	var ids []int64
	for i := range maxFailures + 2 {
		mbid := fmt.Sprintf("00000000-0000-4000-8000-%012d", i+1)
		id := e.artist(t, fmt.Sprintf("Artist %d", i), mbid)
		e.track(t, id, "Song", fmt.Sprintf("10000000-0000-4000-8000-%012d", i+1))
		e.similar[mbid] = `[` + lbRow(mbRadiohead, "Radiohead", 5) + `]`
		ids = append(ids, id)
	}
	e.popStatus = http.StatusUnauthorized

	for run := 1; run <= 2; run++ {
		if err := e.svc.Run(ctx); err != nil {
			t.Fatal(err)
		}
		for _, id := range ids {
			if rows := e.rows(t, id, SourceListenBrainz); len(rows) != 1 {
				t.Errorf("run %d, artist %d: %+v", run, id, rows)
			}
		}
		st, err := e.svc.Status(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if st.Counts.ArtistsChecked != len(ids) || st.Failed != 0 || st.Error != "" {
			t.Errorf("run %d status: %+v", run, st)
		}
		// Asked once, and warned once, per run.
		if n := e.count("lb-pop"); n != run {
			t.Errorf("run %d popularity requests: %d", run, n)
		}
		if n := strings.Count(logs.String(), "level=WARN"); n != run {
			t.Errorf("run %d warnings: %d", run, n)
		}
		if _, err := e.pool.Exec(ctx, `UPDATE artists SET similarity_checked_at = now() - interval '31 days'`); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPopularityFailureKeepsArtistDue(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "", true)
	bjork := e.artist(t, "Björk", mbBjork)
	e.track(t, bjork, "Army of Me", mbArmy)
	e.similar[mbBjork] = `[` + lbRow(mbRadiohead, "Radiohead", 5) + `]`
	e.popStatus = http.StatusBadRequest
	if err := e.svc.Run(ctx); err != nil {
		t.Fatal(err)
	}
	st, _ := e.svc.Status(ctx)
	if st.Failed != 1 || st.Counts.ArtistsChecked != 0 || st.Counts.ArtistEdges != 0 {
		t.Errorf("status: %+v", st)
	}
}

func TestGivesUpAfterManyFailures(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "", true)
	for i := range 7 {
		mbid := fmt.Sprintf("00000000-0000-4000-8000-%012d", i+1)
		e.artist(t, fmt.Sprintf("Artist %d", i), mbid)
		e.lbFail[mbid] = true
	}
	err := e.svc.Run(ctx)
	if err == nil {
		t.Fatal("expected an error")
	}
	if n := e.count("lb-similar"); n != maxFailures {
		t.Errorf("requests before giving up: %d", n)
	}
}

func TestOfflineOnlyLocal(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, lfKey, false)
	a := e.artist(t, "Björk", mbBjork)
	b := e.artist(t, "Radiohead", mbRadiohead)
	u := e.user(t, "jens")
	ta, tb := e.track(t, a, "A", ""), e.track(t, b, "B", "")
	e.play(t, u, ta, 0, false)
	e.play(t, u, tb, 5, false)
	if err := e.svc.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if e.total() != 0 {
		t.Errorf("offline run made %d requests", e.total())
	}
	if rows := e.rows(t, a, SourceLocal); len(rows) != 1 || rows["Radiohead"].ArtistID == nil || *rows["Radiohead"].ArtistID != b {
		t.Errorf("local rows: %+v", rows)
	}
	st, _ := e.svc.Status(ctx)
	if st.Online || st.Counts.ArtistsChecked != 0 || st.Counts.ArtistEdges != 2 {
		t.Errorf("status: %+v", st)
	}
}

func TestLocalCoListening(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "", false)
	art := map[string]int64{}
	tr := map[string]int64{}
	for _, n := range []string{"A", "B", "C", "D", "E"} {
		art[n] = e.artist(t, "Artist "+n, "")
		tr[n] = e.track(t, art[n], "Song "+n, "")
	}
	// A second album by A, to show that tracks of one album are not related.
	var alb int64
	if err := e.pool.QueryRow(ctx, `INSERT INTO albums (title, artist_id, album_key, sort_key, search_key) VALUES ('Other', $1, 'other', 'other', 'other') RETURNING id`, art["A"]).Scan(&alb); err != nil {
		t.Fatal(err)
	}
	var a2 int64
	if err := e.pool.QueryRow(ctx, `INSERT INTO tracks (path, size, mtime_us, title, album_id, artist_id, format, search_key) VALUES ('/x', 1, 1, 'A2', $1, $2, 'mp3', 'a2') RETURNING id`, alb, art["A"]).Scan(&a2); err != nil {
		t.Fatal(err)
	}

	u1, u2 := e.user(t, "one"), e.user(t, "two")
	// User one, session 1 (every play less than 30 minutes after the last): A B C.
	e.play(t, u1, tr["A"], 0, false)
	e.play(t, u1, tr["B"], 20, false)
	e.play(t, u1, tr["C"], 45, false)
	// A skipped play of D in the middle is ignored.
	e.play(t, u1, tr["D"], 50, true)
	// Session 2 after a break of an hour: A B.
	e.play(t, u1, tr["A"], 120, false)
	e.play(t, u1, tr["B"], 130, false)
	// Session 3: E alone, an hour later; A at minute 400 is a separate session too.
	e.play(t, u1, tr["E"], 300, false)
	e.play(t, u1, tr["A"], 400, false)
	// User two plays A and C at the same time of day, but in their own session: A C.
	e.play(t, u2, tr["A"], 0, false)
	e.play(t, u2, tr["C"], 1, false)
	// Same album tracks: A2 right after A in a session with B.
	e.play(t, u2, a2, 2, false)

	if err := e.svc.Run(ctx); err != nil {
		t.Fatal(err)
	}
	// Sessions: s1 {A,B,C}, s2 {A,B}, s3 {E}, s4 {A}, s5 {A,C} (u2; A2 belongs to A too).
	// n(A)=4 (s1,s2,s4,s5), n(B)=2, n(C)=2. co(A,B)=2, co(A,C)=2, co(B,C)=1.
	// cos(A,B)=2/sqrt(8)=0.707, cos(A,C)=0.707, cos(B,C)=0.5.
	rows := e.rows(t, art["A"], SourceLocal)
	if len(rows) != 2 || !near(rows["Artist B"].Score, 1) || !near(rows["Artist C"].Score, 1) {
		t.Errorf("A: %+v", rows)
	}
	rows = e.rows(t, art["B"], SourceLocal)
	if len(rows) != 2 || !near(rows["Artist A"].Score, 1) || !near(rows["Artist C"].Score, 0.5/(2/2.8284271)) {
		t.Errorf("B: %+v", rows)
	}
	if rows := e.rows(t, art["D"], SourceLocal); len(rows) != 0 {
		t.Errorf("skipped plays count: %+v", rows)
	}
	if rows := e.rows(t, art["E"], SourceLocal); len(rows) != 0 {
		t.Errorf("E: %+v", rows)
	}
	for _, src := range []string{"listenbrainz", "lastfm"} {
		if rows := e.rows(t, art["A"], src); len(rows) != 0 {
			t.Errorf("%s rows: %+v", src, rows)
		}
	}

	// Tracks: A-B, A-C, B-C across the sessions, but A and A2 (same artist, other album) are related to C/B only.
	var n int
	_ = e.pool.QueryRow(ctx, `SELECT count(*) FROM track_similarity WHERE source = 'local' AND track_id = $1 AND similar_track_id = $2`, tr["A"], tr["B"]).Scan(&n)
	if n != 1 {
		t.Errorf("A->B track edge missing")
	}
	var maxScore float64
	_ = e.pool.QueryRow(ctx, `SELECT max(score) FROM track_similarity WHERE track_id = $1`, tr["A"]).Scan(&maxScore)
	if !near(maxScore, 1) {
		t.Errorf("best track score: %v", maxScore)
	}
	_ = e.pool.QueryRow(ctx, `SELECT count(*) FROM track_similarity WHERE track_id = $1 AND similar_track_id = $2`, tr["D"], tr["A"]).Scan(&n)
	if n != 0 {
		t.Error("skipped track has edges")
	}

	// Recomputing replaces everything: after the plays are gone, so are the rows.
	if _, err := e.pool.Exec(ctx, `DELETE FROM plays`); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Run(ctx); err != nil {
		t.Fatal(err)
	}
	st, _ := e.svc.Status(ctx)
	if st.Counts.ArtistEdges != 0 || st.Counts.TrackEdges != 0 {
		t.Errorf("stale local rows: %+v", st.Counts)
	}
}

// Two library artists can be spellings of one artist and share its MBID: they
// are not related to each other, and others get one edge to them.
func TestLocalSpellingsSharingMBID(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "", false)
	a := e.artist(t, "Artist A", "")
	weak := e.artist(t, "Sigur Ros Band", mbSigurRos)
	strong := e.artist(t, "Sigur Rós", mbSigurRos)
	c := e.artist(t, "Artist C", "")
	ta, tw := e.track(t, a, "Song A", ""), e.track(t, weak, "Song W", "")
	ts, tc := e.track(t, strong, "Song S", ""), e.track(t, c, "Song C", "")
	u := e.user(t, "one")
	// Sessions, hours apart: A with the strong spelling twice, A with the weak
	// one once, both spellings together, A with C.
	for i, s := range [][]int64{{ta, ts}, {ta, ts}, {ta, tw}, {tw, ts}, {ta, tc}} {
		for j, tr := range s {
			e.play(t, u, tr, i*120+j, false)
		}
	}
	if err := e.svc.Run(ctx); err != nil {
		t.Fatal(err)
	}

	// n(A)=4, n(weak)=2, n(strong)=3, n(C)=1:
	// cos(A,strong)=2/sqrt(12), cos(A,C)=1/2, cos(A,weak)=1/sqrt(8).
	rows := e.rows(t, a, SourceLocal)
	got := rows["Sigur Rós"]
	if len(rows) != 2 || got.Key != mbSigurRos || got.ArtistID == nil || *got.ArtistID != strong || !near(got.Score, 1) ||
		!near(rows["Artist C"].Score, 0.5/(2/3.4641016)) {
		t.Errorf("A: %+v", rows)
	}
	// Only A, and the other spelling doesn't count for the best score.
	for _, id := range []int64{weak, strong} {
		if rows := e.rows(t, id, SourceLocal); len(rows) != 1 || !near(rows["Artist A"].Score, 1) {
			t.Errorf("spelling %d: %+v", id, rows)
		}
	}
	var n int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM track_similarity WHERE source = 'local' AND track_id = $1`, ta).Scan(&n); err != nil || n != 3 {
		t.Errorf("track edges of A: %d %v", n, err)
	}
}

func TestLocalIgnoresHugeSessions(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "", false)
	u := e.user(t, "one")
	for i := 0; i < maxSessionArtists+1; i++ {
		a := e.artist(t, fmt.Sprintf("Artist %03d", i), "")
		e.play(t, u, e.track(t, a, "Song", ""), i, false)
	}
	if err := e.svc.Run(ctx); err != nil {
		t.Fatal(err)
	}
	st, _ := e.svc.Status(ctx)
	if st.Counts.ArtistEdges != 0 || st.Counts.TrackEdges != 0 {
		t.Errorf("huge session used: %+v", st.Counts)
	}
}

func TestSimilarTracksFromLastfm(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, lfKey, true)
	bjork := e.artist(t, "Björk", "")
	radiohead := e.artist(t, "Radiohead", "")
	army := e.track(t, bjork, "Army of Me", "")
	hunter := e.track(t, bjork, "Hunter", "")
	karma := e.track(t, radiohead, "Karma Police", "")
	creep := e.track(t, radiohead, "Creep", mbKarma)
	u := e.user(t, "jens")

	// Played three times (skips don't count), liked, and a track with too few plays.
	for i := range 3 {
		e.play(t, u, army, i*100, false)
	}
	e.play(t, u, army, 1000, true)
	e.play(t, u, hunter, 0, false)
	e.play(t, u, hunter, 1, false)
	e.play(t, u, hunter, 2, true)
	if _, err := e.pool.Exec(ctx, `INSERT INTO likes (user_id, track_id) VALUES ($1, $2)`, u, creep); err != nil {
		t.Fatal(err)
	}
	e.lfTracks["Björk|Army of Me"] = `{"similartracks":{"track":[
		{"name":"karma police","mbid":"","match":0.9,"artist":{"name":"RADIOHEAD","mbid":""}},
		{"name":"Something Else","match":"0.7","artist":{"name":"Radiohead"}},
		{"name":"Wrong Title","mbid":"` + mbKarma + `","match":0.6,"artist":{"name":"Whoever"}},
		{"name":"Army of Me","match":1,"artist":{"name":"Björk"}}]}}`
	e.lfTracks["Radiohead|Creep"] = `{"similartracks":{"track":[]}}`

	if err := e.svc.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if n := e.count("lf-track"); n != 2 {
		t.Errorf("track requests: %d (played 3 times, and liked)", n)
	}
	got := map[int64]float64{}
	rows, err := e.pool.Query(ctx, `SELECT similar_track_id, score FROM track_similarity WHERE source = 'lastfm' AND track_id = $1`, army)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id int64
		var sc float64
		if err := rows.Scan(&id, &sc); err != nil {
			t.Fatal(err)
		}
		got[id] = sc
	}
	rows.Close()
	// By name and title (folded), by recording MBID; the unknown title and the track itself are left out.
	if len(got) != 2 || !near(got[karma], 0.9) || !near(got[creep], 0.6) {
		t.Errorf("similar tracks: %v", got)
	}

	// Not asked again within 30 days; asked again later.
	before := e.count("lf-track")
	if err := e.svc.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if e.count("lf-track") != before {
		t.Error("tracks asked again too soon")
	}
	if _, err := e.pool.Exec(ctx, `UPDATE track_similarity_checked SET checked_at = now() - interval '31 days' WHERE track_id = $1`, army); err != nil {
		t.Fatal(err)
	}
	e.lfTracks["Björk|Army of Me"] = `{"similartracks":{"track":[{"name":"Creep","match":0.5,"artist":{"name":"Radiohead"}}]}}`
	if err := e.svc.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if e.count("lf-track") != before+1 {
		t.Errorf("expected one more request, got %d", e.count("lf-track")-before)
	}
	var n int
	_ = e.pool.QueryRow(ctx, `SELECT count(*) FROM track_similarity WHERE source = 'lastfm' AND track_id = $1`, army).Scan(&n)
	if n != 1 {
		t.Errorf("rows replaced: %d", n)
	}
}

func TestLastfmKeyFromSettingsAndBadKey(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "env-key", true)
	if k, _ := e.svc.LastfmKey(ctx); k != "env-key" {
		t.Errorf("env key: %q", k)
	}
	if err := e.svc.SetLastfmKey(ctx, lfKey); err != nil {
		t.Fatal(err)
	}
	if k, _ := e.svc.LastfmKey(ctx); k != lfKey {
		t.Errorf("stored key: %q", k)
	}
	if err := e.svc.SetLastfmKey(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if k, _ := e.svc.LastfmKey(ctx); k != "env-key" {
		t.Errorf("cleared key falls back to env: %q", k)
	}

	// A rejected key stops the run with an error instead of failing artist by artist.
	for i := range 8 {
		e.artist(t, fmt.Sprintf("Artist %d", i), "")
	}
	err := e.svc.Run(ctx)
	if err == nil || e.count("lf-artist") != 1 {
		t.Errorf("bad key: %v after %d requests", err, e.count("lf-artist"))
	}
	st, _ := e.svc.Status(ctx)
	if st.Error == "" || st.Counts.ArtistsChecked != 0 {
		t.Errorf("status: %+v", st)
	}

	noKey := newEnv(t, "", true)
	if ok, _ := noKey.svc.LastfmConfigured(ctx); ok {
		t.Error("configured without key")
	}
}

func TestStartAndRunning(t *testing.T) {
	e := newEnv(t, "", false)
	if err := e.svc.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		st, err := e.svc.Status(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if !st.Running && st.FinishedAt != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("job did not finish")
		}
		time.Sleep(10 * time.Millisecond)
	}
	e.svc.runner.TryAcquire()
	if err := e.svc.Start(context.Background()); !errors.Is(err, ErrRunning) {
		t.Errorf("second start: %v", err)
	}
}

func TestResolveLaterAddedArtist(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "", true)
	bjork := e.artist(t, "Björk", mbBjork)
	e.similar[mbBjork] = `[` + lbRow(mbSigurRos, "Sigur Rós", 10) + `,` + lbRow(mbMum, "Múm", 5) + `]`
	if err := e.svc.Run(ctx); err != nil {
		t.Fatal(err)
	}
	// Sigur Rós arrives in the library later, without an MBID in its tags
	// (found by name); Múm with one.
	sigur := e.artist(t, "Sigur Rós", "")
	mum := e.artist(t, "Múm", mbMum)
	if err := e.svc.Run(ctx); err != nil {
		t.Fatal(err)
	}
	rows := e.rows(t, bjork, SourceListenBrainz)
	if rows["Sigur Rós"].ArtistID == nil || *rows["Sigur Rós"].ArtistID != sigur || rows["Múm"].ArtistID == nil || *rows["Múm"].ArtistID != mum {
		t.Errorf("late resolution: %+v", rows)
	}
}

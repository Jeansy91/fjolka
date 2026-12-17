package subsonic

import (
	"context"
	"fmt"
	"net/url"
	"testing"
	"time"

	"github.com/jeansy91/fjolka/internal/library"
)

func ms(t time.Time) string { return fmt.Sprint(t.UnixMilli()) }

func TestScrobbleSubmission(t *testing.T) {
	e := newEnv(t)
	crying, hunter := ids("tr", e.ids["Crying"]), ids("tr", e.ids["Hunter"])
	started := time.Now().Add(-10 * time.Minute).Truncate(time.Millisecond)

	e.ok("scrobble", "id", crying, "time", ms(started), "submission", "true")

	var at time.Time
	var skipped bool
	var played, duration int
	var ctxt, title, artist string
	err := e.pool.QueryRow(context.Background(), `
		SELECT started_at, skipped, played_ms, duration_ms, context, title, artist FROM plays WHERE user_id = $1 AND track_id = $2`,
		e.user.ID, e.ids["Crying"]).Scan(&at, &skipped, &played, &duration, &ctxt, &title, &artist)
	if err != nil {
		t.Fatal(err)
	}
	if d := at.Sub(started); d < -time.Millisecond || d > time.Millisecond || skipped || ctxt != "subsonic" || title != "Crying" || artist != "Björk" || played != duration || duration <= 0 {
		t.Errorf("play = %v skipped=%v %q %q %q %d/%d", at, skipped, ctxt, title, artist, played, duration)
	}
	// The web app's history and "recent" see it, and so does the song's play count.
	hist, err := library.New(e.pool).History(context.Background(), e.user.ID, "", 10)
	if err != nil || len(hist.Items) != 1 || hist.Items[0].Track.Title != "Crying" {
		t.Errorf("history = %+v (%v)", hist, err)
	}
	if got := e.ok("getSong", "id", crying).obj("song"); got.num("playCount") != 1 || got.str("played") == "" {
		t.Errorf("song = %v", got)
	}
	if got := albumTitles(e.ok("getAlbumList2", "type", "recent"), "albumList2"); got != "Debut" {
		t.Errorf("recent = %s", got)
	}

	// A resend within a few seconds is the same play; a later one is another.
	e.ok("scrobble", "id", crying, "time", ms(started.Add(3*time.Second)))
	e.ok("scrobble", "id", crying, "time", ms(started.Add(-4*time.Second)))
	if n := count(e, `SELECT count(*) FROM plays WHERE user_id = $1`, e.user.ID); n != 1 {
		t.Errorf("plays after resends = %d", n)
	}
	e.ok("scrobble", "id", crying, "time", ms(started.Add(time.Minute)))
	if n := count(e, `SELECT count(*) FROM plays WHERE user_id = $1`, e.user.ID); n != 2 {
		t.Errorf("plays after another listen = %d", n)
	}
	// The same time by someone else, or for another song, is no duplicate.
	anna := e.tokenAuth("anna", e.annaPW)
	if r := e.jsonAs(anna, "scrobble", "id", crying, "time", ms(started)); r.str("status") != "ok" {
		t.Fatal(r)
	}
	e.ok("scrobble", "id", hunter, "time", ms(started))
	if n := count(e, `SELECT count(*) FROM plays`); n != 4 {
		t.Errorf("plays = %d", n)
	}

	// Several songs, each with its own time.
	t1, t2 := time.Now().Add(-3*time.Hour), time.Now().Add(-2*time.Hour)
	e.okQ("scrobble", url.Values{"id": {ids("tr", e.ids["Come Together"]), ids("tr", e.ids["Zed Song"])}, "time": {ms(t1), ms(t2)}})
	var got []time.Time
	rows, err := e.pool.Query(context.Background(), `SELECT started_at FROM plays WHERE track_id IN ($1, $2) ORDER BY track_id`, e.ids["Come Together"], e.ids["Zed Song"])
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var a time.Time
		if err := rows.Scan(&a); err != nil {
			t.Fatal(err)
		}
		got = append(got, a)
	}
	rows.Close()
	if len(got) != 2 || got[0].Sub(t1).Abs() > time.Millisecond || got[1].Sub(t2).Abs() > time.Millisecond {
		t.Errorf("times = %v, want %v and %v", got, t1, t2)
	}

	// No time means now; a time in the future or years back is replaced by now.
	for _, tm := range [][]string{nil, {ms(time.Now().Add(24 * time.Hour))}, {ms(time.Now().AddDate(-3, 0, 0))}, {"x"}} {
		q := url.Values{"id": {ids("tr", e.ids["Something"])}, "time": tm}
		e.okQ("scrobble", q)
	}
	var latest time.Time
	if err := e.pool.QueryRow(context.Background(), `SELECT max(started_at) FROM plays WHERE track_id = $1`, e.ids["Something"]).Scan(&latest); err != nil || time.Since(latest) > time.Minute || time.Until(latest) > time.Second {
		t.Errorf("clamped time = %v (%v)", latest, err)
	}
	// Four unclamped scrobbles within seconds of each other are one play, because they are all "now".
	if n := count(e, `SELECT count(*) FROM plays WHERE track_id = $1`, e.ids["Something"]); n != 1 {
		t.Errorf("plays of Something = %d", n)
	}

	// Errors: nothing is recorded if one id is unknown.
	before := count(e, `SELECT count(*) FROM plays`)
	e.fail(CodeMissingParam, "scrobble")
	e.fail(CodeNotFound, "scrobble", "id", "tr-99999")
	e.fail(CodeNotFound, "scrobble", "id", "al-1")
	e.failQ(CodeNotFound, "scrobble", url.Values{"id": {crying, "tr-99999"}, "time": {ms(time.Now().Add(-time.Hour)), ms(time.Now().Add(-time.Hour))}})
	if n := count(e, `SELECT count(*) FROM plays`); n != before {
		t.Errorf("plays after failures = %d, was %d", n, before)
	}
}

func TestNowPlaying(t *testing.T) {
	e := newEnv(t)
	clock := time.Now()
	e.inner.now = func() time.Time { return clock }
	crying, hunter := ids("tr", e.ids["Crying"]), ids("tr", e.ids["Hunter"])
	anna := e.tokenAuth("anna", e.annaPW)

	if got := e.ok("getNowPlaying").obj("nowPlaying").list("entry"); len(got) != 0 {
		t.Fatalf("nothing is playing, got %v", got)
	}
	e.ok("scrobble", "id", crying, "submission", "false")
	if n := count(e, `SELECT count(*) FROM plays`); n != 0 {
		t.Errorf("now playing recorded a play")
	}
	clock = clock.Add(90 * time.Second)
	if r := e.jsonAs(anna, "scrobble", "id", hunter, "submission", "false", "c", "AnnaPlayer"); r.str("status") != "ok" {
		t.Fatal(r)
	}
	// Everybody sees everybody, newest first; stars are the viewer's own.
	e.ok("star", "id", crying)
	got := e.ok("getNowPlaying").obj("nowPlaying").list("entry")
	if len(got) != 2 || got[0].str("username") != "anna" || got[0].str("title") != "Hunter" || got[0].str("playerName") != "AnnaPlayer" ||
		got[1].str("username") != "jens" || got[1].str("title") != "Crying" || got[1].num("minutesAgo") != 1 || got[1].str("starred") == "" {
		t.Errorf("now playing = %v", got)
	}
	if got := e.jsonAs(anna, "getNowPlaying").obj("nowPlaying").list("entry"); len(got) != 2 || got[1].str("starred") != "" {
		t.Errorf("anna's view = %v", got)
	}
	// A new "now playing" replaces the old entry of the same person.
	e.ok("scrobble", "id", ids("tr", e.ids["Come Together"]), "submission", "false")
	if got := e.ok("getNowPlaying").obj("nowPlaying").list("entry"); len(got) != 2 || got[1].str("title") != "Come Together" {
		t.Errorf("replaced = %v", got)
	}
	// Reporting the play of that song ends "now playing" for it.
	e.ok("scrobble", "id", ids("tr", e.ids["Come Together"]))
	if got := e.ok("getNowPlaying").obj("nowPlaying").list("entry"); len(got) != 1 || got[0].str("username") != "anna" {
		t.Errorf("after submission = %v", got)
	}
	// Entries expire after the song's length plus some slack (at least a few minutes).
	clock = clock.Add(2 * time.Minute)
	if got := e.ok("getNowPlaying").obj("nowPlaying").list("entry"); len(got) != 1 {
		t.Errorf("before expiry = %v", got)
	}
	clock = clock.Add(5 * time.Minute)
	if got := e.ok("getNowPlaying").obj("nowPlaying").list("entry"); len(got) != 0 {
		t.Errorf("after expiry = %v", got)
	}
	if n := len(e.inner.playing.by); n != 0 {
		t.Errorf("expired entries kept: %d", n)
	}
	// A song that is gone doesn't show.
	e.ok("scrobble", "id", crying, "submission", "false")
	e.exec(`DELETE FROM tracks WHERE id = $1`, e.ids["Crying"])
	if got := e.ok("getNowPlaying").obj("nowPlaying").list("entry"); len(got) != 0 {
		t.Errorf("deleted song = %v", got)
	}
}

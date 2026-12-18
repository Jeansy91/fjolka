package similarity

import (
	"context"
	"testing"
	"time"

	"github.com/jeansy91/fjolka/internal/musicbrainz"
)

// withMusicBrainz lets the service ask the fake MusicBrainz for genres.
func (e *env) withMusicBrainz() {
	e.svc.mb = musicbrainz.New(musicbrainz.Options{BaseURL: e.URL + "/mb", Interval: 0, Backoff: time.Millisecond, Retries: 1, Version: "test"})
}

type genreRowOut struct {
	Weight float64
	Source string
}

func (e *env) genres(t *testing.T, artist int64) map[string]genreRowOut {
	t.Helper()
	rows, err := e.pool.Query(context.Background(), `SELECT name, weight, source FROM artist_genres WHERE artist_id = $1`, artist)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]genreRowOut{}
	for rows.Next() {
		var name string
		var g genreRowOut
		if err := rows.Scan(&name, &g.Weight, &g.Source); err != nil {
			t.Fatal(err)
		}
		out[name+"/"+g.Source] = g
	}
	return out
}

func (e *env) genresCheckedAt(t *testing.T, artist int64) *time.Time {
	t.Helper()
	var at *time.Time
	if err := e.pool.QueryRow(context.Background(), `SELECT genres_checked_at FROM artists WHERE id = $1`, artist).Scan(&at); err != nil {
		t.Fatal(err)
	}
	return at
}

func TestRunStoresArtistGenres(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, lfKey, true)
	e.withMusicBrainz()
	bjork := e.artist(t, "Björk", mbBjork)
	radiohead := e.artist(t, "Radiohead", mbRadiohead)
	portishead := e.artist(t, "Portishead", "")
	various := e.artist(t, "Various Artists", "")

	e.mbGenres[mbBjork] = `{"id":"x","genres":[{"name":"Art Pop","count":8},{"name":"electronic","count":4},{"name":"  ","count":3},{"name":"trip hop","count":2}],
		"tags":[{"name":"seen live","count":30}]}`
	e.mbGenres[mbRadiohead] = `{"id":"x","genres":[],"tags":[{"name":"british","count":0},{"name":"Alternative Rock","count":5}]}`
	e.lfTags[mbBjork] = `{"toptags":{"tag":[{"count":100,"name":"icelandic"},{"count":90,"name":"Electronic"},{"count":60,"name":"female vocalists"},
		{"count":40,"name":"90s"},{"count":10,"name":"too rare"},{"count":50,"name":"art pop"}]}}`
	e.lfTags["Portishead"] = `{"toptags":{"tag":[{"count":100,"name":"trip-hop"},{"count":80,"name":"Bristol Sound"}]}}`

	if err := e.svc.Run(ctx); err != nil {
		t.Fatal(err)
	}

	// MusicBrainz: weights relative to the top genre; empty and unusable names are dropped.
	got := e.genres(t, bjork)
	if g := got["art pop/musicbrainz"]; !near(g.Weight, 1) {
		t.Errorf("bjork: %+v", got)
	}
	if g := got["electronic/musicbrainz"]; !near(g.Weight, 0.5) {
		t.Errorf("electronic: %+v", got)
	}
	if _, ok := got["seen live/musicbrainz"]; ok {
		t.Errorf("tags are used only without genres: %+v", got)
	}
	// Last.fm: noise tags and the rare tail go; lower case, merged with nothing from MusicBrainz.
	if g := got["electronic/lastfm"]; !near(g.Weight, 0.9) {
		t.Errorf("lastfm electronic: %+v", got)
	}
	for _, junk := range []string{"female vocalists/lastfm", "90s/lastfm", "too rare/lastfm"} {
		if _, ok := got[junk]; ok {
			t.Errorf("%s was stored: %+v", junk, got)
		}
	}
	if _, ok := got["icelandic/lastfm"]; !ok || len(got) != 3+3 {
		t.Errorf("lastfm rows: %+v", got)
	}
	// Tags stand in when MusicBrainz has no genres; Last.fm knows nothing about the artist.
	if got := e.genres(t, radiohead); len(got) != 1 || !near(got["alternative rock/musicbrainz"].Weight, 1) {
		t.Errorf("radiohead: %+v", got)
	}
	// Without an MBID only Last.fm can be asked (by name).
	if got := e.genres(t, portishead); len(got) != 2 || !near(got["bristol sound/lastfm"].Weight, 0.8) || got["trip-hop/lastfm"].Source != "lastfm" {
		t.Errorf("portishead: %+v", got)
	}
	if got := e.genres(t, various); len(got) != 0 || e.genresCheckedAt(t, various) != nil {
		t.Errorf("various artists: %+v", got)
	}
	if e.genresCheckedAt(t, bjork) == nil || e.genresCheckedAt(t, portishead) == nil {
		t.Error("artists are not marked as checked")
	}

	// Not asked again before the recheck time; then again, replacing the old rows.
	hits := e.count("mb-genres")
	if err := e.svc.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if e.count("mb-genres") != hits {
		t.Errorf("asked again at once: %d -> %d", hits, e.count("mb-genres"))
	}
	e.mbGenres[mbBjork] = `{"id":"x","genres":[{"name":"experimental","count":1}]}`
	if _, err := e.pool.Exec(ctx, `UPDATE artists SET genres_checked_at = now() - interval '91 days'`); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Run(ctx); err != nil {
		t.Fatal(err)
	}
	got = e.genres(t, bjork)
	if _, ok := got["art pop/musicbrainz"]; ok || !near(got["experimental/musicbrainz"].Weight, 1) {
		t.Errorf("rows were not replaced: %+v", got)
	}
}

func TestGenreFailureKeepsOldDataAndArtistDue(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "", true)
	e.withMusicBrainz()
	bjork := e.artist(t, "Björk", mbBjork)
	e.mbGenres[mbBjork] = `{"genres":[{"name":"art pop","count":2}]}`
	if err := e.svc.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `UPDATE artists SET genres_checked_at = now() - interval '91 days'`); err != nil {
		t.Fatal(err)
	}
	e.mbFail[mbBjork] = true
	_ = e.svc.Run(ctx) // the failure is reported, the old rows stay
	if got := e.genres(t, bjork); len(got) != 1 {
		t.Errorf("old rows lost: %+v", got)
	}
	var due bool
	if err := e.pool.QueryRow(ctx, `SELECT genres_checked_at < now() - interval '90 days' FROM artists WHERE id = $1`, bjork).Scan(&due); err != nil || !due {
		t.Errorf("the artist is not due: %v %v", due, err)
	}
	// An unknown MBID is an answer: nothing known, nothing stored, not asked again.
	e.mbFail[mbBjork] = false
	delete(e.mbGenres, mbBjork)
	if err := e.svc.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if got := e.genres(t, bjork); len(got) != 0 {
		t.Errorf("rows of a vanished artist: %+v", got)
	}
}

func TestOfflineAsksNoGenres(t *testing.T) {
	e := newEnv(t, lfKey, false)
	e.withMusicBrainz()
	e.artist(t, "Björk", mbBjork)
	if err := e.svc.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if e.total() != 0 {
		t.Errorf("%d requests while offline", e.total())
	}
}

func TestWeighGenres(t *testing.T) {
	got := weighGenres([]string{"Rock", " rock ", "Pop", "x", ""}, []int{4, 8, 2, 0, 5}, 2, 0, nil)
	if len(got) != 2 || got[0].name != "rock" || got[0].weight != 1 || got[1].name != "pop" || got[1].weight != 0.25 {
		t.Errorf("got %+v", got)
	}
	if got := weighGenres([]string{"a", "b"}, []int{0, 0}, 5, 0, nil); len(got) != 2 || got[0].weight != 1 {
		t.Errorf("no votes: %+v", got)
	}
}

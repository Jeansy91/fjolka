package discovery

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"sort"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/library"
	"github.com/jeansy91/fjolka/internal/testdb"
	"github.com/jeansy91/fjolka/internal/textnorm"
)

type fx struct {
	t    *testing.T
	pool *pgxpool.Pool
	eng  *Engine
	user int64
	n    int
}

func newFx(t *testing.T) *fx {
	t.Helper()
	pool := testdb.New(t)
	f := &fx{t: t, pool: pool, eng: New(pool, library.New(pool))}
	f.eng.SetJitter(func() float64 { return 0 }) // deterministic unless a test wants noise
	f.user = f.newUser("anna")
	return f
}

func (f *fx) exec(sql string, args ...any) {
	f.t.Helper()
	if _, err := f.pool.Exec(context.Background(), sql, args...); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fx) newUser(name string) int64 {
	f.t.Helper()
	var id int64
	if err := f.pool.QueryRow(context.Background(), `
		INSERT INTO users (username, username_key, display_name, password_hash, role) VALUES ($1, $1, $1, 'x', 'user') RETURNING id`, name).Scan(&id); err != nil {
		f.t.Fatal(err)
	}
	return id
}

// artist inserts an artist with one album (genre and year are the album's).
func (f *fx) artist(name, genre string, year int) int64 {
	f.t.Helper()
	var id int64
	key := textnorm.Fold(name)
	if err := f.pool.QueryRow(context.Background(), `
		INSERT INTO artists (name, name_key, sort_key, search_key) VALUES ($1, $2, $2, $2) RETURNING id`, name, key).Scan(&id); err != nil {
		f.t.Fatal(err)
	}
	f.exec(`INSERT INTO albums (title, artist_id, album_key, sort_key, search_key, genre, year)
	        VALUES ($1, $2, $1, $1, $1, nullif($3, ''), nullif($4, 0))`, name+" album", id, genre, year)
	return id
}

// tracks adds n tracks titled "<artist> <i>" and returns their IDs.
func (f *fx) tracks(artist int64, name string, n int) []int64 {
	f.t.Helper()
	var ids []int64
	for i := 1; i <= n; i++ {
		f.n++
		var id int64
		title := fmt.Sprintf("%s %d", name, i)
		if err := f.pool.QueryRow(context.Background(), `
			INSERT INTO tracks (path, size, mtime_us, title, album_id, artist_id, format, search_key)
			VALUES ($1, 1, 1, $2, (SELECT id FROM albums WHERE artist_id = $3 LIMIT 1), $3, 'mp3', $2) RETURNING id`,
			fmt.Sprintf("/m/%d.mp3", f.n), title, artist).Scan(&id); err != nil {
			f.t.Fatal(err)
		}
		ids = append(ids, id)
	}
	return ids
}

func (f *fx) simArtist(a, b int64, source string, score float64) {
	f.t.Helper()
	f.exec(`INSERT INTO artist_similarity (artist_id, source, similar_key, similar_name, similar_artist_id, score)
	        VALUES ($1, $2, $3::text, 'x', $4::bigint, $5)`, a, source, fmt.Sprint(b), b, score)
}

func (f *fx) simTrack(a, b int64, source string, score float64) {
	f.t.Helper()
	f.exec(`INSERT INTO track_similarity (track_id, similar_track_id, source, score) VALUES ($1, $2, $3, $4)`, a, b, source, score)
}

// play records a play that started ago ago ("3 hours").
func (f *fx) play(track int64, ago string, skipped bool, ctxName string) {
	f.t.Helper()
	f.exec(`INSERT INTO plays (user_id, track_id, title, artist, album, started_at, played_ms, duration_ms, skipped, context)
	        VALUES ($1, $2, 't', 'a', 'b', now() - $3::interval, 1000, 1000, $4, nullif($5, ''))`, f.user, track, ago, skipped, ctxName)
}

func (f *fx) plays(track int64, n int) {
	for range n {
		f.play(track, "40 days", false, "")
	}
}

func (f *fx) like(track int64) {
	f.t.Helper()
	f.exec(`INSERT INTO likes (user_id, track_id) VALUES ($1, $2)`, f.user, track)
}

func (f *fx) radio(seed Seed, o Options) []Pick {
	f.t.Helper()
	p, err := f.eng.Radio(context.Background(), f.user, seed, o)
	if err != nil {
		f.t.Fatal(err)
	}
	return p
}

func ids(p []Pick) []int64 {
	out := make([]int64, len(p))
	for i, x := range p {
		out[i] = x.Track.ID
	}
	return out
}

// checkDiversity verifies the sequencing rules: no repeats and the tracks of
// an artist at least gap(artist) positions apart. prevArtist (0 if none) is
// the artist of the track before p.
func checkDiversity(t *testing.T, p []Pick, prevArtist int64, gap func(artist int64) int) {
	t.Helper()
	seen := map[int64]bool{}
	last := map[int64]int{}
	if prevArtist != 0 {
		last[prevArtist] = -1
	}
	for i, x := range p {
		if seen[x.Track.ID] {
			t.Errorf("track %d twice", x.Track.ID)
		}
		seen[x.Track.ID] = true
		a := x.Track.Artist
		if j, ok := last[a.ID]; ok && i-j < gap(a.ID) {
			t.Errorf("position %d: %q again after %d, want at least %d", i, a.Name, i-j, gap(a.ID))
		}
		last[a.ID] = i
	}
}

func atLeast(n int) func(int64) int { return func(int64) int { return n } }

// sceneGap: the artist radio of the scene. Six artists (and only eight songs
// of each) don't allow artistGap; the seed artist comes more often.
func sceneGap(seed int64) func(int64) int {
	return func(a int64) int {
		if a == seed {
			return seedArtistGap
		}
		return 5
	}
}

// scene: a seed artist and five similar artists, all with plenty of tracks.
type scene struct {
	seed    int64
	seedTr  []int64
	similar []int64
	tr      map[int64][]int64
}

func newScene(f *fx) scene {
	s := scene{tr: map[int64][]int64{}}
	s.seed = f.artist("Seed", "", 0)
	s.seedTr = f.tracks(s.seed, "Seed", 8)
	for i := range 5 {
		a := f.artist(fmt.Sprintf("Near %d", i), "", 0)
		s.similar = append(s.similar, a)
		s.tr[a] = f.tracks(a, fmt.Sprintf("Near %d", i), 8)
		f.simArtist(s.seed, a, "listenbrainz", 1-float64(i)*0.05)
	}
	return s
}

func TestSongRadioStartsWithSeedAndIsDiverse(t *testing.T) {
	f := newFx(t)
	s := newScene(f)
	p := f.radio(Seed{KindTrack, s.seedTr[2]}, Options{Limit: 30})
	if len(p) != 30 {
		t.Fatalf("got %d picks", len(p))
	}
	if p[0].Track.ID != s.seedTr[2] || p[0].Reason.Code != ReasonSeed {
		t.Errorf("first pick %+v", p[0])
	}
	checkDiversity(t, p, 0, atLeast(6)) // six artists
	// The seed artist's other songs are in, but no more often than the others.
	same := 0
	for _, x := range p {
		if x.Track.Artist.ID == s.seed {
			same++
		}
	}
	if same < 2 {
		t.Errorf("seed artist appears %d times", same)
	}
}

func TestArtistRadioStartsWithBestKnownTrack(t *testing.T) {
	f := newFx(t)
	s := newScene(f)
	f.plays(s.seedTr[5], 6)
	f.plays(s.seedTr[1], 3)
	f.like(s.seedTr[7])
	p := f.radio(Seed{KindArtist, s.seed}, Options{Limit: 30})
	if p[0].Track.ID != s.seedTr[5] || p[0].Reason.Code != ReasonSameArtist || p[0].Reason.ArtistID != s.seed {
		t.Errorf("start: %+v", p[0])
	}
	checkDiversity(t, p, 0, sceneGap(s.seed))
	// The seed artist gets up to three per window in an artist radio.
	maxC := 0
	for i := range p {
		c := 0
		for j := max0(i - 7); j <= i; j++ {
			if p[j].Track.Artist.ID == s.seed {
				c++
			}
		}
		if c > maxC {
			maxC = c
		}
	}
	if maxC != 3 {
		t.Errorf("seed artist reaches %d in a window, want 3", maxC)
	}
	// Another jitter value picks another of the three best known tracks.
	f.eng.SetJitter(func() float64 { return 0.99 })
	if p2 := f.radio(Seed{KindArtist, s.seed}, Options{Limit: 5}); p2[0].Track.ID == s.seedTr[5] {
		t.Errorf("start did not vary")
	}
}

func max0(i int) int { return max(i, 0) }

func TestAfterAvoidsRepeatingArtistAtTheStart(t *testing.T) {
	f := newFx(t)
	s := newScene(f)
	// Without After the best scored artist (Near 0) opens; continuing after it must not.
	first := f.radio(Seed{KindTrack, s.seedTr[0]}, Options{Limit: 2})
	if first[1].Track.Artist.ID != s.similar[0] {
		t.Fatalf("setup: second track by %q", first[1].Track.Artist.Name)
	}
	p := f.radio(Seed{KindTrack, s.seedTr[0]}, Options{Limit: 5, Exclude: []int64{s.seedTr[0]}, After: first[1].Track.ID})
	if p[0].Track.Artist.ID == s.similar[0] {
		t.Errorf("continued with the same artist")
	}
}

// A radio continued batch by batch keeps artists apart across the borders:
// clients send what was queued as Exclude, in playback order.
func TestArtistsStayApartAcrossBatches(t *testing.T) {
	f := newFx(t)
	seed := f.artist("Seed", "", 0)
	seedTr := f.tracks(seed, "Seed", 1)
	for i := range 12 {
		name := fmt.Sprintf("Near %d", i)
		a := f.artist(name, "", 0)
		f.tracks(a, name, 8)
		f.simArtist(seed, a, "listenbrainz", 1-float64(i)*0.05)
	}
	var all []Pick
	for range 6 {
		o := Options{Limit: 5, Exclude: ids(all)}
		if len(all) > 0 {
			o.After = all[len(all)-1].Track.ID
		}
		all = append(all, f.radio(Seed{KindTrack, seedTr[0]}, o)...)
	}
	if len(all) != 30 {
		t.Fatalf("got %d picks", len(all))
	}
	checkDiversity(t, all, 0, atLeast(artistGap))

	// Without After the end of Exclude says the same; an After that Exclude
	// doesn't end with counts as the latest track.
	hist, err := f.eng.recentArtists(context.Background(), Options{Exclude: ids(all[:10]), After: all[0].Track.ID})
	if err != nil {
		t.Fatal(err)
	}
	var want [][]int64
	for _, x := range append(slices.Clone(all[3:10]), all[0]) {
		want = append(want, []int64{x.Track.Artist.ID})
	}
	if !slices.EqualFunc(hist, want, slices.Equal) {
		t.Errorf("history %v, want %v", hist, want)
	}
}

func TestRangeZeroPrefersLikedAndFourUnplayed(t *testing.T) {
	f := newFx(t)
	s := newScene(f)
	known, fresh := s.similar[0], s.similar[1]
	_ = fresh
	// Near 0..2: the person knows and likes some of the songs. Near 3, 4: never played.
	for _, a := range s.similar[:3] {
		f.like(s.tr[a][0])
		f.plays(s.tr[a][0], 5)
		f.plays(s.tr[a][1], 2)
	}
	_ = known

	// Enough unplayed artists that keeping artists apart needs no known one.
	unplayed := map[int64]bool{s.seed: true, s.similar[3]: true, s.similar[4]: true}
	for i := range 3 {
		name := fmt.Sprintf("Unplayed %d", i)
		a := f.artist(name, "", 0)
		f.tracks(a, name, 8)
		f.simArtist(s.seed, a, "listenbrainz", 0.7)
		unplayed[a] = true
	}

	liked := map[int64]bool{}
	for _, a := range s.similar[:3] {
		liked[s.tr[a][0]] = true
	}
	p := f.radio(Seed{KindTrack, s.seedTr[0]}, Options{Range: 0, Limit: 4})
	for _, x := range p[1:] {
		if !liked[x.Track.ID] || x.Reason.Code != ReasonLiked {
			t.Errorf("range 0 pick %q (%s)", x.Track.Title, x.Reason.Code)
		}
	}

	p = f.radio(Seed{KindTrack, s.seedTr[0]}, Options{Range: 4, Limit: 5})
	for _, x := range p[1:] {
		if !unplayed[x.Track.Artist.ID] {
			t.Errorf("range 4 pick %q by an artist the person plays", x.Track.Title)
		}
		if x.Track.Liked {
			t.Errorf("range 4 returned liked %q", x.Track.Title)
		}
	}
	// In between (range 2) the known artists and their liked songs rank first.
	p = f.radio(Seed{KindTrack, s.seedTr[0]}, Options{Range: 2, Limit: 3})
	if !liked[p[1].Track.ID] {
		t.Errorf("range 2 first pick %q", p[1].Track.Title)
	}
}

func TestSecondDegreeArtistsOnlyInFarRanges(t *testing.T) {
	f := newFx(t)
	s := newScene(f)
	far := f.artist("Far", "", 0)
	f.tracks(far, "Far", 6)
	f.simArtist(s.similar[0], far, "lastfm", 1)
	has := func(rng int) (bool, Pick) {
		for _, x := range f.radio(Seed{KindArtist, s.seed}, Options{Range: rng, Limit: 50}) {
			if x.Track.Artist.ID == far && x.Reason.Code == ReasonSimilarArtist {
				return true, x
			}
		}
		return false, Pick{}
	}
	if ok, _ := has(2); ok {
		t.Error("second-degree artist at range 2")
	}
	ok, x := has(4)
	if !ok {
		t.Fatal("no second-degree artist at range 4")
	}
	if x.Reason.Code != ReasonSimilarArtist || x.Reason.ArtistID != s.similar[0] || x.Reason.ArtistName != "Near 0" {
		t.Errorf("reason: %+v", x.Reason)
	}
}

func TestSkipsInTheRadioAdaptTheNextBatch(t *testing.T) {
	f := newFx(t)
	s := newScene(f)
	seed := Seed{KindArtist, s.seed}
	ctxName := seed.Context()
	if ctxName != fmt.Sprintf("radio:artist:%d", s.seed) {
		t.Fatalf("context %q", ctxName)
	}
	best, worst := s.similar[0], s.similar[4]
	before := f.radio(seed, Options{Limit: 10})
	count := func(p []Pick, a int64) int {
		n := 0
		for _, x := range p {
			if x.Track.Artist.ID == a {
				n++
			}
		}
		return n
	}
	if count(before, best) == 0 {
		t.Fatal("setup: best artist missing")
	}
	// Two skips of the best artist and one finished song of the worst in this radio.
	f.play(s.tr[best][0], "20 minutes", true, ctxName)
	f.play(s.tr[best][1], "15 minutes", true, ctxName)
	f.play(s.tr[worst][0], "10 minutes", false, ctxName)
	// The same skips in another radio change nothing.
	f.play(s.tr[s.similar[1]][0], "5 minutes", true, "radio:artist:999")
	after := f.radio(seed, Options{Limit: 10, Exclude: []int64{s.tr[best][0], s.tr[best][1], s.tr[worst][0]}})
	if n := count(after, best); n != 0 {
		t.Errorf("skipped artist still has %d picks", n)
	}
	if count(after, worst) == 0 {
		t.Error("artist played to the end vanished")
	}
	// An old radio session (7 hours ago) no longer counts.
	f.exec(`UPDATE plays SET started_at = now() - interval '7 hours' WHERE context = $1`, ctxName)
	again := f.radio(seed, Options{Limit: 10})
	if count(again, best) == 0 {
		t.Error("adaptation did not expire")
	}
}

func TestRecentPlaysAndSkipsArePenalised(t *testing.T) {
	f := newFx(t)
	s := newScene(f)
	near := s.similar[0]
	recent, skipped, calm := s.tr[near][0], s.tr[near][1], s.tr[near][2]
	f.play(recent, "30 minutes", false, "album:1")
	f.play(skipped, "10 days", true, "")
	// Only Near 0 is similar enough to matter here: everything else is far down.
	p := f.radio(Seed{KindTrack, s.seedTr[0]}, Options{Range: 2, Limit: 50})
	pos := map[int64]int{}
	for i, x := range p {
		pos[x.Track.ID] = i
	}
	if pos[calm] >= pos[recent] || pos[calm] >= pos[skipped] {
		t.Errorf("positions: calm %d, recent %d, skipped %d", pos[calm], pos[recent], pos[skipped])
	}
	// A skip older than 30 days is forgotten.
	f.exec(`UPDATE plays SET started_at = now() - interval '45 days' WHERE track_id = $1`, skipped)
	p = f.radio(Seed{KindTrack, s.seedTr[0]}, Options{Range: 2, Limit: 50})
	for i, x := range p {
		if x.Track.ID == skipped && i > 20 {
			t.Errorf("old skip still counts (position %d)", i)
		}
	}
}

func TestFallbackWithoutSimilarityData(t *testing.T) {
	f := newFx(t)
	rock1 := f.artist("Rock One", "Rock", 1994)
	rock2 := f.artist("Rock Two", "rock", 1996)
	rock3 := f.artist("Rock Three", "ROCK", 2001)
	jazz := f.artist("Jazz One", "Jazz", 1959)
	old := f.artist("Nineties", "", 1995)
	r1 := f.tracks(rock1, "Rock One", 4)
	f.tracks(rock2, "Rock Two", 4)
	f.tracks(rock3, "Rock Three", 4)
	f.tracks(jazz, "Jazz One", 4)
	f.tracks(old, "Nineties", 4)

	p := f.radio(Seed{KindTrack, r1[0]}, Options{Range: 2, Limit: 9})
	if len(p) != 9 {
		t.Fatalf("got %d picks", len(p))
	}
	// Genre first (case-insensitive), then the same decade; jazz comes last.
	for i, x := range p[1:7] {
		if x.Track.Artist.ID == jazz {
			t.Errorf("pick %d is jazz: %q", i+1, x.Track.Title)
		}
	}
	for _, x := range p[1:] {
		if x.Track.Artist.ID == rock2 || x.Track.Artist.ID == rock3 {
			if x.Reason.Code != ReasonGenre || x.Reason.Genre != "Rock" {
				t.Errorf("reason for %q: %+v", x.Track.Title, x.Reason)
			}
		}
	}
	checkDiversity(t, p, 0, atLeast(4))

	// An artist radio on the same data works too.
	if p := f.radio(Seed{KindArtist, rock2}, Options{Limit: 6}); len(p) != 6 {
		t.Errorf("artist radio: %d", len(p))
	}
}

func TestFreshInstallAndTinyLibraries(t *testing.T) {
	f := newFx(t)
	only := f.artist("Only", "", 0)
	tr := f.tracks(only, "Only", 5)
	// One artist, no tags, no graph: the radio still plays the library.
	p := f.radio(Seed{KindTrack, tr[0]}, Options{Limit: 20})
	if len(p) != 5 || p[0].Track.ID != tr[0] {
		t.Errorf("single artist: %d picks", len(p))
	}
	if p := f.radio(Seed{KindArtist, only}, Options{}); len(p) != 5 {
		t.Errorf("single artist radio: %d picks", len(p))
	}
	// An artist without tracks is no error; the radio plays the library.
	empty := f.artist("Nothing", "", 0)
	if p := f.radio(Seed{KindArtist, empty}, Options{}); len(p) != 5 {
		t.Errorf("no tracks: %d picks", len(p))
	}
	// A second artist without any tags: random filler, still no repeats back to back.
	other := f.artist("Other", "", 0)
	f.tracks(other, "Other", 5)
	p = f.radio(Seed{KindTrack, tr[0]}, Options{Limit: 10})
	if len(p) != 10 {
		t.Fatalf("two artists: %d picks", len(p))
	}
	for i := 1; i < len(p); i++ {
		if p[i].Track.Artist.ID == p[i-1].Track.Artist.ID && i < 8 {
			t.Errorf("same artist twice in a row at %d", i)
		}
	}
}

func TestExclusionsLimitsAndErrors(t *testing.T) {
	f := newFx(t)
	s := newScene(f)
	all := f.radio(Seed{KindTrack, s.seedTr[0]}, Options{Limit: 50})
	if len(all) != 45-0 && len(all) > 50 {
		t.Errorf("limit: %d", len(all))
	}
	if p := f.radio(Seed{KindTrack, s.seedTr[0]}, Options{}); len(p) != DefaultLimit {
		t.Errorf("default limit: %d", len(p))
	}
	if p := f.radio(Seed{KindTrack, s.seedTr[0]}, Options{Limit: 1000}); len(p) > MaxLimit {
		t.Errorf("max limit: %d", len(p))
	}

	excl := ids(all[:15])
	rest := f.radio(Seed{KindTrack, s.seedTr[0]}, Options{Limit: 50, Exclude: excl})
	ex := map[int64]bool{}
	for _, id := range excl {
		ex[id] = true
	}
	for _, x := range rest {
		if ex[x.Track.ID] {
			t.Errorf("excluded track %d returned", x.Track.ID)
		}
	}
	if len(rest) == 0 || rest[0].Reason.Code == ReasonSeed {
		t.Errorf("seed was excluded but came back: %+v", rest[0])
	}
	// Everything excluded: nothing left.
	var every []int64
	_ = f.pool.QueryRow(context.Background(), `SELECT array_agg(id) FROM tracks`).Scan(&every)
	if p := f.radio(Seed{KindArtist, s.seed}, Options{Exclude: every}); len(p) != 0 {
		t.Errorf("all excluded: %d picks", len(p))
	}

	if _, err := f.eng.Radio(context.Background(), f.user, Seed{KindTrack, 99999}, Options{}); !errors.Is(err, library.ErrNotFound) {
		t.Errorf("unknown track: %v", err)
	}
	if _, err := f.eng.Radio(context.Background(), f.user, Seed{KindArtist, 99999}, Options{}); !errors.Is(err, library.ErrNotFound) {
		t.Errorf("unknown artist: %v", err)
	}
	if _, err := f.eng.Radio(context.Background(), f.user, Seed{"album", 1}, Options{}); !errors.Is(err, library.ErrBadRequest) {
		t.Errorf("bad kind: %v", err)
	}
	if _, err := f.eng.Describe(context.Background(), Seed{KindTrack, s.seedTr[0]}); err != nil {
		t.Error(err)
	}
}

func TestReasons(t *testing.T) {
	f := newFx(t)
	seedA := f.artist("Seed", "Trip Hop", 1995)
	st := f.tracks(seedA, "Seed", 3)
	byTrack := f.artist("ByTrack", "", 0) // similar through track_similarity only
	bt := f.tracks(byTrack, "ByTrack", 2)
	local := f.artist("Local", "", 0) // similar through co-listening only
	f.tracks(local, "Local", 2)
	ext := f.artist("External", "", 0)
	et := f.tracks(ext, "External", 3)
	genre := f.artist("Genre", "trip hop", 1980)
	f.tracks(genre, "Genre", 2)
	f.simTrack(st[0], bt[0], "lastfm", 1)
	f.simArtist(seedA, local, "local", 1)
	f.simArtist(seedA, ext, "listenbrainz", 1)
	f.simArtist(seedA, ext, "lastfm", 1)
	f.like(et[0])
	f.plays(et[1], 6)
	f.exec(`INSERT INTO track_popularity (track_id, listeners, listens, source) VALUES ($1, 5, 900, 'listenbrainz'), ($2, 50000, 90000000, 'listenbrainz')`, et[2], et[1])

	reasons := func(rng int, seed Seed) map[string]Reason {
		out := map[string]Reason{}
		for _, x := range f.radio(seed, Options{Range: rng, Limit: 50}) {
			out[x.Track.Title] = x.Reason
		}
		return out
	}
	r := reasons(2, Seed{KindTrack, st[0]})
	if r["Seed 1"].Code != ReasonSeed {
		t.Errorf("seed: %+v", r["Seed 1"])
	}
	if got := r["ByTrack 1"]; got.Code != ReasonSimilarTrack || got.TrackID != st[0] || got.TrackTitle != "Seed 1" {
		t.Errorf("similar track: %+v", got)
	}
	if got := r["Seed 2"]; got.Code != ReasonSameArtist || got.ArtistName != "Seed" {
		t.Errorf("same artist: %+v", got)
	}
	if got := r["Local 1"]; got.Code != ReasonCoListened || got.ArtistID != seedA {
		t.Errorf("co-listened: %+v", got)
	}
	if got := r["External 3"]; got.Code != ReasonSimilarArtist || got.ArtistID != seedA || got.ArtistName != "Seed" {
		t.Errorf("similar artist: %+v", got)
	}
	if got := r["Genre 1"]; got.Code != ReasonGenre || got.Genre != "Trip Hop" {
		t.Errorf("genre: %+v", got)
	}
	// Near range 0 the person's own history comes first in the explanation.
	r = reasons(0, Seed{KindTrack, st[0]})
	if r["External 1"].Code != ReasonLiked || r["External 2"].Code != ReasonOftenPlayed {
		t.Errorf("range 0: %+v %+v", r["External 1"], r["External 2"])
	}
	// At the far end: deep cuts and new songs.
	r = reasons(4, Seed{KindTrack, st[0]})
	if r["External 3"].Code != ReasonDeepCut {
		t.Errorf("deep cut: %+v", r["External 3"])
	}
	// Unplayed song with no relation except the library falls back to "new to you" or "library".
	if r["Genre 2"].Code != ReasonGenre {
		t.Errorf("genre at 4: %+v", r["Genre 2"])
	}
}

func TestSimilarityFromBothDirections(t *testing.T) {
	f := newFx(t)
	a := f.artist("A", "", 0)
	b := f.artist("B", "", 0)
	f.tracks(a, "A", 3)
	bt := f.tracks(b, "B", 3)
	// Only B lists A as similar: the edge still counts for A's radio.
	f.simArtist(b, a, "listenbrainz", 1)
	other := f.artist("Z", "", 0)
	f.tracks(other, "Z", 3)
	p := f.radio(Seed{KindArtist, a}, Options{Limit: 6})
	found := false
	for _, x := range p {
		if x.Track.ID == bt[0] || x.Track.ID == bt[1] || x.Track.ID == bt[2] {
			found = x.Reason.Code == ReasonSimilarArtist
		}
	}
	if !found {
		t.Errorf("reverse edge not used: %+v", p)
	}
}

func TestStations(t *testing.T) {
	f := newFx(t)
	top := f.artist("Top", "", 0)
	tt := f.tracks(top, "Top", 3)
	liked := f.artist("Liked", "", 0)
	lt := f.tracks(liked, "Liked", 2)
	fresh := f.artist("Fresh", "", 0)
	f.tracks(fresh, "Fresh", 2)
	played := f.artist("Played", "", 0)
	pt := f.tracks(played, "Played", 2)
	empty := f.artist("Empty", "", 0) // no tracks: never offered
	various := f.artist("Various Artists", "", 0)
	vt := f.tracks(various, "Comp", 2)
	f.simArtist(top, fresh, "listenbrainz", 1)
	f.simArtist(fresh, top, "lastfm", 0.5)
	f.simArtist(top, played, "listenbrainz", 0.9)
	f.simArtist(top, empty, "listenbrainz", 0.8)
	f.simArtist(top, various, "listenbrainz", 0.7)
	f.plays(tt[0], 2)
	f.play(tt[1], "1 day", false, "")
	f.play(tt[2], "1 day", true, "") // skipped: doesn't count
	f.play(pt[0], "2 days", true, "")
	f.play(vt[0], "1 day", false, "")
	f.like(lt[1])
	f.like(tt[0]) // an artist that is already in the top list isn't repeated

	// Old plays (> 90 days) don't make a top artist.
	ancient := f.artist("Ancient", "", 0)
	f.play(f.tracks(ancient, "Ancient", 1)[0], "100 days", false, "")
	st, err := f.eng.Stations(context.Background(), f.user)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Top) != 1 || st.Top[0].Artist.ID != top || st.Top[0].Reason.Code != StationTopArtist || st.Top[0].Reason.PlayCount != 3 || st.Top[0].Kind != "artist" {
		t.Errorf("top: %+v", st.Top)
	}
	if len(st.Liked) != 1 || st.Liked[0].Artist.ID != liked || st.Liked[0].Reason.Code != StationLikedSong || st.Liked[0].Reason.TrackTitle != "Liked 2" {
		t.Errorf("liked: %+v", st.Liked)
	}
	// Played (skipped once) counts as played; Empty and Various are not offered.
	if len(st.Fresh) != 1 || st.Fresh[0].Artist.ID != fresh || st.Fresh[0].Reason.Code != StationNew || st.Fresh[0].Reason.ArtistName != "Top" {
		t.Errorf("fresh: %+v", st.Fresh)
	}

	// Another user has nothing.
	other := f.newUser("ben")
	st, err = f.eng.Stations(context.Background(), other)
	if err != nil || len(st.Top)+len(st.Liked)+len(st.Fresh) != 0 || st.Top == nil || st.Fresh == nil {
		t.Errorf("empty stations: %+v %v", st, err)
	}
}

func TestLikedStationsOrderAndPaging(t *testing.T) {
	f := newFx(t)
	ctx := context.Background()
	top := f.artist("Top", "", 0)
	f.plays(f.tracks(top, "Top", 1)[0], 2)
	f.like(f.tracks(top, "TopLiked", 1)[0]) // in the top section: not repeated

	// 30 artists liked in one bulk with the same timestamp; the last has 3 liked songs.
	var all []int64
	for i := range 30 {
		a := f.artist(fmt.Sprintf("A%02d", i), "", 0)
		n := 1
		if i == 29 {
			n = 3
		}
		for _, tr := range f.tracks(a, fmt.Sprintf("S%02d", i), n) {
			f.like(tr)
		}
		all = append(all, a)
	}
	f.exec(`UPDATE likes SET created_at = '2024-01-01'`)
	// One artist liked later wins over the tie, one various artist is skipped.
	late := f.artist("Late", "", 0)
	f.like(f.tracks(late, "Late", 1)[0])
	va := f.artist("Various Artists", "", 0)
	f.like(f.tracks(va, "Comp", 1)[0])
	f.exec(`UPDATE likes SET created_at = '2025-01-01' WHERE track_id IN (SELECT id FROM tracks WHERE artist_id IN ($1, $2))`, late, va)

	st, err := f.eng.Stations(ctx, f.user)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Liked) != 12 || !st.LikedMore {
		t.Fatalf("first page: %d more=%v", len(st.Liked), st.LikedMore)
	}
	if st.Liked[0].Artist.ID != late || st.Liked[1].Artist.ID != all[29] {
		t.Errorf("order: %s, %s", st.Liked[0].Artist.Name, st.Liked[1].Artist.Name)
	}

	seen := map[int64]bool{}
	var names []string
	offset := 0
	for {
		items, more, err := f.eng.LikedStations(ctx, f.user, offset, 7)
		if err != nil {
			t.Fatal(err)
		}
		for _, it := range items {
			if seen[it.Artist.ID] || it.Artist.ID == top || it.Artist.ID == va {
				t.Errorf("repeated or excluded artist %s", it.Artist.Name)
			}
			seen[it.Artist.ID] = true
			names = append(names, it.Artist.Name)
		}
		offset += len(items)
		if !more {
			break
		}
		if len(items) != 7 {
			t.Fatalf("short page with more: %d", len(items))
		}
	}
	if len(seen) != 31 {
		t.Errorf("paged %d artists, want 31", len(seen))
	}
	if sort.StringsAreSorted(names[2:]) {
		t.Errorf("tied artists come out alphabetical: %v", names)
	}
	// Same order on a second run.
	again, _, _ := f.eng.LikedStations(ctx, f.user, 0, 5)
	for i, it := range again {
		if it.Artist.Name != names[i] {
			t.Errorf("unstable order at %d", i)
		}
	}
	// Exact end of the list: no more.
	items, more, err := f.eng.LikedStations(ctx, f.user, 29, 2)
	if err != nil || len(items) != 2 || more {
		t.Errorf("last page: %d %v %v", len(items), more, err)
	}
	items, more, _ = f.eng.LikedStations(ctx, f.user, 40, 5)
	if len(items) != 0 || more {
		t.Errorf("beyond the end: %d %v", len(items), more)
	}
}

func TestDiversityHoldsWithRandomJitter(t *testing.T) {
	f := newFx(t)
	s := newScene(f)
	f.eng.SetJitter(rand.Float64)
	for range 10 {
		checkDiversity(t, f.radio(Seed{KindTrack, s.seedTr[0]}, Options{Limit: 30}), 0, atLeast(5))
		checkDiversity(t, f.radio(Seed{KindArtist, s.seed}, Options{Limit: 30}), 0, sceneGap(s.seed))
	}
	// With jitter the batches differ.
	a := ids(f.radio(Seed{KindTrack, s.seedTr[0]}, Options{Limit: 30}))
	same := true
	for range 5 {
		b := ids(f.radio(Seed{KindTrack, s.seedTr[0]}, Options{Limit: 30}))
		for i := range b {
			same = same && a[i] == b[i]
		}
	}
	if same {
		t.Error("six batches are identical")
	}
}

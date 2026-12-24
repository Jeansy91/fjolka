package discovery

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jeansy91/fjolka/internal/library"
)

// mixScene: two separate tastes (rock and jazz, three artists each, all
// related to each other), an unplayed artist next to each, and an unrelated one.
type mixScene struct {
	rock, jazz         []int64
	rockNear, jazzNear int64
	tr                 map[int64][]int64
}

func newMixScene(f *fx) mixScene {
	s := mixScene{tr: map[int64][]int64{}}
	mk := func(name, genre string) int64 {
		a := f.artist(name, genre, 1990)
		s.tr[a] = f.tracks(a, name, 12)
		return a
	}
	for i := range 3 {
		s.rock = append(s.rock, mk(fmt.Sprintf("Rock %d", i), "Rock"))
		s.jazz = append(s.jazz, mk(fmt.Sprintf("Jazz %d", i), "Jazz"))
	}
	for _, g := range [][]int64{s.rock, s.jazz} {
		f.simArtist(g[0], g[1], "listenbrainz", 1)
		f.simArtist(g[1], g[2], "listenbrainz", 1)
		f.simArtist(g[0], g[2], "lastfm", 0.9)
	}
	s.rockNear = mk("Rock Near", "Rock")
	s.jazzNear = mk("Jazz Near", "Jazz")
	near := []int64{s.rockNear}
	for i := range 2 {
		near = append(near, mk(fmt.Sprintf("Rock Extra %d", i), "Rock"))
	}
	for _, a := range s.rock {
		for _, n := range near {
			f.simArtist(a, n, "listenbrainz", 0.9)
		}
	}
	near = []int64{s.jazzNear}
	for i := range 2 {
		near = append(near, mk(fmt.Sprintf("Jazz Extra %d", i), "Jazz"))
	}
	for _, a := range s.jazz {
		for _, n := range near {
			f.simArtist(a, n, "listenbrainz", 0.9)
		}
	}
	for _, g := range [][]int64{s.rock, s.jazz} {
		for _, a := range g {
			for _, id := range s.tr[a][:11] {
				f.play(id, "1 day", false, "")
				f.play(id, "2 days", false, "")
			}
		}
	}
	return s
}

func (f *fx) mixes(rng int) []Mix {
	f.t.Helper()
	m, err := f.eng.Mixes(context.Background(), f.user, rng)
	if err != nil {
		f.t.Fatal(err)
	}
	return m
}

func (f *fx) mix(id int64) MixDetail {
	f.t.Helper()
	d, err := f.eng.Mix(context.Background(), f.user, id)
	if err != nil {
		f.t.Fatal(err)
	}
	return d
}

func artistIDs(m Mix) map[int64]bool {
	out := map[int64]bool{}
	for _, a := range m.Artists {
		out[a.ID] = true
	}
	return out
}

func TestTwoTastesMakeTwoMixes(t *testing.T) {
	f := newFx(t)
	s := newMixScene(f)
	ms := f.mixes(2)
	var daily []Mix
	var disc *Mix
	for i, m := range ms {
		if m.Kind == MixDiscovery {
			disc = &ms[i]
		} else {
			daily = append(daily, m)
		}
	}
	if len(daily) != 2 {
		t.Fatalf("%d daily mixes, want 2: %+v", len(daily), ms)
	}
	if disc == nil {
		t.Errorf("no discovery mix")
	}
	for i, m := range daily {
		if m.Position != i+1 || m.TrackCount < 30 || m.TrackCount > 40 {
			t.Errorf("mix %d: position %d, %d tracks", i, m.Position, m.TrackCount)
		}
		a := artistIDs(m)
		isRock, isJazz := a[s.rock[0]], a[s.jazz[0]]
		if isRock == isJazz {
			t.Errorf("mix %d mixes the tastes: %+v", i, m.Artists)
		}
		for _, id := range append(append([]int64{}, s.rock...), s.jazz...) {
			if a[id] != (isRock && contains(s.rock, id) || isJazz && contains(s.jazz, id)) {
				t.Errorf("mix %d: artist %d wrongly in or out", i, id)
			}
		}
		want := "Rock"
		if isJazz {
			want = "Jazz"
		}
		if m.Genre == nil || *m.Genre != want {
			t.Errorf("mix %d genre %v, want %s", i, m.Genre, want)
		}
		if len(m.Albums) == 0 || m.Palette != i {
			t.Errorf("mix %d: albums %v palette %d", i, m.Albums, m.Palette)
		}
		d := f.mix(m.ID)
		checkDiversity(t, d.Tracks, 0, atLeast(4)) // most songs are of three artists
		for _, p := range d.Tracks {
			if p.Reason.Code == "" {
				t.Errorf("track %d has no reason", p.Track.ID)
			}
		}
		// The tracks of a rock mix are rock-ish: from the cluster or its neighbour.
		for _, p := range d.Tracks {
			aid := p.Track.Artist.ID
			if isRock && (contains(s.jazz, aid) || aid == s.jazzNear) || isJazz && (contains(s.rock, aid) || aid == s.rockNear) {
				t.Errorf("mix %d has a track of the other taste: %s", i, p.Track.Artist.Name)
			}
		}
	}
}

func TestRangeShiftsTheDiscoveryShare(t *testing.T) {
	f := newFx(t)
	newMixScene(f)
	share := func(rng int) float64 {
		for _, m := range f.mixes(rng) {
			if m.Kind != MixDaily {
				continue
			}
			d := f.mix(m.ID)
			fresh := 0
			for _, p := range d.Tracks {
				var played bool
				if err := f.pool.QueryRow(context.Background(), `SELECT EXISTS (SELECT 1 FROM plays WHERE user_id = $1 AND track_id = $2)`, f.user, p.Track.ID).Scan(&played); err != nil {
					t.Fatal(err)
				}
				if !played {
					fresh++
				}
			}
			return float64(fresh) / float64(len(d.Tracks))
		}
		t.Fatal("no daily mix")
		return 0
	}
	s0, s2, s4 := share(0), share(2), share(4)
	if !(s0 < 0.2 && s2 > 0.25 && s2 < 0.45 && s4 > 0.6) {
		t.Errorf("shares %.2f %.2f %.2f", s0, s2, s4)
	}
}

func TestDiscoveryMixHasOnlyNeverPlayedArtists(t *testing.T) {
	f := newFx(t)
	s := newMixScene(f)
	// An unplayed artist with a heard sibling stays out: only unknown artists count.
	f.like(s.tr[s.rockNear][0]) // now Rock Near is no stranger any more
	for _, rng := range []int{2, 4} {
		var found bool
		for _, m := range f.mixes(rng) {
			if m.Kind != MixDiscovery {
				continue
			}
			found = true
			if m.Genre != nil {
				t.Errorf("discovery mix genre %v", *m.Genre)
			}
			d := f.mix(m.ID)
			if len(d.Tracks) < 15 || len(d.Tracks) > 30 {
				t.Errorf("%d tracks", len(d.Tracks))
			}
			for _, p := range d.Tracks {
				aid := p.Track.Artist.ID
				if contains(s.rock, aid) || contains(s.jazz, aid) || aid == s.rockNear {
					t.Errorf("track of artist %q in the discovery mix", p.Track.Artist.Name)
				}
				switch p.Reason.Code {
				case ReasonSimilarArtist, ReasonCoListened, ReasonDeepCut:
				default:
					t.Errorf("reason %q", p.Reason.Code)
				}
			}
		}
		if !found {
			t.Errorf("range %d: no discovery mix", rng)
		}
	}
}

func TestDiscoveryMixCoversSeveralNewArtists(t *testing.T) {
	f := newFx(t)
	s := newMixScene(f)
	var disc *Mix
	ms := f.mixes(2)
	for i := range ms {
		if ms[i].Kind == MixDiscovery {
			disc = &ms[i]
		}
	}
	if disc == nil {
		t.Fatal("no discovery mix")
	}
	d := f.mix(disc.ID)
	played := map[int64]bool{}
	for _, g := range [][]int64{s.rock, s.jazz} {
		for _, a := range g {
			played[a] = true
		}
	}
	for _, p := range d.Tracks {
		if played[p.Track.Artist.ID] {
			t.Errorf("track of played artist %q", p.Track.Artist.Name)
		}
		if p.Track.Liked {
			t.Errorf("liked track")
		}
	}
	// Rock Near is unplayed too and similar to the rock artists, so it belongs.
	got := map[int64]bool{}
	for _, p := range d.Tracks {
		got[p.Track.Artist.ID] = true
	}
	if !got[s.rockNear] || len(got) < 4 {
		t.Errorf("artists in the discovery mix: %v", got)
	}
	checkDiversity(t, d.Tracks, 0, atLeast(5)) // few new artists in this library
}

func TestMixRegeneration(t *testing.T) {
	f := newFx(t)
	newMixScene(f)
	now := time.Now()
	f.eng.SetClock(func() time.Time { return now })
	ids := func(ms []Mix) []int64 {
		var out []int64
		for _, m := range ms {
			out = append(out, m.ID)
		}
		return out
	}
	first := f.mixes(2)
	if len(first) == 0 {
		t.Fatal("no mixes")
	}
	// Same day, same range: the stored mixes.
	now = now.Add(time.Minute)
	if got := f.mixes(2); fmt.Sprint(ids(got)) != fmt.Sprint(ids(first)) {
		t.Errorf("same day regenerated: %v -> %v", ids(first), ids(got))
	}
	// Another range: new content with that range, under the same IDs.
	second := f.mixes(4)
	if fmt.Sprint(ids(second)) != fmt.Sprint(ids(first)) || second[0].RangeUsed != 4 || !second[0].CreatedAt.After(first[0].CreatedAt) {
		t.Errorf("range change: %v -> %v, range %d", ids(first), ids(second), second[0].RangeUsed)
	}
	// The next day: new content, but not the very same order as yesterday.
	yesterday := f.mix(second[0].ID)
	now = time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, now.Location()).Add(24 * time.Hour)
	third := f.mixes(4)
	if fmt.Sprint(ids(third)) != fmt.Sprint(ids(second)) || !third[0].CreatedAt.After(second[0].CreatedAt) {
		t.Errorf("next day: %v -> %v, made %v", ids(second), ids(third), third[0].CreatedAt)
	}
	today := f.mix(third[0].ID)
	same := len(today.Tracks) == len(yesterday.Tracks)
	for i := 0; same && i < len(today.Tracks); i++ {
		same = today.Tracks[i].Track.ID == yesterday.Tracks[i].Track.ID
	}
	if same {
		t.Errorf("same order two days in a row")
	}
	// Refresh regenerates even on the same day.
	now = now.Add(time.Minute)
	r, err := f.eng.RefreshMixes(context.Background(), f.user, 4)
	if err != nil || fmt.Sprint(ids(r)) != fmt.Sprint(ids(third)) || !r[0].CreatedAt.After(third[0].CreatedAt) {
		t.Errorf("refresh: %v %v", ids(r), err)
	}
}

func TestRegeneratedMixKeepsItsIDAndGetsNewContent(t *testing.T) {
	f := newFx(t)
	newMixScene(f)
	ctx := context.Background()
	first := f.mixes(2)
	if len(first) < 2 {
		t.Fatalf("mixes: %+v", first)
	}
	id := first[0].ID
	// Stand-ins for what a regeneration has to replace or remove: other
	// content, a second row in the same slot and a position nobody makes.
	stale := f.tracks(f.artist("Stale", "Polka", 1990), "Stale", 1)[0]
	f.exec(`UPDATE mixes SET artist_ids = '{}', genre = 'Polka', album_ids = '{}', range_used = 0 WHERE id = $1`, id)
	f.exec(`DELETE FROM mix_tracks WHERE mix_id = $1`, id)
	f.exec(`INSERT INTO mix_tracks (mix_id, pos, track_id, reason) VALUES ($1, 0, $2, '{}')`, id, stale)
	var gone []int64
	for _, pos := range []int{first[0].Position, 6} {
		var other int64
		if err := f.pool.QueryRow(ctx, `INSERT INTO mixes (user_id, kind, position, range_used) VALUES ($1, 'daily', $2, 2) RETURNING id`,
			f.user, pos).Scan(&other); err != nil {
			t.Fatal(err)
		}
		gone = append(gone, other)
	}

	got, err := f.eng.RefreshMixes(ctx, f.user, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(first) {
		t.Fatalf("%d mixes, want %d: %+v", len(got), len(first), got)
	}
	for i, m := range got {
		if m.ID != first[i].ID || m.Kind != first[i].Kind || m.Position != first[i].Position {
			t.Errorf("mix %d: %d %s %d, was %d %s %d", i, m.ID, m.Kind, m.Position, first[i].ID, first[i].Kind, first[i].Position)
		}
	}
	d := f.mix(id)
	if d.RangeUsed != 2 || d.Genre == nil || *d.Genre == "Polka" || len(d.Artists) == 0 || len(d.Albums) == 0 || len(d.Tracks) != d.TrackCount || len(d.Tracks) < 30 {
		t.Errorf("content not replaced: %+v, %d tracks", d.Mix, len(d.Tracks))
	}
	for _, p := range d.Tracks {
		if p.Track.ID == stale {
			t.Errorf("stale track kept")
		}
	}
	for _, other := range gone {
		if _, err := f.eng.Mix(ctx, f.user, other); !errors.Is(err, library.ErrNotFound) {
			t.Errorf("mix %d: %v", other, err)
		}
	}
}

func TestNewUserHasNoMixes(t *testing.T) {
	f := newFx(t)
	newMixScene(f)
	other := f.newUser("ben")
	ms, err := f.eng.Mixes(context.Background(), other, 2)
	if err != nil || len(ms) != 0 {
		t.Errorf("mixes %v err %v", ms, err)
	}
	// One play of one artist is no taste yet.
	f.exec(`INSERT INTO plays (user_id, track_id, title, artist, album, started_at, played_ms, duration_ms, skipped)
	        SELECT $1, id, 't', 'a', 'b', now(), 1000, 1000, false FROM tracks LIMIT 1`, other)
	ms, err = f.eng.Mixes(context.Background(), other, 2)
	if err != nil || len(ms) != 0 {
		t.Errorf("after one play: %v err %v", ms, err)
	}
}

func TestMixesArePrivate(t *testing.T) {
	f := newFx(t)
	newMixScene(f)
	ms := f.mixes(2)
	ben := f.newUser("ben")
	if got, err := f.eng.Mixes(context.Background(), ben, 2); err != nil || len(got) != 0 {
		t.Errorf("ben sees %v (%v)", got, err)
	}
	if _, err := f.eng.Mix(context.Background(), ben, ms[0].ID); !errors.Is(err, library.ErrNotFound) {
		t.Errorf("ben opens anna's mix: %v", err)
	}
	// Regenerating for ben leaves anna's mixes alone.
	if _, err := f.eng.RefreshMixes(context.Background(), ben, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := f.eng.Mix(context.Background(), f.user, ms[0].ID); err != nil {
		t.Errorf("anna lost her mix: %v", err)
	}
}

func TestPregenerateOnlyActiveUsers(t *testing.T) {
	f := newFx(t)
	newMixScene(f)
	f.newUser("idle")
	n, err := f.eng.PregenerateMixes(context.Background())
	if err != nil || n != 1 {
		t.Fatalf("pregenerated %d (%v)", n, err)
	}
	var c int
	if err := f.pool.QueryRow(context.Background(), `SELECT count(*) FROM mixes WHERE user_id = $1`, f.user).Scan(&c); err != nil || c == 0 {
		t.Errorf("mixes %d (%v)", c, err)
	}
}

func TestClusterArtistsIsDeterministic(t *testing.T) {
	var taste []tasteArtist
	for i := range 8 {
		taste = append(taste, tasteArtist{id: int64(i + 1), name: fmt.Sprint(i), weight: float64(10 - i)})
	}
	edges := map[int64]map[int64]*artistEdge{}
	link := func(a, b int64) {
		for _, p := range [][2]int64{{a, b}, {b, a}} {
			if edges[p[0]] == nil {
				edges[p[0]] = map[int64]*artistEdge{}
			}
			edges[p[0]][p[1]] = &artistEdge{sum: 1}
		}
	}
	link(1, 2)
	link(2, 3)
	link(1, 3)
	link(5, 6)
	link(6, 7)
	link(5, 7)
	a := clusterArtists(taste, edges, 52)
	b := clusterArtists(taste, edges, 52)
	if len(a) != 2 || fmt.Sprint(a) != fmt.Sprint(b) {
		t.Fatalf("clusters %v", a)
	}
	if len(a[0]) != 3 || len(a[1]) != 3 {
		t.Errorf("sizes %d %d", len(a[0]), len(a[1]))
	}
	// Artists 4 and 8 are loners with little weight: no mix.
}

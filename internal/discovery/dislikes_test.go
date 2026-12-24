package discovery

import (
	"context"
	"slices"
	"testing"

	"github.com/jeansy91/fjolka/internal/textnorm"
)

func (f *fx) dislike(tracks ...int64) {
	f.t.Helper()
	for _, id := range tracks {
		f.exec(`INSERT INTO dislikes (user_id, track_id) VALUES ($1, $2)`, f.user, id)
	}
}

// sameTitle makes b the same song as a: another track with the same title.
func (f *fx) sameTitle(a, b int64, title string) {
	f.t.Helper()
	f.exec(`UPDATE tracks SET title = $3, title_key = $4 WHERE id IN ($1, $2)`, a, b, title, textnorm.Fold(title))
}

// scoreOf scores the given tracks as candidates of a radio of seed.
func (f *fx) scoreOf(seed Seed, tracks ...int64) map[int64]*cand {
	f.t.Helper()
	ctx := context.Background()
	sc, err := f.eng.resolve(ctx, f.user, seed)
	if err != nil {
		f.t.Fatal(err)
	}
	cands := map[int64]*cand{}
	for _, id := range tracks {
		cands[id] = &cand{id: id}
	}
	if err := f.eng.score(ctx, f.user, sc, Options{Range: 2}, cands); err != nil {
		f.t.Fatal(err)
	}
	return cands
}

func TestDislikedNeverInRadio(t *testing.T) {
	f := newFx(t)
	s := newScene(f)
	bad, twin := s.tr[s.similar[0]][0], s.tr[s.similar[0]][1]
	f.sameTitle(bad, twin, "Bad Song")
	f.dislike(bad, s.seedTr[0])
	f.like(s.seedTr[1])
	for _, seed := range []Seed{{KindTrack, s.seedTr[2]}, {KindArtist, s.seed}} {
		for rng := 0; rng <= MaxRange; rng++ {
			got := ids(f.radio(seed, Options{Range: rng, Limit: MaxLimit}))
			for _, id := range []int64{bad, twin, s.seedTr[0]} {
				if slices.Contains(got, id) {
					t.Errorf("%s radio, range %d: disliked track %d", seed.Kind, rng, id)
				}
			}
		}
	}
	// A radio started from the disliked song still plays it.
	if p := f.radio(Seed{KindTrack, bad}, Options{Limit: 10}); len(p) == 0 || p[0].Track.ID != bad || slices.Contains(ids(p), twin) {
		t.Errorf("radio of a disliked song: %v", ids(p))
	}
	// Another person's dislikes have no effect.
	other := f.newUser("ben")
	p, err := f.eng.Radio(context.Background(), other, Seed{KindArtist, s.seed}, Options{Limit: MaxLimit})
	if err != nil {
		t.Fatal(err)
	}
	if got := ids(p); !slices.Contains(got, bad) || !slices.Contains(got, twin) {
		t.Errorf("another person's radio lacks tracks: %v", got)
	}
}

func TestDislikesPushDownArtistAndSimilarSongs(t *testing.T) {
	f := newFx(t)
	s := newScene(f)
	a, b := s.tr[s.similar[1]], s.tr[s.similar[2]]
	f.simTrack(a[0], b[0], "lastfm", 0.5) // b[0] is similar to a disliked song
	seed := Seed{KindTrack, s.seedTr[0]}
	before := f.scoreOf(seed, a[1], b[0], b[1])
	f.dislike(a[0])
	after := f.scoreOf(seed, a[1], b[0], b[1])
	near := func(got, want float64) bool { return got > want-1e-9 && got < want+1e-9 }
	if d := before[a[1]].score - after[a[1]].score; d < 0.2 {
		t.Errorf("artist penalty lowers by %v", d)
	}
	if d := before[b[0]].score - after[b[0]].score; !near(d, dislikeSimilarPenalty*0.5) {
		t.Errorf("similar song penalty lowers by %v", d)
	}
	if !near(before[b[1]].score, after[b[1]].score) {
		t.Errorf("unrelated track changed: %v -> %v", before[b[1]].score, after[b[1]].score)
	}
	// A like of the artist makes up for the dislike.
	f.like(a[2])
	if p := f.scoreOf(seed, a[1])[a[1]].penalty; p != 0 {
		t.Errorf("penalty with net 0 = %v", p)
	}
	// The seed artist of an artist radio is not penalised.
	f.dislike(s.seedTr[1])
	if p := f.scoreOf(Seed{KindArtist, s.seed}, s.seedTr[2])[s.seedTr[2]].penalty; p != 0 {
		t.Errorf("seed artist penalty = %v", p)
	}
}

func TestDislikesLeaveStoredMixesAtOnce(t *testing.T) {
	f := newFx(t)
	s := newMixScene(f)
	ctx := context.Background()
	m := f.mixes(2)[0]
	d := f.mix(m.ID)
	bad := d.Tracks[0].Track.ID
	f.dislike(bad)
	got := f.mix(m.ID)
	if len(got.Tracks) != len(d.Tracks)-1 || got.TrackCount != m.TrackCount-1 || got.DurationMS > m.DurationMS {
		t.Errorf("after dislike: %d tracks, count %d (was %d)", len(got.Tracks), got.TrackCount, m.TrackCount)
	}
	for _, p := range got.Tracks {
		if p.Track.ID == bad {
			t.Error("disliked track still in the mix")
		}
	}
	// Taking the dislike back brings it back.
	f.exec(`DELETE FROM dislikes`)
	if n := len(f.mix(m.ID).Tracks); n != len(d.Tracks) {
		t.Errorf("after undislike: %d tracks", n)
	}
	// New mixes don't get it, nor its twin.
	twin := s.tr[s.rock[0]][0]
	if twin == bad {
		twin = s.tr[s.rock[0]][1]
	}
	f.sameTitle(bad, twin, "Bad Song")
	f.exec(`UPDATE tracks SET artist_id = (SELECT artist_id FROM tracks WHERE id = $1) WHERE id = $2`, bad, twin)
	f.dislike(bad)
	mixes, err := f.eng.RefreshMixes(ctx, f.user, 2)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range mixes {
		for _, p := range f.mix(m.ID).Tracks {
			if p.Track.ID == bad || p.Track.ID == twin {
				t.Errorf("mix %d holds a disliked song", m.ID)
			}
		}
	}
}

func TestDislikedArtistIsNotNew(t *testing.T) {
	f := newFx(t)
	s := newMixScene(f)
	f.dislike(s.tr[s.rockNear][0])
	for _, m := range f.mixes(3) {
		if m.Kind != MixDiscovery {
			continue
		}
		for _, p := range f.mix(m.ID).Tracks {
			if p.Track.Artist.ID == s.rockNear {
				t.Error("disliked artist in the discovery mix")
			}
		}
	}
	st, err := f.eng.Stations(context.Background(), f.user)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range st.Fresh {
		if x.Artist.ID == s.rockNear {
			t.Error("disliked artist offered as new")
		}
	}
}

func TestDislikesSubtractFromTaste(t *testing.T) {
	f := newFx(t)
	a := f.artist("Only Liked", "Rock", 0)
	tr := f.tracks(a, "Only Liked", 3)
	f.like(tr[0])
	f.dislike(tr[1])
	taste, err := f.eng.taste(context.Background(), f.user)
	if err != nil || len(taste) != 0 {
		t.Errorf("taste = %+v %v", taste, err)
	}
	local, artist, err := f.eng.genreListening(context.Background(), f.user)
	if err != nil || len(local) != 0 || len(artist) != 0 {
		t.Errorf("genres = %v %v %v", local, artist, err)
	}
}

func TestDislikedInThemesAndSuggestions(t *testing.T) {
	f := newFx(t)
	s := newThemeScene(f)
	d := f.createTheme("metal", "", 2)
	bad := d.Tracks[0].Track.ID
	f.dislike(bad)
	ctx := context.Background()
	got, err := f.eng.ThemeDetail(ctx, f.user, d.ID, 2, "en")
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(trackIDsOf(got), bad) || got.TrackCount != d.TrackCount-1 || len(got.Tracks) != len(d.Tracks)-1 {
		t.Errorf("stored theme still has the disliked track (%d of %d)", len(got.Tracks), len(d.Tracks))
	}
	_, snap, err := f.eng.ThemeSnapshot(ctx, f.user, d.ID, "en")
	if err != nil || slices.Contains(snap, bad) {
		t.Errorf("snapshot holds it: %v", err)
	}
	if got, err = f.eng.RefreshTheme(ctx, f.user, d.ID, 2, "en"); err != nil {
		t.Fatal(err)
	}
	f.exec(`DELETE FROM dislikes`) // the rows themselves, not the filter
	if got, err = f.eng.ThemeDetail(ctx, f.user, d.ID, 2, "en"); err != nil || slices.Contains(trackIDsOf(got), bad) {
		t.Errorf("new theme holds it: %v", err)
	}

	// Suggestions for a playlist.
	var list []int64
	list = append(list, s.tr[s.played[0]]...)
	list = append(list, s.tr[s.played[1]]...)
	first, err := f.eng.PlaylistSuggestions(ctx, f.user, list, nil, 10, 2)
	if err != nil || len(first) == 0 {
		t.Fatal(len(first), err)
	}
	gone := first[0].Track.ID
	f.dislike(gone)
	for i := range 3 {
		next, err := f.eng.PlaylistSuggestions(ctx, f.user, list, nil, MaxSuggestions, 2)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range next {
			if p.Track.ID == gone {
				t.Errorf("round %d: disliked track %d suggested", i, gone)
			}
		}
	}
}

package discovery

import (
	"context"
	"fmt"
	"math"
	"testing"
	"time"
)

func TestGenreKey(t *testing.T) {
	for _, s := range []string{"Hip-Hop", "hiphop", "Hip Hop", "Rap", "RAP"} {
		if k := genreKey(s); k != "hip hop" {
			t.Errorf("%q: %q", s, k)
		}
	}
	for s, want := range map[string]string{"Rap Rock": "rap rock", "pop rap": "pop rap", "Deutschrap": "deutschrap", " - ": ""} {
		if k := genreKey(s); k != want {
			t.Errorf("%q: %q, want %q", s, k, want)
		}
	}
}

func TestPersonOf(t *testing.T) {
	for _, c := range []struct {
		credits []int64
		want    int64
	}{{nil, 7}, {[]int64{}, 7}, {[]int64{3, 4}, 3}, {[]int64{-99, 4}, -99}} {
		if p := personOf(7, c.credits); p != c.want {
			t.Errorf("%v: %d, want %d", c.credits, p, c.want)
		}
	}
}

func TestGenreVectors(t *testing.T) {
	st := &genreStats{artists: 100, df: map[string]int{"pop": 80, "deutschrap": 2}}
	if st.idf("deutschrap") <= st.idf("pop") {
		t.Errorf("a rare genre has to say more")
	}
	// A genre only file tags know, and a library without artist genres.
	if v := st.idf("polka"); math.IsInf(v, 0) || v < st.idf("deutschrap") {
		t.Errorf("unknown genre: %v", v)
	}
	if v := (&genreStats{}).idf("rock"); v <= 0 || math.IsInf(v, 0) {
		t.Errorf("empty library: %v", v)
	}
	a := genreVector{"rock": 3, "pop": 4}.normalize()
	if math.Abs(cosine(a, a)-1) > 1e-9 || cosine(a, genreVector{"jazz": 1}) != 0 {
		t.Errorf("cosine of %v", a)
	}
	if (genreVector{}).normalize() != nil || (genreVector{"rock": 0}).normalize() != nil {
		t.Errorf("no genres have to give no vector")
	}
}

func (f *fx) genre(artist int64, source, name string, weight float64) {
	f.t.Helper()
	f.exec(`INSERT INTO artist_genres (artist_id, name, weight, source) VALUES ($1, $2, $3, $4)`, artist, name, weight, source)
}

// joint makes an artist row a joint credit of these persons.
func (f *fx) joint(artist int64, persons ...int64) {
	f.t.Helper()
	f.exec(`UPDATE artists SET credit_ids = $2 WHERE id = $1`, artist, persons)
}

// fitScene: rap artists of a playlist that are all linked strongly to a famous
// rock band and weakly to other rap artists.
type fitScene struct {
	f       *fx
	members []int64
	list    []int64 // the songs of the playlist
	famous  int64
	raps    []int64
	tr      map[int64][]int64
}

func (s *fitScene) artist(name, genre string, n int) int64 {
	a := s.f.artist(name, genre, 2000)
	s.tr[a] = s.f.tracks(a, name, n)
	return a
}

// link relates an artist to all members.
func (s *fitScene) link(a int64, score float64) {
	for _, m := range s.members {
		s.f.simArtist(m, a, "listenbrainz", score)
	}
}

func newFitScene(f *fx) *fitScene {
	s := &fitScene{f: f, tr: map[int64][]int64{}}
	for i := range 3 {
		m := s.artist(fmt.Sprintf("Member %d", i), "Hip-Hop", 10)
		s.members = append(s.members, m)
		s.list = append(s.list, s.tr[m][:6]...)
	}
	s.famous = s.artist("Famous Band", "Rock", 30)
	s.link(s.famous, 1)
	for i := range 4 {
		r := s.artist(fmt.Sprintf("Rapper %d", i), "Rap", 8)
		s.raps = append(s.raps, r)
		s.link(r, 0.3)
	}
	return s
}

// suggest returns the suggested songs by artist, and the artists in the order
// of their first song.
func (s *fitScene) suggest(rng int) (map[int64]int, []int64) {
	s.f.t.Helper()
	got, err := s.f.eng.PlaylistSuggestions(context.Background(), s.f.user, s.list, nil, 60, rng)
	if err != nil {
		s.f.t.Fatal(err)
	}
	n := map[int64]int{}
	var order []int64
	for _, p := range got {
		if n[p.Track.Artist.ID] == 0 {
			order = append(order, p.Track.Artist.ID)
		}
		n[p.Track.Artist.ID]++
	}
	return n, order
}

// similarTo returns the similar artists a playlist of the members gets.
func (s *fitScene) similarTo(rng int, members ...int64) map[int64]float64 {
	t := s.f.t
	t.Helper()
	ctx := context.Background()
	var list []tasteArtist
	for _, m := range members {
		list = append(list, tasteArtist{id: m, weight: 1})
	}
	fit, err := s.f.eng.newFitter(ctx, list)
	if err != nil {
		t.Fatal(err)
	}
	edges, err := s.f.eng.artistEdges(ctx, fit.memberRows())
	if err != nil {
		t.Fatal(err)
	}
	similar, _, err := fit.similar(ctx, edges, rng)
	if err != nil {
		t.Fatal(err)
	}
	out := map[int64]float64{}
	for _, x := range similar {
		out[x.group] = x.sim
	}
	return out
}

func TestSuggestionsFitThePlaylist(t *testing.T) {
	f := newFx(t)
	s := newFitScene(f)
	// A related song and the genre fallback must not bring the band in either.
	f.simTrack(s.list[0], s.tr[s.famous][0], "lastfm", 1)
	for rng := 0; rng <= 2; rng++ {
		n, _ := s.suggest(rng)
		if n[s.famous] != 0 {
			t.Errorf("range %d: %d songs of the rock band", rng, n[s.famous])
		}
		for _, r := range s.raps {
			if n[r] == 0 {
				t.Errorf("range %d: nothing of rapper %d", rng, r)
			}
		}
		// Songs of the members themselves stay.
		if n[s.members[0]] == 0 {
			t.Errorf("range %d: no songs of a member", rng)
		}
	}
}

func TestMusicBrainzGenresWinOverNFO(t *testing.T) {
	f := newFx(t)
	s := newFitScene(f)
	for _, m := range s.members {
		f.genre(m, "musicbrainz", "hip-hop", 1)
		f.genre(m, "nfo", "rock", 1)
	}
	f.genre(s.famous, "musicbrainz", "rock", 1)
	f.genre(s.famous, "nfo", "hip hop", 1)
	good := s.raps[0]
	f.genre(good, "lastfm", "hiphop", 1)
	f.genre(good, "nfo", "rock", 1)
	nfoOnly := s.raps[1]
	f.genre(nfoOnly, "nfo", "schlager", 1) // still better than the tags
	got := s.similarTo(2, s.members...)
	if _, ok := got[s.famous]; ok {
		t.Errorf("the NFO genres let the rock band in")
	}
	if got[good] != 1 {
		t.Errorf("fitting rapper: %v", got[good])
	}
	if _, ok := got[nfoOnly]; ok {
		t.Errorf("NFO genres didn't count without others")
	}
}

func TestJointCreditsCountOnce(t *testing.T) {
	f := newFx(t)
	s := newFitScene(f)
	big := s.artist("Big", "Rap", 20)
	s.link(big, 0.5)
	rows := []int64{big}
	for i := range 6 {
		r := s.artist(fmt.Sprintf("Big feat. Guest %d", i), "Rap", 20)
		f.joint(r, big, -int64(i)-1)
		s.link(r, 0.5)
		rows = append(rows, r)
	}
	// One person, as close as its best row, not the sum of them.
	got := s.similarTo(2, s.members...)
	if len(got) != 5 || got[big] != 1 { // big, the four rappers, no band
		t.Errorf("similar artists %v", got)
	}
	n, _ := s.suggest(2)
	total := 0
	for _, r := range rows {
		total += n[r]
	}
	if total == 0 || total > mixNeighbourRows {
		t.Errorf("%d songs of one person", total)
	}
}

// Joint credits of a member are its own songs, also where its own row has no
// relations, and of an artist without a row.
func TestJointCreditsOfMembers(t *testing.T) {
	f := newFx(t)
	s := newFitScene(f)
	duo := s.artist("Member 0 & Friend", "Rap", 8)
	f.joint(duo, s.members[0], -5)
	s.link(duo, 1)
	if got := s.similarTo(2, s.members...); got[duo] != 0 || got[s.members[0]] != 0 {
		t.Errorf("a member is similar to itself: %v", got)
	}
	n, _ := s.suggest(2)
	if n[duo] == 0 {
		t.Errorf("no song of the joint credit")
	}

	// A playlist of a joint credit without a row for its first artist.
	x := s.artist("X feat. Y", "Rap", 8)
	y := s.artist("X feat. Z", "Rap", 8)
	f.joint(x, -77, -78)
	f.joint(y, -77, -79)
	f.simArtist(x, y, "listenbrainz", 1)
	f.simArtist(x, s.raps[0], "listenbrainz", 0.5)
	got := s.similarTo(2, x)
	if len(got) != 1 || got[s.raps[0]] != 1 {
		t.Errorf("similar to a joint credit: %v", got)
	}
}

func TestSuggestionsWithoutAnyGenres(t *testing.T) {
	f := newFx(t)
	s := newFitScene(f)
	f.exec(`UPDATE albums SET genre = NULL`)
	n, _ := s.suggest(2)
	if n[s.famous] == 0 || n[s.raps[0]] == 0 {
		t.Errorf("suggestions without genres: %v", n)
	}
	// Only the playlist has none: nothing can be judged.
	f.genre(s.famous, "musicbrainz", "rock", 1)
	if got := s.similarTo(0, s.members...); got[s.famous] != 1 {
		t.Errorf("empty profile: %v", got)
	}
}

func TestArtistWithoutGenresRanksBehind(t *testing.T) {
	f := newFx(t)
	s := newFitScene(f)
	blank := s.artist("Blank", "", 8)
	s.link(blank, 0.3) // as close as the rappers
	got := s.similarTo(0, s.members...)
	if math.Abs(got[blank]-unknownFit) > 1e-9 || got[s.raps[0]] != 1 {
		t.Errorf("similar artists %v", got)
	}
	if n, _ := s.suggest(2); n[blank] == 0 {
		t.Errorf("the artist without genres is gone")
	}
}

func TestMixedPlaylistGetsBoth(t *testing.T) {
	f := newFx(t)
	s := newFitScene(f)
	rocker := s.artist("Member Rock", "Rock", 10)
	s.list = append(s.list, s.tr[rocker][:6]...)
	f.simArtist(rocker, s.famous, "listenbrainz", 1)
	n, _ := s.suggest(2)
	if n[s.famous] == 0 || n[s.raps[0]] == 0 {
		t.Errorf("mixed playlist: %v", n)
	}
}

func TestFartherRangesAreLooser(t *testing.T) {
	f := newFx(t)
	s := newFitScene(f)
	// Fits about 0.22: too little near the favourites, enough far out.
	far := s.artist("Crossover", "", 8)
	f.genre(far, "musicbrainz", "rock", 1)
	f.genre(far, "musicbrainz", "hip hop", 0.35)
	for _, m := range append([]int64{s.famous}, s.members...) {
		f.genre(m, "musicbrainz", map[bool]string{true: "rock", false: "hip hop"}[m == s.famous], 1)
	}
	s.link(far, 0.5)
	for rng := 0; rng <= MaxRange; rng++ {
		_, ok := s.similarTo(rng, s.members...)[far]
		if ok != (rng >= 3) {
			t.Errorf("range %d: included %v", rng, ok)
		}
	}
}

// The profile of a very diverse playlist is spread out: an artist with the
// genre of one member has a cosine of about 0.22 only, and still fits.
func TestDiversePlaylistGetsSimilarArtists(t *testing.T) {
	f := newFx(t)
	s := &fitScene{f: f, tr: map[int64][]int64{}}
	for i := range 20 {
		m := s.artist(fmt.Sprintf("Member %d", i), fmt.Sprintf("Genre%d", i), 2)
		s.members = append(s.members, m)
		s.list = append(s.list, s.tr[m]...)
	}
	shared := s.artist("Shared", "Genre3", 8)
	blank := s.artist("Blank", "", 8)
	foreign := s.artist("Foreign", "Polka", 8)
	for _, a := range []int64{shared, blank, foreign} {
		s.link(a, 0.5)
	}
	for rng := 0; rng <= MaxRange; rng++ {
		got := s.similarTo(rng, s.members...)
		if got[shared] != 1 || math.Abs(got[blank]-unknownFit) > 1e-9 {
			t.Errorf("range %d: shared %v, without genres %v", rng, got[shared], got[blank])
		}
		if _, ok := got[foreign]; ok {
			t.Errorf("range %d: the foreign genre is in", rng)
		}
	}
	if n, _ := s.suggest(2); n[shared] == 0 || n[foreign] != 0 {
		t.Errorf("suggestions %v", n)
	}
}

// The daily mix is gated, the discovery mix takes what is related as before.
func TestMixesAndTheFit(t *testing.T) {
	f := newFx(t)
	s := newFitScene(f)
	f.eng.SetClock(time.Now)
	for _, a := range s.members {
		for _, b := range s.members {
			if a < b {
				f.simArtist(a, b, "lastfm", 1)
			}
		}
		for _, id := range s.tr[a] {
			f.play(id, "1 day", false, "")
		}
	}
	f.simTrack(s.list[0], s.tr[s.famous][0], "lastfm", 1)
	var daily, disc int
	for _, m := range f.mixes(2) {
		for _, p := range f.mix(m.ID).Tracks {
			famous := p.Track.Artist.ID == s.famous
			if m.Kind == MixDiscovery {
				if famous {
					disc++
				}
			} else {
				daily++
				if famous {
					t.Errorf("rock band in the daily mix")
				}
			}
		}
	}
	if daily == 0 || disc == 0 {
		t.Errorf("daily %d tracks, rock band in the discovery mix %d times", daily, disc)
	}
}

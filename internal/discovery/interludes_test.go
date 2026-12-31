package discovery

import (
	"context"
	"fmt"
	"slices"
	"testing"
)

func TestIsInterlude(t *testing.T) {
	sec := func(s int) int { return s * 1000 }
	for _, c := range []struct {
		title     string
		dur, med  int // seconds
		tracks    int
		classical bool
		want      bool
	}{
		{"Intro", 18, 200, 12, false, true},
		{"Intro", 101, 200, 12, false, true},
		{"The Intro", 40, 0, 0, false, true},
		{"Intro", 0, 200, 12, false, true},
		{"Interlude II", 60, 200, 12, false, true},
		{"Skit #2", 45, 200, 12, false, true},
		{"Paul (Skit)", 11, 200, 12, false, true},
		{"School Spirit Skit 1", 78, 200, 12, false, true},
		{"Interlude - Speaker Phone", 54, 200, 12, false, true},
		{"Interlude: Dad Was Mad", 50, 200, 12, false, true},
		{"Lolo (Intro)", 70, 0, 0, false, true},
		{"Arlen Griffey (Prelude)", 58, 200, 12, false, true},
		{"Prelude", 57, 262, 12, false, true},
		{"Zwischenspiel", 90, 200, 12, false, true},
		{"Entr'acte", 90, 200, 12, false, true},
		{"Épilogue", 90, 200, 12, false, true},
		{"Foreword", 13, 178, 12, false, true},
		{"742617000027", 36, 173, 12, false, true},
		{"Curtains Close", 61, 278, 12, false, true},

		{"Intro", 323, 250, 12, false, false}, // M83
		{"For Free? (Interlude)", 131, 230, 16, false, false},
		{"Buried Alive Interlude", 148, 250, 19, false, false},
		{"24 Preludes, Op. 28: No. 7 in A Major", 45, 100, 24, false, false},
		{"Prelude", 90, 200, 12, true, false},
		{"Prelude and Fugue No. 1 in C Major, BWV 846", 110, 130, 48, false, false},
		{"Hasche-Mann", 28, 126, 13, true, false},
		{"The Kill", 23, 64, 28, false, false},                  // Napalm Death
		{"I Wanna Be a Bear", 42, 98, 15, false, false},         // Descendents
		{"Field Day for the Sundays", 28, 83, 21, false, false}, // Wire
		{"Five Little Pumpkins", 30, 77, 20, false, false},      // Raffi
		{"Polythene Pam", 72, 165, 17, false, false},
		{"Short One", 40, 200, 2, false, false}, // a single
		{"Introspection", 60, 100, 12, false, false},
		{"Preludes", 100, 200, 12, false, false},
		{"Song (Intro)", 0, 200, 12, false, false},
		{"Unknown Length", 0, 200, 12, false, false},
	} {
		if got := isInterlude(c.title, sec(c.dur), sec(c.med), c.tracks, c.classical); got != c.want {
			t.Errorf("%q %d s (median %d, %d tracks, classical %v): %v", c.title, c.dur, c.med, c.tracks, c.classical, got)
		}
	}
}

func TestIsClassicalGenre(t *testing.T) {
	for genre, want := range map[string]bool{
		"Classical": true, "Klassik": true, "Klassische Musik": true, "Baroque": true, "Barock": true,
		"Opera": true, "Oper": true, "Orchestral": true, "Kammermusik": true, "Chamber Music": true,
		"Modern Classical; Piano": true,
		"":                        false, "Classic Rock": false, "Neo-Classical Metal": false, "Chamber Pop": false,
		"Classical Crossover": false, "Rock Opera": false, "Hip Hop": false,
	} {
		if got := isClassicalGenre(genre); got != want {
			t.Errorf("%q: %v", genre, got)
		}
	}
}

// retitle gives a track a title and a length in seconds.
func (f *fx) retitle(id int64, title string, seconds int) {
	f.t.Helper()
	f.exec(`UPDATE tracks SET title = $2, duration_ms = $3 WHERE id = $1`, id, title, seconds*1000)
}

// addInterludes turns the first three of the tracks into an intro, a skit and
// an unnamed short piece, and returns those.
func (f *fx) addInterludes(tr []int64) []int64 {
	f.t.Helper()
	f.retitle(tr[0], "Intro", 20)
	f.retitle(tr[1], "Phone Call (Skit)", 30)
	f.retitle(tr[2], "Foreword", 36)
	return tr[:3]
}

func TestInterludesQuery(t *testing.T) {
	f := newFx(t)
	mk := func(name, genre string) []int64 {
		tr := f.tracks(f.artist(name, genre, 2000), name, 6)
		f.exec(`UPDATE tracks SET duration_ms = 200000 WHERE id = ANY($1)`, tr)
		f.retitle(tr[0], "Prelude", 57)
		f.retitle(tr[1], "Foreword", 20)
		return tr
	}
	rock := mk("Rock", "Rock")
	album := mk("By Album", "Classical")
	track := mk("By Track", "Rock")
	f.exec(`UPDATE tracks SET genre = 'Baroque' WHERE id = ANY($1)`, track)
	tagged, weak := mk("By Artist", ""), mk("Weak", "")
	for a, w := range map[int64]float64{tagged[0]: 0.5, weak[0]: 0.4} {
		f.exec(`INSERT INTO artist_genres (artist_id, name, weight, source)
		        SELECT artist_id, 'classical', $2, 'lastfm' FROM tracks WHERE id = $1`, a, w)
	}
	var all []int64
	for _, l := range [][]int64{rock, album, track, tagged, weak} {
		all = append(all, l...)
	}
	got, err := f.eng.interludes(context.Background(), all)
	if err != nil {
		t.Fatal(err)
	}
	want := map[int64]bool{rock[0]: true, rock[1]: true, weak[0]: true, weak[1]: true}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("interludes %v, want %v", got, want)
	}
}

func TestMixesLeaveOutInterludes(t *testing.T) {
	f := newFx(t)
	s := newMixScene(f)
	f.exec(`UPDATE tracks SET duration_ms = 200000`)
	skip := map[int64]bool{}
	for _, tr := range s.tr {
		for _, id := range f.addInterludes(tr) {
			skip[id] = true
		}
	}
	// Short songs among short songs and classical preludes stay.
	punk, punkNear, classical := s.rock[1], s.rockNear, s.jazz[1]
	for _, a := range []int64{punk, punkNear} {
		for i, id := range s.tr[a] {
			f.retitle(id, fmt.Sprintf("Punk %d %d", a, i), 40)
			delete(skip, id)
		}
	}
	for _, id := range s.tr[classical] {
		f.retitle(id, "Prelude", 57)
		f.exec(`UPDATE tracks SET genre = 'Classical' WHERE id = $1`, id)
		delete(skip, id)
	}
	liked := s.tr[s.rock[0]][0]
	f.like(liked)
	delete(skip, liked)
	// Loaded albums that start with an intro, as most albums do.
	for i := range 3 {
		_, tr := f.fetched(fmt.Sprintf("Fetched %d", i), "Pop", "Rock 0", 5)
		for n, id := range tr {
			f.exec(`UPDATE tracks SET track_no = $2, duration_ms = 200000 WHERE id = $1`, id, n+1)
		}
		f.retitle(tr[0], "Intro", 20)
		skip[tr[0]] = true
	}

	found := map[int64]bool{}
	artists := map[string]map[int64]bool{MixDaily: {}, MixDiscovery: {}}
	fetched := 0
	for _, m := range f.mixes(2) {
		for _, p := range f.mix(m.ID).Tracks {
			if skip[p.Track.ID] {
				t.Errorf("%s mix has %q of %s", m.Kind, p.Track.Title, p.Track.Artist.Name)
			}
			found[p.Track.ID] = true
			artists[m.Kind][p.Track.Artist.ID] = true
			if p.Reason.Code == ReasonFetched {
				fetched++
			}
		}
	}
	if !found[liked] {
		t.Error("the liked intro is missing")
	}
	if !artists[MixDaily][punk] || !artists[MixDaily][classical] || !artists[MixDiscovery][punkNear] {
		t.Errorf("short songs or preludes are missing: %v", artists)
	}
	if fetched == 0 {
		t.Error("no fetched track in the mixes")
	}
}

func TestRadiosAndSuggestionsLeaveOutInterludes(t *testing.T) {
	f := newFx(t)
	s := newScene(f)
	f.exec(`UPDATE tracks SET duration_ms = 200000`)
	skip := map[int64]bool{}
	for _, tr := range append([][]int64{s.seedTr}, s.tr[s.similar[0]], s.tr[s.similar[1]], s.tr[s.similar[2]], s.tr[s.similar[3]], s.tr[s.similar[4]]) {
		for _, id := range f.addInterludes(tr) {
			skip[id] = true
		}
	}
	liked := s.tr[s.similar[0]][0]
	f.like(liked)
	delete(skip, liked)

	check := func(name string, picks []Pick) {
		t.Helper()
		found := false
		for _, p := range picks {
			if skip[p.Track.ID] {
				t.Errorf("%s has %q of %s", name, p.Track.Title, p.Track.Artist.Name)
			}
			found = found || p.Track.ID == liked
		}
		if !found {
			t.Errorf("%s: the liked intro is missing", name)
		}
	}
	check("artist radio", f.radio(Seed{Kind: KindArtist, ID: s.seed}, Options{Limit: MaxLimit}))
	check("song radio", f.radio(Seed{Kind: KindTrack, ID: s.seedTr[4]}, Options{Limit: MaxLimit}))

	// The song a radio starts from is played even if it is an intro.
	intro := s.seedTr[0]
	p := f.radio(Seed{Kind: KindTrack, ID: intro}, Options{Limit: MaxLimit})
	if len(p) < 2 || p[0].Track.ID != intro {
		t.Fatalf("radio of an intro: %v", ids(p))
	}
	check("radio of an intro", p[1:])

	got, err := f.eng.PlaylistSuggestions(context.Background(), f.user, s.seedTr[3:6], nil, MaxSuggestions, 2)
	if err != nil {
		t.Fatal(err)
	}
	check("playlist suggestions", got)
}

func TestThemeLeavesOutInterludes(t *testing.T) {
	f := newFx(t)
	skip := map[int64]bool{}
	var liked int64
	var punk []int64
	for i := range 10 {
		name := fmt.Sprintf("Metal %d", i)
		tr := f.tracks(f.artist(name, "Metal", 1990), name, 5)
		f.exec(`UPDATE tracks SET duration_ms = 200000 WHERE id = ANY($1)`, tr)
		switch i {
		case 0: // short songs only
			f.exec(`UPDATE tracks SET duration_ms = 40000 WHERE id = ANY($1)`, tr)
			punk = tr
		default:
			f.retitle(tr[0], "Intro", 20)
			f.retitle(tr[1], "Foreword", 36)
			skip[tr[0]], skip[tr[1]] = true, true
			if i == 2 { // one played (known pool), liked
				liked = tr[0]
				f.like(liked)
				delete(skip, liked)
			}
			if i < 6 { // some are in the known pool, the rest in the other
				f.plays(tr[0], 2)
				f.plays(tr[1], 2)
			}
		}
	}
	var preludes []int64
	for i := range 3 {
		name := fmt.Sprintf("Composer %d", i)
		tr := f.tracks(f.artist(name, "Classical", 1990), name, 5)
		for _, id := range tr {
			f.retitle(id, "Prelude", 57)
		}
		preludes = append(preludes, tr...)
	}
	f.albumCounts()

	d := f.createTheme("Metal", "", 2)
	got := map[int64]bool{}
	for _, p := range d.Tracks {
		if skip[p.Track.ID] {
			t.Errorf("theme has %q of %s", p.Track.Title, p.Track.Artist.Name)
		}
		got[p.Track.ID] = true
	}
	if !got[liked] {
		t.Error("the liked intro is missing")
	}
	if !slices.ContainsFunc(punk, func(id int64) bool { return got[id] }) {
		t.Error("the short songs are missing")
	}
	if n := len(f.createTheme("Classical", "", 2).Tracks); n < len(preludes)*3/4 {
		t.Errorf("%d of %d preludes in the theme", n, len(preludes))
	}
}

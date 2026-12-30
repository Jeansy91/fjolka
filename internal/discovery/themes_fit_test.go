package discovery

import (
	"context"
	"fmt"
	"slices"
	"testing"
)

func TestGenreQuality(t *testing.T) {
	for _, tc := range []struct {
		theme, genre string
		want         float64
	}{
		{"metal", "folk metal", 1},
		{"folk", "folk metal", weakQuality},
		{"metal", "metalcore", 1},
		{"metal", "heavy metal music", 1},
		{"metal", "rap metal", 1},
		{"hiphop", "rap metal", weakQuality},
		{"rock", "rap rock", 1},
		{"hiphop", "rapcore", weakQuality},
		{"metal", "rapcore", 1},
		{"hiphop", "trapstep", weakQuality},
		{"soul", "soulcore", weakQuality},
		{"pop", "popcore", weakQuality},
		{"folk", "folktronica", weakQuality},
		{"blues", "blues rock", weakQuality},
		{"rock", "blues rock", 1},
		{"rock", "rock and roll", 1},
		{"rock", "pop rock", weakQuality},
		{"pop", "pop rock", 1},
		{"rock", "rocksteady", 1}, // excluded by the theme, not a matter of quality
		{"jazz", "jazz fusion", 1},
		{"jazz", "new jack swing", weakQuality},
		{"punk", "punk rock", 1},
		{"indie", "alternative", 1},
		{"indie", "alternative music", 1},
		{"indie", "alternative rock", 1},
		{"indie", "alternative metal", 0},
		{"electronic", "electronic dance music", 1},
		{"electronic", "electronicore", 0},
		{"electronic", "electropop", 0},
		{"electronic", "electro", 1},
		{"classical", "klassiker", 0},
		{"ambient", "ambient black metal", 1}, // any match counts for these
		{"kinderlieder", "kinder pop", 1},
	} {
		d, ok := themeByKey(tc.theme)
		if !ok {
			t.Fatalf("no theme %q", tc.theme)
		}
		th := themeFromDef(d, d.EN)
		if got := th.quality(th.Terms, words(tc.genre)); got != tc.want {
			t.Errorf("%s: quality of %q = %v, want %v", tc.theme, tc.genre, got, tc.want)
		}
	}
	// A typed theme is a niche: any match counts fully.
	if th := freeTheme("viking"); th.quality(th.Terms, words("viking metal")) != 1 {
		t.Error("free theme: modifier is weak")
	}
	punk, _ := themeByKey("punk")
	for _, g := range []string{"happy hardcore", "hardcore techno", "hardcore hip hop"} {
		if !anyMatches(themeFromDef(punk, "").Exclude, words(g)) {
			t.Errorf("punk does not exclude %q", g)
		}
	}
}

func TestArtistProfile(t *testing.T) {
	v := &vocab{}
	add := func(id int64, genres ...string) {
		w := make([]float64, len(genres))
		for i := range w {
			w[i] = 1
		}
		v.addArtist(id, 1, genres, w)
	}
	const flat, metal, mostlyRock, thrash, house, unknown, folkMetal, rare = 1, 2, 3, 4, 5, 6, 7, 8
	add(flat, "metal", "pop", "jazz", "hip hop", "classical", "folk", "country", "reggae", "soul", "latin")
	add(metal, "heavy metal", "thrash metal", "rock")
	add(mostlyRock, "rock", "hard rock", "blues rock", "classic rock", "metal")
	add(thrash, "heavy metal")
	add(house, "house")
	add(unknown, "dream gaze")
	add(folkMetal, "folk metal")
	v.addArtist(rare, 1, []string{"metal"}, []float64{0.1})

	score := func(query string, id int64) (float64, bool) {
		a, known := v.match(resolveTheme(query)).artists[id]
		return a.score, known
	}
	for _, q := range []string{"metal", "pop", "jazz"} {
		if s, _ := score(q, flat); s*artistFitShare >= minThemeFit {
			t.Errorf("an artist of ten genres passes %s with %v", q, s)
		}
	}
	if s, _ := score("metal", metal); s != 1 {
		t.Errorf("metal artist: %v", s)
	}
	if s, _ := score("metal", mostlyRock); s*artistFitShare >= minThemeFit {
		t.Errorf("a rock artist passes metal with %v", s)
	}
	// Weak: enough to fill up, not enough to be preferred.
	if s, _ := score("folk", folkMetal); s != weakQuality {
		t.Errorf("folk metal for folk: %v", s)
	}
	if s, _ := score("metal", rare); s*artistFitShare >= minThemeFit {
		t.Errorf("a rare tag is enough: %v", s)
	}
	// Related genres say nothing about a theme, foreign ones speak against it.
	for _, tc := range []struct {
		query string
		id    int64
		known bool
	}{
		{"thrash metal", thrash, false}, // the same family, metal
		{"techno", house, false},        // electronic
		{"metal", house, true},          // foreign
		{"metal", unknown, false},       // no theme knows it
	} {
		if s, known := score(tc.query, tc.id); s != 0 || known != tc.known {
			t.Errorf("%s for artist %d: %v, known %v", tc.query, tc.id, s, known)
		}
	}
}

func TestPickThemeTracksPrefersFittingTracks(t *testing.T) {
	mk := func(id, artist int64, fit float64) *tcand {
		return &tcand{cand: &cand{id: id, artistID: artist}, albumID: id, theme: fit}
	}
	// The weak and the demoted track lead their pool.
	known := []*tcand{mk(1, 1, minThemeFit), mk(2, 2, 1)}
	known[1].demoted = true
	var disc []*tcand
	for i := range 6 {
		disc = append(disc, mk(int64(10+i), 10, 1)) // one artist: the caps are relaxed first
	}
	got := pickThemeTracks(known, disc, 2, 2, 6)
	if len(got.known) != 0 || len(got.disc) != 6 {
		t.Errorf("fitting tracks remain: %d known, %d disc", len(got.known), len(got.disc))
	}
	if got = pickThemeTracks(known, disc[:3], 2, 2, 5); got.len() != 5 || len(got.known) != 2 {
		t.Errorf("the others fill up: %d known, %d tracks", len(got.known), got.len())
	}
}

func TestPickThemeTracksFillsOnlyToTheFillSize(t *testing.T) {
	mk := func(from, n int, fit float64) []*tcand {
		var out []*tcand
		for i := range n {
			id := int64(from + i)
			out = append(out, &tcand{cand: &cand{id: id, artistID: id}, albumID: id, theme: fit})
		}
		return out
	}
	count := func(p themePicked) (fitting int) {
		for _, c := range slices.Concat(p.known, p.disc) {
			if c.theme >= goodThemeFit {
				fitting++
			}
		}
		return fitting
	}
	// Few fit: the others fill up to themeFillSize, from both pools.
	known := append(mk(1, 3, 1), mk(100, 40, minThemeFit)...)
	disc := append(mk(200, 2, 1), mk(300, 40, minThemeFit)...)
	got := pickThemeTracks(known, disc, 20, 30, themeSize)
	if got.len() != themeFillSize || count(got) != 5 || len(got.disc) < 10 {
		t.Errorf("few fitting: %d tracks, %d fitting, %d never played", got.len(), count(got), len(got.disc))
	}
	// Enough fit: nothing else.
	for _, n := range []int{themeFillSize, 40} {
		got = pickThemeTracks(append(mk(1, n, 1), mk(100, 40, minThemeFit)...), mk(300, 40, minThemeFit), 20, 30, themeSize)
		if got.len() != n || count(got) != n {
			t.Errorf("%d fitting: %d tracks, %d fitting", n, got.len(), count(got))
		}
	}
}

// artistGenres gives an artist genres of weight 1, as an NFO file does.
func (f *fx) artistGenres(artist int64, genres ...string) {
	f.t.Helper()
	for _, g := range genres {
		f.exec(`INSERT INTO artist_genres (artist_id, name, weight, source) VALUES ($1, $2, 1, 'musicbrainz')`, artist, g)
	}
}

// genreArtists makes n artists with three tracks of the genre each.
func (f *fx) genreArtists(genre string, n int) {
	f.t.Helper()
	for i := range n {
		name := fmt.Sprintf("%s artist %02d", genre, i)
		f.tracks(f.artist(name, genre, 1990), name, 3)
	}
}

func TestThemeLeavesOutArtistsOfManyGenres(t *testing.T) {
	f := newFx(t)
	flat := f.artist("Everything", "", 1990)
	ids := f.tracks(flat, "Everything", 3)
	f.artistGenres(flat, "metal", "pop", "jazz", "hip hop", "classical", "folk", "country", "reggae", "soul", "latin")
	for _, g := range []string{"Metal", "Pop", "Jazz"} {
		f.genreArtists(g, 3)
	}
	f.plays(ids[0], 30)
	for _, q := range []string{"metal", "pop", "jazz"} {
		d := f.createTheme(q, "", 2)
		if len(d.Tracks) != 9 || slices.ContainsFunc(trackIDsOf(d), func(id int64) bool { return slices.Contains(ids, id) }) {
			t.Errorf("%s: %d tracks", q, len(d.Tracks))
		}
	}
}

func TestThemeFitComesBeforeTaste(t *testing.T) {
	f := newFx(t)
	// A favourite whose files say Metal but who is a pop artist.
	fav := f.artist("Favourite", "Metal", 1990)
	ids := f.tracks(fav, "Favourite", 3)
	f.artistGenres(fav, "pop")
	for _, id := range ids {
		f.plays(id, 30)
		f.like(id)
	}
	f.genreArtists("Metal", 20)
	d := f.createTheme("metal", "", 2)
	if len(d.Tracks) != themeSize || slices.ContainsFunc(trackIDsOf(d), func(id int64) bool { return slices.Contains(ids, id) }) {
		t.Errorf("the marginal favourite is in a theme of %d fitting tracks", len(d.Tracks))
	}
	// Without enough fitting tracks it fills up.
	f.exec(`UPDATE albums SET genre = 'Polka' WHERE title LIKE 'Metal artist%'`)
	if d = f.createTheme("metal", "few", 2); len(d.Tracks) != 3 {
		t.Errorf("only the favourite is left: %d tracks", len(d.Tracks))
	}
}

func TestThemeArtistAgainstCrudeTag(t *testing.T) {
	f := newFx(t)
	a := f.artist("Clear Metal", "Rock", 1990)
	rock := f.tracks(a, "Clear Metal", 2)
	f.artistGenres(a, "heavy metal", "thrash metal")
	b := f.artist("Mistagged", "Pop", 1990)
	pop := f.tracks(b, "Mistagged", 2)
	f.artistGenres(b, "metal")
	d := f.createTheme("metal", "", 2)
	got := trackIDsOf(d)
	slices.Sort(got)
	if !slices.Equal(got, append(rock, pop...)) {
		t.Errorf("tracks %v", got)
	}
	for _, p := range d.Tracks {
		if p.Reason.Code == ReasonGenre && p.Reason.Genre != "Heavy Metal" && p.Reason.Genre != "Metal" {
			t.Errorf("reason %+v", p.Reason)
		}
	}
}

func TestForYouSharesArtists(t *testing.T) {
	f := newFx(t)
	genres := []string{"Metal", "Pop", "Jazz", "Country"}
	for _, g := range genres {
		f.genreArtists(g, 25)
	}
	// A favourite with an album in each genre.
	fav := f.artist("Chameleon", genres[0], 1990)
	for i, g := range genres {
		ids := f.tracks(fav, "Chameleon "+g, 3)
		if i > 0 {
			f.exec(`WITH al AS (INSERT INTO albums (title, artist_id, album_key, sort_key, search_key, genre)
			                    VALUES ($2, $1, $2, $2, $2, $2) RETURNING id)
			        UPDATE tracks SET album_id = al.id FROM al WHERE tracks.id = ANY($3)`, fav, g, ids)
		}
		for _, id := range ids {
			f.plays(id, 20)
		}
	}
	f.albumCounts()
	ctx := context.Background()
	list, err := f.eng.Themes(ctx, f.user, 2, "en")
	if err != nil || len(list.ForYou) != len(genres) {
		t.Fatalf("%d ready-made playlists: %v", len(list.ForYou), err)
	}
	has := func(d ThemeDetail, err error) bool {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(d.Tracks, func(p Pick) bool { return p.Track.Artist.ID == fav })
	}
	var with []int64
	for _, th := range list.ForYou {
		if has(f.eng.ThemeDetail(ctx, f.user, th.ID, 2, "en")) {
			with = append(with, th.ID)
		}
	}
	if len(with) != maxArtistThemes {
		t.Errorf("the favourite is in %d playlists", len(with))
	}
	// "Mix anew" of one playlist knows what the others hold.
	for _, th := range list.ForYou {
		if got, want := has(f.eng.RefreshTheme(ctx, f.user, th.ID, 2, "en")), slices.Contains(with, th.ID); got != want {
			t.Errorf("%s mixed anew: favourite %v, want %v", th.Name, got, want)
		}
	}
}

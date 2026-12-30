package discovery

import (
	"reflect"
	"strings"
	"testing"
)

func TestWordsUnifySpellings(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"Hip-Hop", "hip hop"},
		{"hip hop", "hip hop"},
		{"HipHop", "hip hop"},
		{"R&B", "r and b"},
		{"r & b", "r and b"},
		{"RnB", "r and b"},
		{"Drum & Bass", "drum and bass"},
		{"drum n bass", "drum and bass"},
		{"DnB", "drum and bass"},
		{"Lo-Fi", "lo fi"},
		{"K-Pop", "k pop"},
		{"Children's songs", "childrens songs"},
		{"Kinderlieder", "kinderlieder"},
		{"Hörspiel", "horspiel"},
		{"Rock 'n' Roll", "rock and roll"},
	} {
		got := strings.Join(words(tc.in), " ")
		if got != tc.want {
			t.Errorf("words(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestSplitGenres(t *testing.T) {
	got := splitGenres("Metal; Thrash Metal,Hip-Hop/Rap | Drum & Bass\x00R&B ;;")
	want := []string{"metal", "thrash metal", "hip-hop", "rap", "drum & bass", "r&b"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestTermMatching(t *testing.T) {
	for _, tc := range []struct {
		term, genre string
		want        bool
	}{
		{"metal", "death metal", true},
		{"metal", "nu metal", true},
		{"metal", "metalcore", true},
		{"metal", "Heavy Metal", true},
		{"metal", "gunmetal", false}, // whole words from their start
		{"rap", "trap", false},
		{"rap", "rap", true},
		{"rap", "rap rock", true},
		{"hip hop", "Hip-Hop", true},
		{"hiphop", "hip hop", true},
		{"hip hop", "hip", false},
		{"drum and bass", "Drum & Bass", true},
		{"drum and bass", "drum", false},
		{"pop", "k-pop", true},
		{"ska$", "ska punk", true},
		{"ska$", "skate punk", false},
		{"kinder", "Kinderlieder", true},
		{"kinder", "Kindermusik", true},
		{"children", "children's music", true},
		{"neue deutsche welle", "NDW / Neue Deutsche Welle", true},
		{"rock", "krautrock", false},
		{"rock", "hard rock", true},
	} {
		tm, ok := newTerm(tc.term)
		if !ok {
			t.Fatalf("term %q does not parse", tc.term)
		}
		if got := tm.matches(words(tc.genre)); got != tc.want {
			t.Errorf("term %q on %q = %v, want %v", tc.term, tc.genre, got, tc.want)
		}
	}
}

func TestCatalogueIsConsistent(t *testing.T) {
	keys := map[string]bool{}
	names := map[string]string{}
	for _, d := range themeCatalog {
		if d.Key == "" || keys[d.Key] || d.DE == "" || d.EN == "" {
			t.Errorf("bad entry %q", d.Key)
		}
		keys[d.Key] = true
		if len(d.Terms) == 0 && d.YearFrom == 0 || len(newTerms(d.Terms)) != len(d.Terms) || len(newTerms(d.TitleWords)) != len(d.TitleWords) {
			t.Errorf("%s: terms do not parse", d.Key)
		}
		for _, s := range append([]string{d.DE, d.EN}, d.Aliases...) {
			k := strings.Join(words(s), " ")
			if other, ok := names[k]; ok && other != d.Key {
				t.Errorf("%q names both %s and %s", s, other, d.Key)
			}
			names[k] = d.Key
		}
	}
	if len(themeCatalog) < 30 {
		t.Errorf("only %d catalogue themes", len(themeCatalog))
	}
	for _, k := range priorityThemes {
		if _, ok := themeByKey(k); !ok {
			t.Errorf("priority theme %q is not in the catalogue", k)
		}
	}
}

func TestResolveTheme(t *testing.T) {
	for _, tc := range []struct{ query, key string }{
		{"Metal", "metal"},
		{"  heavy   metal ", "metal"},
		{"Kinderlieder", "kinderlieder"},
		{"kindermusik", "kinderlieder"},
		{"Kids", "kinderlieder"},
		{"children's songs", "kinderlieder"},
		{"Weihnachten", "christmas"},
		{"XMAS", "christmas"},
		{"hip-hop", "hiphop"},
		{"HipHop", "hiphop"},
		{"R&B", "soul"},
		{"filmmusik", "soundtrack"},
		{"80er", "eighties"},
		{"80's", "eighties"},
		{"elektr", "electronic"}, // from four letters on the start of a name counts
		{"klass", "classical"},
		{"ro", ""}, // too short for that
		{"pop punk", ""},
		{"death metal", ""},
		{"Polka", ""},
	} {
		th := resolveTheme(tc.query)
		if th.Key != tc.key {
			t.Errorf("resolveTheme(%q) = %q, want %q", tc.query, th.Key, tc.key)
		}
	}
	if th := resolveTheme("Heavy   Metal "); th.Query != "Heavy Metal" {
		t.Errorf("query not tidied: %q", th.Query)
	}
	if th := resolveTheme("Schlager Party Hits"); len(th.Words) != 2 {
		t.Errorf("free words: %+v", th.Words) // "schlager", "party"; "hits" is a filler
	}
}

func testVocab() *vocab {
	mk := func(raw string, n int) vocabLocal {
		vl := vocabLocal{raw: raw, n: n}
		for _, g := range splitGenres(raw) {
			vl.tags = append(vl.tags, vocabTag{label: titleCase(g), words: words(g)})
		}
		return vl
	}
	v := &vocab{
		local: []vocabLocal{
			mk("metal; thrash metal", 40), mk("death metal", 10), mk("nu metal", 5), mk("trap", 30), mk("rap", 20),
			mk("hip-hop/rap", 15), mk("kinderlieder", 25), mk("kindermusik", 5), mk("pop", 60), mk("k-pop", 12),
			mk("rock", 100), mk("christmas", 8),
		},
	}
	one := []float64{1, 1}
	v.addArtist(1, 10, []string{"heavy metal"}, one)
	v.addArtist(2, 20, []string{"heavy metal", "metal"}, one)
	v.addArtist(3, 5, []string{"metal"}, one)
	v.addArtist(9, 12, []string{"kids"}, one)
	return v
}

func TestVocabMatch(t *testing.T) {
	v := testVocab()
	gm := v.match(resolveTheme("metal"))
	if !reflect.DeepEqual(gm.raw, []string{"metal; thrash metal", "death metal", "nu metal"}) {
		t.Errorf("metal raw: %q", gm.raw)
	}
	// The fourth, the one of "kids", counts 0.
	if len(gm.artists) != 4 || gm.artists[1].score != 1 || gm.artists[2].score != 1 || gm.artists[3].score != 1 || gm.artists[9].score != 0 {
		t.Errorf("metal artists: %v", gm.artists)
	}
	if gm.est != 55 { // 40+10+5 on the tags; the artists (10+20+5) are fewer
		t.Errorf("metal est %d", gm.est)
	}
	labels := gm.topLabels(3)
	if labels[0].Label != "Metal" || labels[0].Tracks != 40 {
		t.Errorf("labels: %+v", labels)
	}
	if got := gm.rawLabel["death metal"]; got != "Death Metal" {
		t.Errorf("raw label %q", got)
	}

	// "rap" is not "trap"; the typed word "Hip-Hop" finds both spellings.
	gm = v.match(freeTheme("rap"))
	if !reflect.DeepEqual(gm.raw, []string{"rap", "hip-hop/rap"}) {
		t.Errorf("rap raw: %q", gm.raw)
	}
	gm = v.match(resolveTheme("Kinderlieder"))
	if len(gm.raw) != 2 || gm.artists[9].score != 1 || gm.est != 30 {
		t.Errorf("kinderlieder: %+v", gm)
	}
	// Free text: the phrase, else its words.
	if gm = v.match(resolveTheme("nu metal")); !reflect.DeepEqual(gm.raw, []string{"nu metal"}) {
		t.Errorf("phrase: %q", gm.raw)
	}
	if gm = v.match(resolveTheme("thrash polka")); !reflect.DeepEqual(gm.raw, []string{"metal; thrash metal"}) {
		t.Errorf("words fallback: %q", gm.raw)
	}
	if gm = v.match(resolveTheme("polka")); !gm.empty() {
		t.Errorf("polka: %+v", gm)
	}
	// A decade theme matches on years, not genres.
	if th := resolveTheme("80er"); !v.match(th).empty() || th.YearFrom != 1980 || !v.match(th).selective(th) {
		t.Errorf("decade: %+v", th)
	}
}

func TestExcludedGenres(t *testing.T) {
	v := &vocab{local: []vocabLocal{
		{raw: "rock", n: 3, tags: []vocabTag{{"Rock", words("rock")}}},
		{raw: "christian rock", n: 4, tags: []vocabTag{{"Christian Rock", words("christian rock")}}},
	}}
	th := theme{Terms: newTerms([]string{"rock"}), Exclude: newTerms([]string{"christian"})}
	gm := v.match(th)
	if !reflect.DeepEqual(gm.raw, []string{"rock"}) || !reflect.DeepEqual(gm.exclude, []string{"christian rock"}) {
		t.Errorf("exclude: %+v", gm)
	}
}

func TestTitleRegexp(t *testing.T) {
	th := resolveTheme("christmas")
	want := `\m(christmas|xmas|weihnacht|santa\M|jingle[^a-z0-9]+bell|silent[^a-z0-9]+night|stille[^a-z0-9]+nacht)`
	if th.TitleSQL != want {
		t.Errorf("got %s", th.TitleSQL)
	}
	if resolveTheme("metal").TitleSQL != "" {
		t.Error("metal has title keywords")
	}
}

func TestPickThemeTracksKeepsDiversity(t *testing.T) {
	mk := func(id, artist, album int64, score float64) *tcand {
		return &tcand{cand: &cand{id: id, artistID: artist, score: score}, albumID: album}
	}
	// One artist with 10 tracks on 5 albums leads both pools.
	var known, disc []*tcand
	for i := range 10 {
		known = append(known, mk(int64(i+1), 1, int64(i/2+1), 1-float64(i)/100))
	}
	for i := range 6 {
		disc = append(disc, mk(int64(100+i), int64(10+i), int64(100+i), 0.5-float64(i)/100))
	}
	got := pickThemeTracks(known, disc, 5, 3, 8)
	perArtist, perAlbum := map[int64]int{}, map[int64]int{}
	for _, c := range append(got.known, got.disc...) {
		perArtist[c.artistID]++
		perAlbum[c.albumID]++
	}
	if perArtist[1] != themeArtistMax || got.len() != 8 {
		t.Errorf("artist 1 has %d of %d tracks", perArtist[1], got.len())
	}
	for a, n := range perAlbum {
		if n > themeAlbumMax {
			t.Errorf("album %d has %d tracks", a, n)
		}
	}
	// The other pool fills what one can't.
	got = pickThemeTracks(nil, disc, 5, 3, 6)
	if len(got.known) != 0 || len(got.disc) != 6 {
		t.Errorf("fill: %d known, %d disc", len(got.known), len(got.disc))
	}
	// Too small for the rule: it is relaxed instead of leaving the playlist short.
	got = pickThemeTracks(known[:6], nil, 6, 0, 6)
	if got.len() != 6 {
		t.Errorf("relaxed: %d tracks", got.len())
	}
}

func TestThemePaletteIsStable(t *testing.T) {
	if themePalette("metal", "Heavy") != themePalette("metal", "something else") {
		t.Error("palette depends on the typed text of a catalogue theme")
	}
	for _, q := range []string{"a", "metal", "Kinderlieder", "x y z"} {
		if p := themePalette("", q); p < 0 || p >= themePalettes || p != themePalette("", q) {
			t.Errorf("palette %d for %q", p, q)
		}
	}
}

func TestThemeIcons(t *testing.T) {
	seen := map[string]bool{}
	for _, i := range ThemeIcons {
		if seen[i] {
			t.Errorf("icon %q is listed twice", i)
		}
		seen[i] = true
	}
	for _, d := range themeCatalog {
		if !seen[d.Icon] {
			t.Errorf("theme %q has icon %q", d.Key, d.Icon)
		}
	}
	for _, k := range iconKeywords {
		if !seen[k.icon] {
			t.Errorf("keyword icon %q is unknown", k.icon)
		}
	}
	if !seen[defaultThemeIcon] {
		t.Error("the default icon is unknown")
	}
}

func TestFreeTextThemeIcon(t *testing.T) {
	for _, tc := range []struct{ query, want string }{
		{"Summer Vibes", "sun"},
		{"Sommerhits", "sun"},
		{"Winterzauber", "snowflake"},
		{"Regentage", "cloud-rain"},
		{"Rainbow", "music"},
		{"Sad Songs", "cloud-rain"},
		{"Sade", "music"},
		{"Zum Einschlafen", "moon"},
		{"Late Night", "moon"},
		{"Nightcore", "music"},
		{"Autofahrt", "car"},
		{"Cardio", "music"},
		{"Liebeslieder", "heart"},
		{"Klavier zum Lernen", "piano"},
		{"Halloween", "ghost"},
		{"Strandurlaub", "tree-palm"},
		{"Guten Morgen", "coffee"},
		{"Konzentration", "book-open"},
		{"Video Game Music", "gamepad-2"},
		{"Mittelalter Rock", "castle"},
		{"Weltmusik", "globe"},
		{"Im Wald", "trees"},
		{"Weltraum", "rocket"},
		{"Punk Rock", "skull"},
		{"Indie Pop", "disc-3"},
		{"Indie Rock", "disc-3"},
		{"Thrash Metal", "hand-metal"},
		{"Schlager", "heart"},
		{"Tech House", "turntable"},
		{"Hard Techno", "speaker"},
		{"Dubstep", "audio-waveform"},
		{"Electro Swing", "martini"},
		{"Progressive Rock", "guitar-electric"},
		{"Dream Pop", "star"},
		{"Schlagzeug", "music"},
		{"Dream Gaze", "music"},
		{"", "music"},
	} {
		if got := themeIcon("", tc.query); got != tc.want {
			t.Errorf("themeIcon(%q) = %q, want %q", tc.query, got, tc.want)
		}
	}
	// The catalogue entry wins over the typed text.
	if got := themeIcon("metal", "Summer"); got != "hand-metal" {
		t.Errorf("catalogue theme: %q", got)
	}
}

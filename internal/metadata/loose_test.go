package metadata

import (
	"slices"
	"testing"

	"github.com/jeansy91/fjolka/internal/musicbrainz"
)

func TestBaseTitle(t *testing.T) {
	for in, want := range map[string]string{
		"Black Rain (Expanded Edition)":             "Black Rain",
		"Devil (Debil Re-Release)":                  "Devil",
		"Metallica (Remastered Deluxe Box Set)":     "Metallica",
		"Carnaval De Luz: Bonus Track Version":      "Carnaval De Luz",
		"Communiqué CD":                             "Communiqué",
		"Cure For Me (Acoustic Version)":            "Cure For Me (Acoustic Version)",
		"Deep: Vs. (Live)":                          "Deep: Vs. (Live)",
		"Kiss: Off The Soundboard: Des Moines 1977": "Kiss: Off The Soundboard: Des Moines 1977",
		"Synchronicity (Super Deluxe Edition)":      "Synchronicity",
		"EP":                                        "EP",
	} {
		if got := BaseTitle(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func rel(group, title, artist string, types ...string) musicbrainz.Release {
	return musicbrainz.Release{
		ID: group + title, Title: title, Score: 100,
		ArtistCredit: []musicbrainz.Credit{{Name: artist, Artist: musicbrainz.Artist{Name: artist}}},
		ReleaseGroup: musicbrainz.ReleaseGroup{ID: group, Title: title, SecondaryTypes: types},
	}
}

func TestRankGroups(t *testing.T) {
	for _, c := range []struct {
		artist, title, found, by string
		types                    []string
		plausible                bool
	}{
		{"Dire Straits", "Communiqué CD", "Communiqué", "Dire Straits", nil, true},
		{"Kiss", "Kiss: Off The Soundboard: Des Moines 1977", "KISS Off the Soundboard: Live in Des Moines", "Kiss", []string{"Live"}, true},
		{"Nightwish", "HUMAN. :II: NATURE.", "Human. :||: Nature.", "Nightwish", nil, true},
		{"Pearl Jam", "Yield Radio Special 56:37", "Yield Radio Special", "Pearl Jam", nil, true},
		{"Pearl Jam", "Deep: Vs. (Live)", "DEEP: Vs.", "Pearl Jam", []string{"Live"}, true},
		{"Bibi Blocksberg", "Folge 61: Der Flaschengeist", "Bibi Blocksberg, Folge 61: Der Flaschengeist", "Bibi Blocksberg", nil, true},
		{"Vance Joy", "Riptide (FlicFlac Edit)", "Riptide", "Vance Joy", nil, false},
		{"die aerzte", "Devil (Debil Re-Release)", "Devil", "Die Ärzte", nil, true},
		{"Linkin Park", "Underground 6.0", "Underground 6", "Linkin Park", nil, true},
		{"Linkin Park", "Underground 6.0", "Underground 5.0", "Linkin Park", nil, false},
		{"Bibi Blocksberg", "Folge 63", "Folge 114", "Bibi Blocksberg", nil, false},
		{"ASP", "Halloween I", "Halloween III", "ASP", nil, false},
		{"ASP", "Halloween I", "Halloween", "ASP", nil, true},
		// A live album is not the studio album.
		{"Pearl Jam", "Ten (Live)", "Ten", "Pearl Jam", nil, false},
		{"Pearl Jam", "Ten (Live)", "Ten", "Pearl Jam", []string{"Live"}, true},
		{"Pearl Jam", "Ten", "Ten", "Pearl Jelly", nil, false},
		{"Various Artists", "Hits", "Hits", "Various Artists", nil, false},
	} {
		got := RankGroups(Album{Title: c.title, Artist: c.artist}, []musicbrainz.Release{rel("g", c.found, c.by, c.types...)})
		if (len(got) == 1) != c.plausible {
			t.Errorf("%s / %s as %s: %+v", c.artist, c.title, c.found, got)
		}
	}
	// The closer title comes first.
	got := RankGroups(Album{Title: "Iowa", Artist: "Slipknot"},
		[]musicbrainz.Release{rel("remixes", "Iowa (Remixes)", "Slipknot"), rel("album", "Iowa", "Slipknot")})
	if ids := []string{got[0].Group, got[1].Group}; !slices.Equal(ids, []string{"album", "remixes"}) {
		t.Errorf("order: %v", ids)
	}
}

func TestLooseQueryAndUmlauts(t *testing.T) {
	want := `release:(kiss off the soundboard des moines 1977 and rock'n) AND artist:"AC/DC"`
	if got := LooseQuery(`Kiss: Off The Soundboard: "Des Moines" (1977) AND ~rock'n*`, "AC/DC"); got != want {
		t.Errorf("got %s", got)
	}
	if got := LooseQuery(":!?", "x"); got != "" {
		t.Errorf("got %s", got)
	}
	if got, ok := Umlauts("die aerzte"); !ok || got != "die ärzte" {
		t.Errorf("got %q %v", got, ok)
	}
	if got, ok := Umlauts("Queen"); ok {
		t.Errorf("got %q", got)
	}
}

// "A x B: Title" is the title when the release is credited to both.
func TestRankGroupsStripsTheWholeCredit(t *testing.T) {
	r := rel("g", "The Violin Remixes", "John Legend")
	r.ArtistCredit[0].JoinPhrase = " x "
	r.ArtistCredit = append(r.ArtistCredit, musicbrainz.Credit{Name: "Lindsey Stirling", Artist: musicbrainz.Artist{Name: "Lindsey Stirling"}})
	for _, sep := range []string{": ", "  "} {
		a := Album{Artist: "John Legend", Title: "John Legend x Lindsey Stirling" + sep + "The Violin Remixes"}
		if got := RankGroups(a, []musicbrainz.Release{r}); len(got) != 1 {
			t.Errorf("%q: %+v", a.Title, got)
		}
	}
}

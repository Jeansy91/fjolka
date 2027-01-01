package artistnames

import (
	"maps"
	"slices"
	"testing"

	"github.com/jeansy91/fjolka/internal/musicbrainz"
	"github.com/jeansy91/fjolka/internal/textnorm"
)

const (
	idA = "aaaaaaaa-1111-4111-8111-111111111111"
	idB = "bbbbbbbb-2222-4222-8222-222222222222"
	idC = "cccccccc-3333-4333-8333-333333333333"
)

// rows builds artists from names, numbered from 1.
func rows(names ...string) []creditArtist {
	var out []creditArtist
	for i, n := range names {
		out = append(out, creditArtist{id: int64(i + 1), name: n, key: textnorm.Fold(n)})
	}
	return out
}

// creditNames describes the credit_ids of a row: names of rows, else the hash
// of a name or ID given in others.
func creditNames(t *testing.T, artists []creditArtist, got []int64, others ...string) []string {
	t.Helper()
	var out []string
	for _, id := range got {
		name := ""
		for _, a := range artists {
			if a.id == id {
				name = a.key
			}
		}
		for _, o := range others {
			if id == hashID("name:"+o) || id == hashID("mb:"+o) {
				name = o
			}
		}
		if name == "" {
			t.Errorf("unknown credit id %d", id)
		}
		out = append(out, name)
	}
	return out
}

func TestCreditsByName(t *testing.T) {
	for _, tc := range []struct {
		name string
		// library are the other rows of the library.
		library []string
		want    []string // nil: one artist
	}{
		{"Timmy Trumpet x R3HAB", []string{"Timmy Trumpet"}, []string{"timmy trumpet", "r3hab"}},
		{"Timmy Trumpet × R3HAB", []string{"R3HAB"}, []string{"timmy trumpet", "r3hab"}},
		{"Timmy Trumpet vs. Vini Vici", []string{"Timmy Trumpet"}, []string{"timmy trumpet", "vini vici"}},
		{"Timmy Trumpet, KSHMR & Mildenhaus", []string{"Timmy Trumpet"}, []string{"timmy trumpet", "kshmr", "mildenhaus"}},
		{"Simon & Garfunkel", nil, nil},
		{"Earth, Wind & Fire", nil, nil},
		{"Crosby, Stills & Nash", []string{"Nash"}, nil},
		{"Bob Marley & The Wailers", []string{"Bob Marley"}, nil},
		{"Florence + The Machine", []string{"Florence"}, nil},
		{"Brand X", []string{"Brand"}, nil},
		{"Malcolm X", []string{"Malcolm"}, nil},
		{"Malcolm X & Friends", []string{"Malcolm"}, nil},
		{"Little Feat", []string{"Little"}, nil},
		{"AC/DC", []string{"AC", "DC"}, nil},
		{"Drum and Bass", []string{"Drum"}, nil},
		{"X feat. Y", nil, []string{"x", "y"}},
		{"X (feat. Y)", nil, []string{"x", "y"}},
		{"X [ft. Y & Z]", nil, []string{"x", "y & z"}},
		{"X featuring Y", nil, []string{"x", "y"}},
		{"Clueso & Deichkind", []string{"Clueso", "Deichkind"}, []string{"clueso", "deichkind"}},
		{"Clueso und Deichkind", []string{"Clueso", "Deichkind"}, []string{"clueso", "deichkind"}},
		{"Clueso & Deichkind", []string{"Clueso"}, nil},
		{"Earth, Wind & Fire feat. X", []string{"Earth, Wind & Fire", "Earth", "Wind", "Fire"},
			[]string{"earth", "wind", "fire", "x"}},
		{"Various Artists", []string{"Various", "Artists"}, nil},
	} {
		artists := rows(append([]string{tc.name}, tc.library...)...)
		got := creditNames(t, artists, credits(artists, nil)[1], tc.want...)
		if !slices.Equal(got, tc.want) {
			t.Errorf("%q with %q: %q, want %q", tc.name, tc.library, got, tc.want)
		}
	}
}

// A known band keeps its name inside a longer credit.
func TestCreditsKeepKnownBands(t *testing.T) {
	artists := rows("Earth, Wind & Fire feat. X", "Earth, Wind & Fire & Chic Band", "Earth", "Wind", "Fire")
	names := []creditName{{idA, "earth, wind & fire"}}
	got := credits(artists, names)
	if l := creditNames(t, artists, got[1], idA, "x"); !slices.Equal(l, []string{idA, "x"}) {
		t.Errorf("feat: %q", l)
	}
	if l := creditNames(t, artists, got[2], idA, "chic band"); !slices.Equal(l, []string{idA, "chic band"}) {
		t.Errorf("two bands: %q", l)
	}
}

// Without tags and solo songs, two " x " credits tell that the part is an artist.
func TestCreditsOfTimmyTrumpetByNameOnly(t *testing.T) {
	artists := rows("Timmy Trumpet x R3HAB", "Timmy Trumpet x Gabry Ponte", "Timmy Trumpet, KSHMR & Mildenhaus")
	got := credits(artists, nil)
	timmy := hashID("name:timmy trumpet")
	for _, a := range artists {
		if !slices.Contains(got[a.id], timmy) {
			t.Errorf("%q: %v", a.name, got[a.id])
		}
	}
}

func TestCreditsByTags(t *testing.T) {
	artists := rows("Timmy Trumpet", "Timmy Trumpet x R3HAB", "Timmy Trumpet, KSHMR & Mildenhaus",
		"Simon & Garfunkel", "Someone feat. Other", "Someone & Other Person", "Timmy Trumpet x Nobody")
	artists[0].mbid = idA
	artists[1].tagMBIDs = []string{idA, idB}
	artists[2].tagMBIDs = []string{idA, idB, idC}
	artists[3].mbid = idB
	artists[4].tagMBIDs = []string{idC}
	artists[5].mbid = idC
	got := credits(artists, nil)
	for id, want := range map[int64][]string{
		1: nil,
		2: {"timmy trumpet", "simon & garfunkel"}, // the row that has the ID
		3: {"timmy trumpet", "simon & garfunkel", "someone & other person"},
		4: nil, // its own ID: never split by name
		5: {"someone & other person"},
		6: nil,
		7: {"timmy trumpet", "nobody"},
	} {
		if l := creditNames(t, artists, got[id], "nobody"); !slices.Equal(l, want) {
			t.Errorf("row %d: %q, want %q", id, l, want)
		}
	}
}

// Rows of one ID that only name a joint credit share the artist all the same.
func TestCreditsWithoutARowOfTheirOwn(t *testing.T) {
	artists := rows("X feat. Y", "X feat. Z", "X x Someone Else")
	artists[0].tagMBIDs = []string{idA}
	artists[1].mbid = idA
	x := hashID("mb:" + idA)
	got := credits(artists, []creditName{{idA, "x"}})
	for _, a := range artists {
		if !slices.Contains(got[a.id], x) {
			t.Errorf("%q: %v", a.name, got[a.id])
		}
	}
	if x >= 0 || -x >= 1<<52 {
		t.Errorf("hash %d", x)
	}
}

// A renamed artist is one person, by the old name, the new one and the ID.
func TestCreditsOfARenamedArtist(t *testing.T) {
	artists := rows("Electric Callboy", "Eskimo Callboy", "Eskimo Callboy x Someone Else",
		"Electric Callboy x Someone Else", "A Band & Other Band")
	artists[0].mbid, artists[1].mbid = idA, idA
	artists[1].merged = 1
	artists[4].tagMBIDs = []string{idA, idB}
	names := []creditName{{idA, "electric callboy"}, {idA, "eskimo callboy"}}
	got := credits(artists, names)
	for _, id := range []int64{3, 4, 5} {
		if !slices.Contains(got[id], 1) {
			t.Errorf("row %d: %v", id, got[id])
		}
	}
	if len(got[1]) != 0 || len(got[2]) != 0 {
		t.Errorf("own rows: %v %v", got[1], got[2])
	}
}

// An artist known only by name and by artist_names is the same one by ID.
func TestCreditsByNameAndIDAgree(t *testing.T) {
	artists := rows("Solo", "Solo x Other Person", "Tagged & Credit")
	artists[2].tagMBIDs = []string{idA, idB}
	got := credits(artists, []creditName{{idA, "solo"}})
	if !slices.Contains(got[2], 1) || !slices.Contains(got[3], 1) {
		t.Errorf("%v %v", got[2], got[3])
	}
}

func TestCreditsAreStableAndIdempotent(t *testing.T) {
	artists := rows("Timmy Trumpet x R3HAB", "Timmy Trumpet x Gabry Ponte", "X feat. Y", "Y")
	want := credits(artists, nil)
	reversed := slices.Clone(artists)
	slices.Reverse(reversed)
	for range 20 {
		if got := credits(reversed, nil); !maps.EqualFunc(got, want, slices.Equal) {
			t.Fatalf("%v, then %v", want, got)
		}
	}
	if hashID("name:a") == hashID("mb:a") {
		t.Error("hash")
	}
}

func TestCreditsSkipVarious(t *testing.T) {
	artists := rows("Various Artists", "A x B")
	artists[0].tagMBIDs = []string{idA, idB}
	artists[1].tagMBIDs = []string{musicbrainz.VariousArtistsID, idA}
	got := credits(artists, nil)
	if len(got[1]) != 0 || len(got[2]) != 1 {
		t.Errorf("%v", got)
	}
}

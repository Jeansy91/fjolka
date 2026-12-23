package artwork

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestAppleImage(t *testing.T) {
	const base = "https://is1-ssl.mzstatic.com/image/thumb/Music126/v4/aa/bb/cc/uuid/file.jpg"
	for _, c := range []struct {
		in   string
		edge int
		want string
	}{
		{base + "/100x100bb.jpg", 3000, base + "/3000x3000bb.jpg"},
		{base + "/100x100bb.jpg", 600, base + "/600x600bb.jpg"},
		{base + "/100x100bb.png", 600, base + "/600x600bb.jpg"},
		{base + "/100x100.jpg", 600, base + "/600x600bb.jpg"},
		{"https://example.org/cover.jpg", 600, "https://example.org/cover.jpg"},
	} {
		if got := appleImage(c.in, c.edge); got != c.want {
			t.Errorf("appleImage(%q, %d) = %q, want %q", c.in, c.edge, got, c.want)
		}
	}
}

func TestSameTitle(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"DAMN.", "damn", true},
		{"Björk", "Bjork", true},
		{"Random Access Memories", "Random Access Memories (Deluxe Edition)", true},
		{"Abbey Road [Remastered]", "Abbey Road", true},
		{"Blue - Single", "Blue", true},
		{"Blue (Live) [2011 Remaster]", "Blue (Live)", true},
		{"Abbey Road - 2019 Remaster", "Abbey Road", true},
		{"Abbey Road Sessions", "Abbey Road", true},
		{"Abbey", "Abbey Road", true},
		{"Abbeyroad", "Abbey", false},
		{"Other", "Abbey Road", false},
		{"†††", "†††", true},
		{"", "x", false},
	} {
		if got := sameTitle(c.a, c.b); got != c.want {
			t.Errorf("sameTitle(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestSameArtist(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"Kendrick Lamar", "kendrick lamar", true},
		{"Kendrick Lamar & SZA", "Kendrick Lamar", true},
		{"Sigur Rós", "Sigur Ros", true},
		{"Kendrick", "Kendrick Lamar", true},
		{"Lamar", "Kendrick Lamar", true},
		{"Drake", "Drak", false},
		{"Various Artists", "Kendrick Lamar", false},
	} {
		if got := sameArtist(c.a, c.b); got != c.want {
			t.Errorf("sameArtist(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func appleServer(t *testing.T, body string, seen *string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if seen != nil {
			*seen = r.URL.String()
		}
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func appleItem(id int, name, artist, art, explicit string) string {
	return fmt.Sprintf(`{"wrapperType":"collection","collectionType":"Album","collectionId":%d,"collectionName":%q,"artistName":%q,
	 "artworkUrl100":%q,"collectionExplicitness":%q,"trackCount":12,"releaseDate":"2017-04-14T07:00:00Z","country":"USA"}`, id, name, artist, art, explicit)
}

func TestAppleAlbums(t *testing.T) {
	const u = "https://is1-ssl.mzstatic.com/image/thumb/Music/v4/%s/file.jpg/100x100bb.jpg"
	items := []string{
		appleItem(1, "DAMN. (Deluxe Edition)", "Kendrick Lamar", fmt.Sprintf(u, "a"), "explicit"),
		appleItem(2, "DAMN.", "Kendrick Lamar", fmt.Sprintf(u, "b"), "cleaned"),
		appleItem(3, "DAMN.", "Kendrick Lamar", fmt.Sprintf(u, "b"), "notExplicit"), // same artwork: dropped
		appleItem(4, "DAMN. COLLECTORS EDITION.", "Kendrick Lamar", fmt.Sprintf(u, "c"), "notExplicit"),
		appleItem(5, "DAMN. (Tribute)", "Some Cover Band", fmt.Sprintf(u, "d"), "notExplicit"), // other artist
		appleItem(6, "good kid, m.A.A.d city", "Kendrick Lamar", fmt.Sprintf(u, "e"), "explicit"),
		appleItem(7, "DAMN.", "Kendrick Lamar", "", "explicit"), // no artwork
	}
	var seen string
	srv := appleServer(t, `{"resultCount":7,"results":[`+strings.Join(items, ",")+`]}`, &seen)
	a := NewApple(srv.URL, "DE", "test")

	got, err := a.Albums(context.Background(), "Kendrick Lamar", "", "DAMN.")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"term=Kendrick+Lamar+DAMN.", "media=music", "entity=album", "limit=25", "country=de"} {
		if !strings.Contains(seen, want) {
			t.Errorf("request %q lacks %q", seen, want)
		}
	}
	if len(got) != 3 {
		t.Fatalf("want 3 candidates, got %d: %+v", len(got), got)
	}
	c := got[0]
	if c.Source != SourceApple || !strings.HasPrefix(c.ID, "apple-") || c.URL != fmt.Sprintf(u, "a")[:len(fmt.Sprintf(u, "a"))-len("100x100bb.jpg")]+"3000x3000bb.jpg" ||
		!strings.HasSuffix(c.PreviewURL, "/file.jpg/600x600bb.jpg") || c.Width != 0 || c.Country != "DE" || c.Date != "2017-04-14" ||
		c.Disambiguation != "DAMN. (Deluxe Edition)" || c.Clean != nil || c.edited {
		t.Errorf("first: %+v", c)
	}
	if c := got[1]; c.Clean != nil || !c.edited || c.Disambiguation != "" {
		t.Errorf("cleaned result: %+v", c)
	}
	if c := got[2]; c.Clean != nil || c.edited || c.Disambiguation != "DAMN. COLLECTORS EDITION." {
		t.Errorf("not explicit result: %+v", c)
	}
}

func TestAppleAlbumsLimitAndErrors(t *testing.T) {
	var items []string
	for i := 0; i < 12; i++ {
		items = append(items, appleItem(i, "Same", "Band", fmt.Sprintf("https://x.mzstatic.com/%d/100x100bb.jpg", i), "notExplicit"))
	}
	srv := appleServer(t, `{"resultCount":12,"results":[`+strings.Join(items, ",")+`]}`, nil)
	got, err := NewApple(srv.URL, "", "test").Albums(context.Background(), "Band", "", "Same")
	if err != nil || len(got) != maxApple {
		t.Fatalf("%d candidates, %v", len(got), err)
	}
	if got[0].Country != "US" {
		t.Errorf("default store: %q", got[0].Country)
	}

	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "x", 500) }))
	defer bad.Close()
	if _, err := NewApple(bad.URL, "", "test").Albums(context.Background(), "Band", "", "Same"); err == nil {
		t.Error("a 500 must be an error")
	}
	var off *Apple
	if got, err := off.Albums(context.Background(), "Band", "", "Same"); err != nil || got != nil || off.Enabled() {
		t.Errorf("switched off: %v %v", got, err)
	}
}

func TestSourceOfID(t *testing.T) {
	for id, want := range map[string]string{
		MakeID(SourceCAA, "x"): SourceCAA, MakeID(SourceApple, "x"): SourceApple, MakeID(SourceFanart, "x"): SourceFanart,
		"local": "", "0123456789abcdef": "", "local-0123": "", "": "",
	} {
		if got := SourceOfID(id); got != want {
			t.Errorf("SourceOfID(%q) = %q, want %q", id, got, want)
		}
	}
}

func TestAppleArtistMatches(t *testing.T) {
	for _, c := range []struct {
		apple, lib string
		want       bool
	}{
		{"††† (Crosses)", "†††", true},
		{"††† (Crosses)", "Crosses", true},
		{"††† (Crosses)", "crosses", true},
		{"Anyone", "†††", true}, // symbol-only name: the title decides
		{"Kendrick Lamar", "Kendrick Lamar", true},
		{"Deftones (Live)", "Deftones", true},
		{"Other Band (Crosses)", "Crosses Quartet", false},
		{"Someone", "Crosses", false},
	} {
		if got := appleArtistMatches(c.apple, c.lib); got != c.want {
			t.Errorf("appleArtistMatches(%q, %q) = %v, want %v", c.apple, c.lib, got, c.want)
		}
	}
}

func TestAppleSteps(t *testing.T) {
	const title = "Goodnight, God Bless, I Love U, Delete."
	type st = appleStep
	for _, c := range []struct {
		artist, sort, title string
		want                []st
	}{
		{"†††", "Crosses", title, []st{{"Crosses", true}, {"Crosses " + title, false}, {"Goodnight God Bless I Love U Delete", false}}},
		{"†††", "", title, []st{{"Goodnight God Bless I Love U Delete", false}}},
		{"Crosses", "Crosses", "X", []st{{"Crosses X", false}, {"Crosses", true}, {"X", false}}},
		{"Beatles", "Beatles, The", "Abbey Road (Deluxe Edition)", []st{
			{"Beatles Abbey Road (Deluxe Edition)", false}, {"Beatles", true}, {"Beatles, The Abbey Road (Deluxe Edition)", false},
			{"Abbey Road Deluxe Edition", false}, {"Abbey Road", false}}},
		{"Band", "", "Same (Live)", []st{{"Band Same (Live)", false}, {"Band", true}, {"Same Live", false}, {"Same", false}}},
	} {
		if got := appleSteps(c.artist, c.sort, c.title); !slices.Equal(got, c.want) {
			t.Errorf("appleSteps(%q, %q, %q) = %v, want %v", c.artist, c.sort, c.title, got, c.want)
		}
	}
}

// termServer answers only for the given search terms and records requests.
func termServer(t *testing.T, answers map[string]string, hits *[]string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		term := r.URL.Query().Get("term")
		*hits = append(*hits, term)
		body, ok := answers[term]
		if !ok {
			body = `{"resultCount":0,"results":[]}`
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestAppleAlbumsFallbackTerms(t *testing.T) {
	const title = "Goodnight, God Bless, I Love U, Delete."
	art := "https://x.mzstatic.com/a/100x100bb.jpg"
	hit := `{"resultCount":1,"results":[` + appleItem(1, title, "††† (Crosses)", art, "explicit") + `]}`
	other := `{"resultCount":1,"results":[` + appleItem(2, title, "Someone Else", art, "explicit") + `]}`

	t.Run("title only", func(t *testing.T) {
		var hits []string
		srv := termServer(t, map[string]string{"Goodnight God Bless I Love U Delete": hit}, &hits)
		got, err := NewApple(srv.URL, "", "test").Albums(context.Background(), "†††", "", title)
		if err != nil || len(got) != 1 {
			t.Fatalf("%v %v", got, err)
		}
		if len(hits) != 1 {
			t.Errorf("requests: %q", hits)
		}
	})
	t.Run("sort name", func(t *testing.T) {
		var hits []string
		srv := termServer(t, map[string]string{"Crosses " + title: `{"resultCount":1,"results":[` + appleItem(1, title, "Crosses", art, "explicit") + `]}`}, &hits)
		got, err := NewApple(srv.URL, "", "test").Albums(context.Background(), "†††", "Crosses", title)
		if err != nil || len(got) != 1 {
			t.Fatalf("%v %v", got, err)
		}
		if len(hits) != 2 || hits[1] != "Crosses "+title {
			t.Errorf("requests: %q", hits)
		}
	})
	t.Run("sort name matches artist", func(t *testing.T) {
		var hits []string
		srv := termServer(t, map[string]string{"Goodnight God Bless I Love U Delete": hit}, &hits)
		got, err := NewApple(srv.URL, "", "test").Albums(context.Background(), "Kreuze", "Crosses", title)
		if err != nil || len(got) != 1 {
			t.Fatalf("sort name should match Apple's artist: %v %v", got, err)
		}
	})
	t.Run("wrong artist is not accepted", func(t *testing.T) {
		var hits []string
		srv := termServer(t, map[string]string{"Goodnight God Bless I Love U Delete": other}, &hits)
		got, err := NewApple(srv.URL, "us", "test").Albums(context.Background(), "Kreuze", "", title)
		if err != nil || len(got) != 0 {
			t.Fatalf("%v %v", got, err)
		}
		if len(hits) > maxAppleSearches {
			t.Errorf("too many requests: %q", hits)
		}
	})
	t.Run("stripped edition", func(t *testing.T) {
		var hits []string
		srv := termServer(t, map[string]string{"Abbey Road": `{"resultCount":1,"results":[` + appleItem(1, "Abbey Road", "The Beatles", art, "") + `]}`}, &hits)
		got, err := NewApple(srv.URL, "", "test").Albums(context.Background(), "The Beatles", "", "Abbey Road (Deluxe Edition)")
		if err != nil || len(got) != 1 || len(hits) != 4 {
			t.Fatalf("%v %v %q", got, err, hits)
		}
	})
}

func TestAppleSymbolArtist(t *testing.T) {
	var seen string
	srv := appleServer(t, `{"results":[`+
		appleItem(1, "Goodnight, God Bless, I Love U, Delete.", "††† (Crosses)", "https://x.mzstatic.com/a/100x100bb.jpg", "explicit")+`]}`, &seen)
	got, err := NewApple(srv.URL, "", "test").Albums(context.Background(), "†††", "", "Goodnight, God Bless, I Love U, Delete.")
	if err != nil || len(got) != 1 {
		t.Fatalf("%v %v", got, err)
	}
	if strings.Contains(seen, "%E2%80%A0") {
		t.Errorf("term still has the symbols: %q", seen)
	}
}

// artistServer mimics the iTunes API: title searches, the musicArtist search
// and the artist lookup. It counts the requests.
func artistServer(t *testing.T, artistTerm, artists, lookupID, lookup string, count *int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*count++
		q := r.URL.Query()
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		body := `{"resultCount":0,"results":[]}`
		switch {
		case r.URL.Path == "/lookup" && q.Get("id") == lookupID && q.Get("entity") == "album" && q.Get("limit") == "200" && q.Get("country") == "us":
			body = lookup
		case r.URL.Path == "/search" && q.Get("entity") == "musicArtist" && q.Get("limit") == "5" && strings.EqualFold(q.Get("term"), artistTerm):
			body = artists
		case r.URL.Path == "/search" && q.Get("entity") == "album":
			body = `{"resultCount":4,"results":[` + strings.Join([]string{
				appleItem(1, "GOD BLESS YOU GOODNIGHT LIVE! - Single", "GODMOB MINISTRIES CHOIR", "https://x.mzstatic.com/g/100x100bb.jpg", "notExplicit"),
				appleItem(2, "America's Greatest Hits", "America", "https://x.mzstatic.com/h1/100x100bb.jpg", "notExplicit"),
				appleItem(3, "America's Greatest Hits", "America", "https://x.mzstatic.com/h2/100x100bb.jpg", "notExplicit"),
				appleItem(4, "America's Greatest Hits", "America", "https://x.mzstatic.com/h3/100x100bb.jpg", "notExplicit"),
			}, ",") + `]}`
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func appleArtist(id int64, name string) string {
	return fmt.Sprintf(`{"wrapperType":"artist","artistType":"Artist","artistName":%q,"artistLinkUrl":"https://music.apple.com/x","artistId":%d}`, name, id)
}

func TestAppleArtistLookup(t *testing.T) {
	const title = "Goodnight, God Bless, I Love U, Delete."
	const art = "https://is1-ssl.mzstatic.com/image/thumb/Music/v4/aa/093624872153.jpg/100x100bb.jpg"
	collections := func(artist string) string {
		return `{"resultCount":5,"results":[` + strings.Join([]string{
			appleArtist(454525863, artist),
			appleItem(10, "PERMANENT.RADIANT - EP", artist, "https://x.mzstatic.com/p/100x100bb.jpg", "notExplicit"),
			appleItem(11, title, artist, art, "explicit"),
			appleItem(12, artist, artist, "https://x.mzstatic.com/s/100x100bb.jpg", "explicit"),
			appleItem(13, "Goodbye Horses - Single", artist, "https://x.mzstatic.com/h/100x100bb.jpg", "notExplicit"),
		}, ",") + `]}`
	}

	t.Run("symbol artist with sort name", func(t *testing.T) {
		artists := `{"resultCount":5,"results":[` + strings.Join([]string{
			appleArtist(454525863, "††† (Crosses)"), appleArtist(321438343, "Three Crosses"), appleArtist(1434812014, "Crosses Producer"),
			appleArtist(1773912284, "crosses"), appleArtist(1883636939, "Crosses"),
		}, ",") + `]}`
		var n int
		srv := artistServer(t, "crosses", artists, "454525863", collections("††† (Crosses)"), &n)
		got, err := NewApple(srv.URL, "", "test").Albums(context.Background(), "†††", "Crosses", title)
		if err != nil || len(got) != 1 {
			t.Fatalf("%v %v", got, err)
		}
		if got[0].Clean != nil || got[0].edited || !strings.Contains(got[0].URL, "093624872153.jpg/3000x3000bb.jpg") {
			t.Errorf("candidate: %+v", got[0])
		}
		if n > maxAppleSearches || n != 2 {
			t.Errorf("requests: %d", n)
		}
	})
	t.Run("three crosses is not used", func(t *testing.T) {
		artists := `{"resultCount":2,"results":[` + appleArtist(321438343, "Three Crosses") + `,` + appleArtist(1434812014, "Crosses Producer") + `]}`
		var n int
		srv := artistServer(t, "crosses", artists, "321438343", collections("Three Crosses"), &n)
		got, err := NewApple(srv.URL, "us", "test").Albums(context.Background(), "†††", "Crosses", title)
		if err != nil || len(got) != 0 {
			t.Fatalf("%v %v", got, err)
		}
		if n > maxAppleSearches {
			t.Errorf("requests: %d", n)
		}
	})
	t.Run("artist with words", func(t *testing.T) {
		artists := `{"resultCount":2,"results":[` + appleArtist(1, "Deftones Tribute") + `,` + appleArtist(454525863, "Deftones") + `]}`
		var n int
		srv := artistServer(t, "Deftones", artists, "454525863", collections("Deftones"), &n)
		got, err := NewApple(srv.URL, "", "test").Albums(context.Background(), "Deftones", "", title)
		if err != nil || len(got) != 1 {
			t.Fatalf("%v %v", got, err)
		}
		if n != 3 {
			t.Errorf("requests: %d", n)
		}
	})
}

func TestAppleArtistIDPrefersLibraryName(t *testing.T) {
	results := []appleResult{
		{WrapperType: "artist", ArtistName: "Crosses", ArtistID: 1883636939},
		{WrapperType: "artist", ArtistName: "Three Crosses", ArtistID: 321438343},
		{WrapperType: "artist", ArtistName: "††† (Crosses)", ArtistID: 454525863},
	}
	if got := appleArtistID(results, "†††", "Crosses"); got != 454525863 {
		t.Fatalf("artist id = %d, want 454525863", got)
	}
	if got := appleArtistID(results, "Crosses", ""); got != 1883636939 {
		t.Fatalf("artist id = %d, want 1883636939", got)
	}
}

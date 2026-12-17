package subsonic

import (
	"fmt"
	"sort"
	"testing"
)

func TestSearch3(t *testing.T) {
	e := newEnv(t)
	search := func(kv ...string) obj {
		t.Helper()
		return e.ok("search3", kv...).obj("searchResult3")
	}

	// Accents and case are ignored; every word has to match.
	r := search("query", "bjork")
	if join(titles(r.list("artist"))) != "Björk" || join(titles(r.list("album"))) != "Debut,Homogenic" || len(r.list("song")) != 5 {
		t.Errorf("bjork = %v", r)
	}
	if a := r.list("artist")[0]; a.num("albumCount") != 2 || a.str("id") != ids("ar", e.ids["Björk"]) {
		t.Errorf("artist = %v", a)
	}
	r = search("query", "CRYING debut")
	if len(r.list("artist")) != 0 || len(r.list("album")) != 0 || join(titles(r.list("song"))) != "Crying" {
		t.Errorf("crying debut = %v", r)
	}
	// An artist that only plays on compilations is no album artist: a song match, no artist match.
	r = search("query", "zed")
	if len(r.list("artist")) != 0 || join(titles(r.list("song"))) != "Zed Song" {
		t.Errorf("zed = %v", r)
	}
	// Exact name first, then prefix matches.
	if got := titles(search("query", "hits", "songCount", "0").list("album")); join(got) != "Hits" {
		t.Errorf("hits = %v", got)
	}
	// Nothing, or something that is not a word, finds nothing; % and _ are not wildcards.
	for _, q := range []string{"nothing-like-this", "!!!", "%", "_", "b_rk"} {
		if r := search("query", q); len(r.list("artist"))+len(r.list("album"))+len(r.list("song")) != 0 {
			t.Errorf("%q found %v", q, r)
		}
	}
	e.fail(CodeMissingParam, "search3")
	if r := search("query", "bjork", "musicFolderId", "9"); len(r.list("song")) != 0 {
		t.Errorf("unknown folder = %v", r)
	}

	// Counts and offsets are per kind; zero skips the kind; they are capped.
	r = search("query", "bjork", "artistCount", "0", "albumCount", "1", "albumOffset", "1", "songCount", "2", "songOffset", "4")
	if len(r.list("artist")) != 0 || join(titles(r.list("album"))) != "Homogenic" || len(r.list("song")) != 1 {
		t.Errorf("paged = %v", r)
	}
	if got := len(search("query", "bjork", "songCount", "100000").list("song")); got != 5 {
		t.Errorf("huge count = %d", got)
	}
	if got := len(search("query", "bjork", "songCount", "-3").list("song")); got != 0 {
		t.Errorf("negative count = %d", got)
	}
	if got := len(search("query", "bjork").list("song")); got != 5 {
		t.Errorf("default count = %d", got)
	}

	// Stars and ratings show in the results.
	e.exec(`INSERT INTO likes (user_id, track_id) VALUES ($1, $2)`, e.user.ID, e.ids["Crying"])
	e.exec(`INSERT INTO album_likes (user_id, album_id) VALUES ($1, $2)`, e.user.ID, e.ids["Debut"])
	e.exec(`INSERT INTO artist_ratings (user_id, artist_id, rating) VALUES ($1, $2, 5)`, e.user.ID, e.ids["Björk"])
	r = search("query", "debut crying")
	if r.list("song")[0].str("starred") == "" {
		t.Errorf("song stars = %v", r)
	}
	if r = search("query", "debut", "songCount", "0"); r.list("album")[0].str("starred") == "" || r.list("album")[0].num("userRating") != 0 {
		t.Errorf("album stars = %v", r)
	}
	if a := search("query", "bjork").list("artist")[0]; a.num("userRating") != 5 || a.str("starred") != "" {
		t.Errorf("artist rating = %v", a)
	}
}

// TestSearchAll checks the empty query, which apps use to read the whole
// library page by page.
func TestSearchAll(t *testing.T) {
	e := newEnv(t)
	for _, q := range []string{"", `""`, "*", " "} {
		r := e.ok("search3", "query", q, "songCount", "500", "albumCount", "500", "artistCount", "500").obj("searchResult3")
		if len(r.list("song")) != 9 || len(r.list("album")) != 4 || len(r.list("artist")) != 3 {
			t.Errorf("query %q: %d songs, %d albums, %d artists", q, len(r.list("song")), len(r.list("album")), len(r.list("artist")))
		}
	}
	// Paging in id order covers every song once.
	var got []string
	for off := 0; ; off += 4 {
		page := e.ok("search3", "query", "", "artistCount", "0", "albumCount", "0", "songCount", "4", "songOffset", fmt.Sprint(off)).
			obj("searchResult3").list("song")
		for _, s := range page {
			got = append(got, s.str("id"))
		}
		if len(page) < 4 {
			break
		}
	}
	if len(got) != 9 || !sort.SliceIsSorted(got, func(i, j int) bool {
		var a, b int64
		_, _ = fmt.Sscanf(got[i], "tr-%d", &a)
		_, _ = fmt.Sscanf(got[j], "tr-%d", &b)
		return a < b
	}) {
		t.Errorf("paged ids = %v", got)
	}
	seen := map[string]bool{}
	for _, id := range got {
		if seen[id] {
			t.Errorf("%s twice", id)
		}
		seen[id] = true
	}
	if page := e.ok("search3", "query", "", "songOffset", "9").obj("searchResult3").list("song"); len(page) != 0 {
		t.Errorf("past the end = %d", len(page))
	}
}

func TestSearch2AndLegacy(t *testing.T) {
	e := newEnv(t)
	r := e.ok("search2", "query", "bjork").obj("searchResult2")
	artists, albums := r.list("artist"), r.list("album")
	if len(artists) != 1 || artists[0].str("name") != "Björk" || len(albums) != 2 || len(r.list("song")) != 5 {
		t.Fatalf("search2 = %v", r)
	}
	if albums[0]["isDir"] != true || albums[0].str("parent") != artists[0].str("id") {
		t.Errorf("album = %v", albums[0])
	}
	if got := len(e.ok("search2", "query", "", "songCount", "3", "songOffset", "3").obj("searchResult2").list("song")); got != 3 {
		t.Errorf("empty search2 page = %d", got)
	}
	e.fail(CodeMissingParam, "search2")

	// The deprecated search finds songs; totalHits is exact on the last page.
	l := e.ok("search", "any", "bjork", "count", "2").obj("searchResult")
	if len(l.list("match")) != 2 || l.num("offset") != 0 || l.num("totalHits") != 3 {
		t.Errorf("search page 1 = %v", l)
	}
	l = e.ok("search", "any", "bjork", "count", "2", "offset", "4").obj("searchResult")
	if len(l.list("match")) != 1 || l.num("totalHits") != 5 {
		t.Errorf("search last page = %v", l)
	}
	l = e.ok("search", "artist", "bjork", "title", "crying").obj("searchResult")
	if len(l.list("match")) != 1 || l.list("match")[0].str("title") != "Crying" {
		t.Errorf("search artist+title = %v", l)
	}
}

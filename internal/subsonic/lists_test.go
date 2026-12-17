package subsonic

import "testing"

func albumTitles(r obj, key string) string {
	return join(titles(r.obj(key).list("album")))
}

func TestAlbumLists(t *testing.T) {
	e := newEnv(t)
	// Debut and Homogenic by Björk, Abbey Road, Hits (alphabetically: Abbey Road, Debut, Hits, Homogenic).
	for _, m := range []struct{ method, key string }{{"getAlbumList2", "albumList2"}, {"getAlbumList", "albumList"}} {
		list := func(kv ...string) string { return albumTitles(e.ok(m.method, kv...), m.key) }

		if got := list("type", "alphabeticalByName", "size", "10"); got != "Abbey Road,Debut,Hits,Homogenic" {
			t.Errorf("%s alphabeticalByName = %s", m.method, got)
		}
		// By artist: The Beatles (beatles), Björk (bjork), Various Artists.
		if got := list("type", "alphabeticalByArtist", "size", "10"); got != "Abbey Road,Debut,Homogenic,Hits" {
			t.Errorf("%s alphabeticalByArtist = %s", m.method, got)
		}
		if got := list("type", "alphabeticalByName", "size", "2", "offset", "1"); got != "Debut,Hits" {
			t.Errorf("%s size/offset = %s", m.method, got)
		}
		if got := list("type", "byYear", "fromYear", "1990", "toYear", "2000"); got != "Debut,Homogenic" {
			t.Errorf("%s byYear = %s", m.method, got)
		}
		if got := list("type", "byYear", "fromYear", "2000", "toYear", "1990"); got != "Homogenic,Debut" {
			t.Errorf("%s byYear descending = %s", m.method, got)
		}
		if got := list("type", "byGenre", "genre", "ELECTRONIC"); got != "Debut,Homogenic" {
			t.Errorf("%s byGenre = %s", m.method, got)
		}
		if got := list("type", "byGenre", "genre", "Jazz"); got != "" {
			t.Errorf("%s byGenre empty = %s", m.method, got)
		}
		if got := list("type", "newest", "size", "1"); got == "" {
			t.Errorf("%s newest empty", m.method)
		}
		if got := e.ok(m.method, "type", "random", "size", "3").obj(m.key).list("album"); len(got) != 3 {
			t.Errorf("%s random = %d", m.method, len(got))
		}
		// Nothing played or liked yet.
		for _, typ := range []string{"recent", "frequent", "highest", "starred"} {
			if got := list("type", typ); got != "" {
				t.Errorf("%s %s without history = %s", m.method, typ, got)
			}
		}
		if got := e.ok(m.method, "type", "newest", "size", "0").obj(m.key).list("album"); len(got) != 0 {
			t.Errorf("size 0 = %d", len(got))
		}
		if got := len(e.ok(m.method, "type", "newest", "size", "100000").obj(m.key).list("album")); got != 4 {
			t.Errorf("huge size = %d", got)
		}
		if got := e.ok(m.method, "type", "alphabeticalByName", "musicFolderId", "9").obj(m.key).list("album"); len(got) != 0 {
			t.Errorf("unknown folder = %d", len(got))
		}
		e.fail(CodeMissingParam, m.method)
		e.fail(CodeMissingParam, m.method, "type", "byYear", "fromYear", "1990")
		e.fail(CodeMissingParam, m.method, "type", "byGenre")
		e.fail(CodeGeneric, m.method, "type", "bogus")
	}

	// History: Abbey Road played twice (one skipped doesn't count), Debut once, Hits is liked.
	play := func(user int64, track int64, ago string, skipped bool) {
		e.exec(`INSERT INTO plays (user_id, track_id, title, artist, album, started_at, played_ms, duration_ms, skipped)
		        VALUES ($1, $2, 't', 'a', 'b', now() - $3::interval, 1000, 1000, $4)`, user, track, ago, skipped)
	}
	play(e.user.ID, e.ids["Come Together"], "2 hours", false)
	play(e.user.ID, e.ids["Come Together"], "1 hour", false)
	play(e.user.ID, e.ids["Come Together"], "30 minutes", true)
	play(e.user.ID, e.ids["Crying"], "3 hours", false)
	play(e.user.ID, e.ids["Hunter"], "4 hours", true) // skipped only
	play(e.anna.ID, e.ids["Zed Song"], "1 minute", false)
	// Only stars on the album itself count; a liked song doesn't make its album starred.
	e.exec(`INSERT INTO likes (user_id, track_id) VALUES ($1, $2)`, e.user.ID, e.ids["Come Together"])
	e.exec(`INSERT INTO album_likes (user_id, album_id, created_at) VALUES ($1, $2, now() - interval '1 hour'), ($1, $3, now())`, e.user.ID, e.ids["Hits"], e.ids["Homogenic"])
	e.exec(`INSERT INTO album_ratings (user_id, album_id, rating) VALUES ($1, $2, 3), ($1, $3, 5)`, e.user.ID, e.ids["Hits"], e.ids["Debut"])
	if got := albumTitles(e.ok("getAlbumList2", "type", "recent"), "albumList2"); got != "Abbey Road,Debut,Homogenic" {
		t.Errorf("recent = %s", got) // newest play first; skipped plays count as listened; anna's plays aren't mine
	}
	if got := albumTitles(e.ok("getAlbumList2", "type", "frequent"), "albumList2"); got != "Abbey Road,Debut" {
		t.Errorf("frequent = %s", got) // 2 plays, 1 play; skipped ones don't count
	}
	if got := albumTitles(e.ok("getAlbumList2", "type", "highest"), "albumList2"); got != "Debut,Hits" {
		t.Errorf("highest = %s", got) // by the person's rating, best first
	}
	if got := albumTitles(e.ok("getAlbumList2", "type", "starred"), "albumList2"); got != "Homogenic,Hits" {
		t.Errorf("starred = %s", got) // most recently starred first
	}
	// Anna sees her own history.
	anna := e.tokenAuth("anna", e.annaPW)
	if got := albumTitles(e.jsonAs(anna, "getAlbumList2", "type", "recent"), "albumList2"); got != "Hits" {
		t.Errorf("anna recent = %s", got)
	}
	if got := albumTitles(e.jsonAs(anna, "getAlbumList2", "type", "starred"), "albumList2"); got != "" || albumTitles(e.jsonAs(anna, "getAlbumList2", "type", "highest"), "albumList2") != "" {
		t.Errorf("anna starred = %s", got)
	}
	// Starred albums carry the date, play counts are the person's own.
	for _, a := range e.ok("getAlbumList2", "type", "alphabeticalByName").obj("albumList2").list("album") {
		switch a.str("name") {
		case "Hits":
			if a.str("starred") == "" {
				t.Errorf("Hits not starred: %v", a)
			}
		case "Abbey Road":
			if a.num("playCount") != 2 || a.str("starred") != "" || a.str("played") == "" {
				t.Errorf("Abbey Road: %v", a)
			}
		}
	}
}

func TestRandomSongs(t *testing.T) {
	e := newEnv(t)
	seen := map[string]bool{}
	for i := 0; i < 10; i++ {
		songs := e.ok("getRandomSongs", "size", "3").obj("randomSongs").list("song")
		if len(songs) != 3 {
			t.Fatalf("got %d songs", len(songs))
		}
		ids := map[string]bool{}
		for _, s := range songs {
			if ids[s.str("id")] {
				t.Errorf("duplicate %s in one answer", s.str("id"))
			}
			ids[s.str("id")] = true
			seen[s.str("id")] = true
		}
	}
	if len(seen) < 5 {
		t.Errorf("only %d different songs in 10 draws of 3 from 9", len(seen))
	}
	// More than there are: everything once.
	if got := len(e.ok("getRandomSongs", "size", "500").obj("randomSongs").list("song")); got != 9 {
		t.Errorf("size 500 = %d", got)
	}
	// Default size is 10, size 0 is empty.
	if got := len(e.ok("getRandomSongs").obj("randomSongs").list("song")); got != 9 {
		t.Errorf("default size = %d", got)
	}
	if got := len(e.ok("getRandomSongs", "size", "0").obj("randomSongs").list("song")); got != 0 {
		t.Errorf("size 0 = %d", got)
	}
	// Filters.
	genre := e.ok("getRandomSongs", "size", "50", "genre", "rock").obj("randomSongs").list("song")
	if len(genre) != 2 || genre[0].str("genre") != "Rock" {
		t.Errorf("genre = %v", genre)
	}
	years := e.ok("getRandomSongs", "size", "50", "fromYear", "1990", "toYear", "1995").obj("randomSongs").list("song")
	if len(years) != 3 || years[0].str("album") != "Debut" {
		t.Errorf("years = %v", titles(years))
	}
	if got := len(e.ok("getRandomSongs", "size", "50", "fromYear", "2000").obj("randomSongs").list("song")); got != 2 {
		t.Errorf("fromYear only = %d", got)
	}
	if got := len(e.ok("getRandomSongs", "size", "50", "toYear", "1969").obj("randomSongs").list("song")); got != 2 {
		t.Errorf("toYear only = %d", got)
	}
	if got := len(e.ok("getRandomSongs", "size", "50", "genre", "Pop", "fromYear", "1990", "toYear", "1995").obj("randomSongs").list("song")); got != 0 {
		t.Errorf("genre and years = %d", got)
	}

	// With gaps in the id range (removed songs) the draw still finds enough
	// songs, because it draws more numbers than it needs.
	e.exec(`DELETE FROM tracks WHERE title IN ('Crying', 'Joga', 'Something')`)
	for i := 0; i < 10; i++ {
		songs := e.ok("getRandomSongs", "size", "3").obj("randomSongs").list("song")
		if len(songs) != 3 {
			t.Fatalf("with gaps: %d songs", len(songs))
		}
	}
}

func TestRandomTrackIDsLargeLibrary(t *testing.T) {
	e := newEnv(t)
	// Many rows, no sort over the table: a bulk insert stands in for 70,000 songs.
	e.exec(`
		INSERT INTO tracks (path, size, mtime_us, title, album_id, artist_id, format, search_key)
		SELECT '/x/' || g, 1, 1, 't' || g, $1, $2, 'mp3', 't' || g FROM generate_series(1, 20000) g`, e.ids["Debut"], e.ids["Björk"])
	// A big gap in the id range.
	e.exec(`DELETE FROM tracks WHERE path LIKE '/x/%' AND id % 3 <> 0`)
	// The choice is spread over the whole range, not the lowest ids of each draw.
	spread := map[int64]bool{}
	for range 20 {
		got, err := e.srvForTest().randomTrackIDs(t.Context(), 5)
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range got {
			spread[id] = true
		}
	}
	if len(spread) < 60 {
		t.Errorf("20 draws of 5 gave only %d different songs", len(spread))
	}
	for _, size := range []int{1, 10, 500} {
		got, err := e.srvForTest().randomTrackIDs(t.Context(), size)
		if err != nil || len(got) != size {
			t.Fatalf("size %d: %d ids, %v", size, len(got), err)
		}
		seen := map[int64]bool{}
		for _, id := range got {
			if seen[id] {
				t.Errorf("duplicate id %d", id)
			}
			seen[id] = true
		}
	}
}

func TestSongsByGenre(t *testing.T) {
	e := newEnv(t)
	list := func(kv ...string) []obj { return e.ok("getSongsByGenre", kv...).obj("songsByGenre").list("song") }
	got := list("genre", "electronic", "count", "50")
	if join(titles(got)) != "Human Behaviour,Crying,Venus as a Boy,Hunter,Joga" {
		t.Errorf("songs = %v", titles(got))
	}
	if got := join(titles(list("genre", "Electronic", "count", "2", "offset", "3"))); got != "Hunter,Joga" {
		t.Errorf("count/offset = %s", got)
	}
	if got := len(list("genre", "Electronic")); got != 5 { // default count 10
		t.Errorf("default count = %d", got)
	}
	if got := len(list("genre", "Jazz")); got != 0 {
		t.Errorf("unknown genre = %d", got)
	}
	e.fail(CodeMissingParam, "getSongsByGenre")
}

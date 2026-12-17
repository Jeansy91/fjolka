package subsonic

import (
	"strconv"
	"strings"
	"testing"
)

func TestGetArtists(t *testing.T) {
	e := newEnv(t)
	a := e.ok("getArtists").obj("artists")
	if a.str("ignoredArticles") == "" {
		t.Error("no ignoredArticles")
	}
	var names []string
	letters := []string{}
	for _, idx := range a.list("index") {
		letters = append(letters, idx.str("name"))
		for _, ar := range idx.list("artist") {
			names = append(names, ar.str("name"))
			if !strings.HasPrefix(ar.str("id"), "ar-") || ar.num("albumCount") < 1 {
				t.Errorf("artist = %v", ar)
			}
		}
	}
	// "The Beatles" is filed under B (sort key without the article); only album
	// artists are listed, not Zed and Amy, who are on the compilation.
	if join(letters) != "B,V" || join(names) != "The Beatles,Björk,Various Artists" {
		t.Errorf("letters %v names %v", letters, names)
	}
	bjork := a.list("index")[0].list("artist")[1]
	if bjork.num("albumCount") != 2 || bjork.str("coverArt") != "ar-"+strings.TrimPrefix(bjork.str("id"), "ar-") {
		t.Errorf("björk = %v", bjork)
	}
	if r := e.ok("getArtists", "musicFolderId", "7").obj("artists"); len(r.list("index")) != 0 {
		t.Errorf("unknown folder: %v", r)
	}
	if r := e.ok("getArtists", "musicFolderId", "1").obj("artists"); len(r.list("index")) != 2 {
		t.Errorf("folder 1: %v", r)
	}
}

func TestGetIndexes(t *testing.T) {
	e := newEnv(t)
	x := e.ok("getIndexes").obj("indexes")
	if x.num("lastModified") <= 0 || x.str("ignoredArticles") == "" || len(x.list("index")) != 2 {
		t.Fatalf("indexes = %v", x)
	}
	first := x.list("index")[0].list("artist")[0]
	if first.str("name") != "The Beatles" || !strings.HasPrefix(first.str("id"), "ar-") {
		t.Errorf("first = %v", first)
	}
	// Nothing changed since: only lastModified comes back.
	last := x.num("lastModified")
	again := e.ok("getIndexes", "ifModifiedSince", itoa(last)).obj("indexes")
	if len(again.list("index")) != 0 || again.num("lastModified") != last {
		t.Errorf("unchanged: %v", again)
	}
	if n := len(e.ok("getIndexes", "ifModifiedSince", itoa(last-1)).obj("indexes").list("index")); n != 2 {
		t.Errorf("changed: %d indexes", n)
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

func TestGetArtistAndAlbum(t *testing.T) {
	e := newEnv(t)
	bjork := e.ids["Björk"]
	ar := e.ok("getArtist", "id", ids("ar", bjork)).obj("artist")
	if ar.str("name") != "Björk" || ar.num("albumCount") != 2 {
		t.Fatalf("artist = %v", ar)
	}
	albums := ar.list("album")
	if join(titles(albums)) != "Debut,Homogenic" { // oldest first
		t.Errorf("albums = %v", titles(albums))
	}
	debut := albums[0]
	if debut.str("id") != ids("al", e.ids["Debut"]) || debut.num("songCount") != 3 || debut.num("year") != 1993 ||
		debut.str("genre") != "Electronic" || debut.str("artistId") != ids("ar", bjork) || debut.str("artist") != "Björk" ||
		debut.num("duration") < 2 || debut.str("created") == "" || debut.str("coverArt") == "" {
		t.Errorf("debut = %v", debut)
	}
	if albums[1].str("coverArt") != "" {
		t.Errorf("Homogenic has no cover but coverArt = %q", albums[1].str("coverArt"))
	}

	// Songs, with a like and a play of the signed-in person.
	e.exec(`INSERT INTO likes (user_id, track_id) VALUES ($1, $2)`, e.user.ID, e.ids["Crying"])
	e.exec(`INSERT INTO album_likes (user_id, album_id) VALUES ($1, $2)`, e.user.ID, e.ids["Debut"])
	e.exec(`INSERT INTO artist_likes (user_id, artist_id) VALUES ($1, $2)`, e.user.ID, bjork)
	e.exec(`INSERT INTO album_ratings (user_id, album_id, rating) VALUES ($1, $2, 4)`, e.user.ID, e.ids["Debut"])
	e.exec(`INSERT INTO plays (user_id, track_id, title, artist, album, started_at, played_ms, duration_ms, skipped)
	        VALUES ($1, $2, 'Crying', 'Björk', 'Debut', now(), 1000, 1000, false)`, e.user.ID, e.ids["Crying"])
	al := e.ok("getAlbum", "id", ids("al", e.ids["Debut"])).obj("album")
	songs := al.list("song")
	if join(titles(songs)) != "Human Behaviour,Crying,Venus as a Boy" {
		t.Fatalf("songs = %v", titles(songs))
	}
	s := songs[1]
	if s.str("id") != ids("tr", e.ids["Crying"]) || s.str("parent") != al.str("id") || s["isDir"] != false || s.str("type") != "music" ||
		s.str("album") != "Debut" || s.str("artist") != "Björk" || s.num("track") != 2 || s.num("year") != 1993 || s.str("genre") != "Electronic" ||
		s.str("suffix") != "mp3" || s.str("contentType") != "audio/mpeg" || s.num("size") <= 0 || s.num("duration") != 1 ||
		s.num("bitRate") <= 0 || s.str("albumId") != al.str("id") || s.str("artistId") != ids("ar", bjork) ||
		s.str("coverArt") != al.str("coverArt") || s.str("starred") == "" || s.str("played") == "" || s.num("playCount") != 1 ||
		s.str("mediaType") != "song" || s.str("displayArtist") != "Björk" || s.num("samplingRate") <= 0 || s.num("channelCount") <= 0 {
		t.Errorf("song = %v", s)
	}
	if !strings.HasPrefix(s.str("path"), "Björk/Debut/") || !strings.HasSuffix(s.str("path"), ".mp3") || strings.Contains(s.str("path"), e.root) {
		t.Errorf("path = %q", s.str("path"))
	}
	if _, has := s["bpm"]; !has {
		t.Error("no bpm")
	}
	if songs[0].str("starred") != "" || songs[0].str("played") != "" {
		t.Errorf("first song = %v", songs[0])
	}
	if al.str("starred") == "" || al.num("userRating") != 4 || al.num("playCount") != 1 || al.str("musicBrainzId") != "" {
		t.Errorf("album = %v", al)
	}
	if list := al.list("artists"); len(list) != 1 || list[0].str("name") != "Björk" {
		t.Errorf("album artists = %v", list)
	}

	// The compilation is by Various Artists; the songs have their own artists.
	e.exec(`UPDATE albums SET compilation = true WHERE id = $1`, e.ids["Hits"]) // ffmpeg can't write the tag
	hits := e.ok("getAlbum", "id", ids("al", e.ids["Hits"])).obj("album")
	if hits["isCompilation"] != true || hits.str("artist") != "Various Artists" {
		t.Errorf("hits = %v", hits)
	}
	if s := hits.list("song")[0]; s.str("artist") != "Zed" || s.str("displayAlbumArtist") != "Various Artists" ||
		s.list("albumArtists")[0].str("name") != "Various Artists" || s.list("artists")[0].str("name") != "Zed" {
		t.Errorf("compilation song = %v", s)
	}
	// FLAC.
	ab := e.ok("getAlbum", "id", ids("al", e.ids["Abbey Road"])).obj("album").list("song")[0]
	if ab.str("suffix") != "flac" || ab.str("contentType") != "audio/flac" || ab.num("discNumber") != 1 {
		t.Errorf("flac song = %v", ab)
	}

	song := e.ok("getSong", "id", ids("tr", e.ids["Crying"])).obj("song")
	if song.str("title") != "Crying" || song.str("starred") == "" {
		t.Errorf("getSong = %v", song)
	}
	// Likes are per person.
	other := e.jsonAs(e.tokenAuth("anna", e.annaPW), "getSong", "id", ids("tr", e.ids["Crying"])).obj("song")
	if other.str("starred") != "" || other.num("playCount") != 0 {
		t.Errorf("anna's view of the song = %v", other)
	}

	// Errors.
	e.fail(CodeMissingParam, "getArtist")
	e.fail(CodeNotFound, "getArtist", "id", "ar-999999")
	e.fail(CodeNotFound, "getArtist", "id", ids("al", e.ids["Debut"])) // wrong kind
	e.fail(CodeNotFound, "getArtist", "id", "garbage")
	e.fail(CodeNotFound, "getAlbum", "id", "al-999999")
	e.fail(CodeNotFound, "getSong", "id", "tr-999999")
	e.fail(CodeNotFound, "getArtist", "id", ids("ar", e.ids["Zed"])) // only on a compilation: no albums of their own
}

func TestGetMusicDirectory(t *testing.T) {
	e := newEnv(t)
	root := e.ok("getMusicDirectory", "id", "1").obj("directory")
	if root.str("id") != "1" || len(root.list("child")) != 3 || root.list("child")[0]["isDir"] != true || root.list("child")[0].str("title") != "The Beatles" {
		t.Errorf("root = %v", root)
	}
	dir := e.ok("getMusicDirectory", "id", ids("ar", e.ids["Björk"])).obj("directory")
	kids := dir.list("child")
	if dir.str("name") != "Björk" || len(kids) != 2 || kids[0]["isDir"] != true || kids[0].str("title") != "Debut" ||
		kids[0].str("parent") != dir.str("id") || kids[0].str("artist") != "Björk" || kids[0].str("coverArt") == "" {
		t.Errorf("artist dir = %v", dir)
	}
	al := e.ok("getMusicDirectory", "id", ids("al", e.ids["Debut"])).obj("directory")
	if al.str("name") != "Debut" || al.str("parent") != ids("ar", e.ids["Björk"]) || len(al.list("child")) != 3 || al.list("child")[0]["isDir"] != false {
		t.Errorf("album dir = %v", al)
	}
	e.fail(CodeMissingParam, "getMusicDirectory")
	e.fail(CodeNotFound, "getMusicDirectory", "id", "tr-1")
	e.fail(CodeNotFound, "getMusicDirectory", "id", "al-999999")
}

func TestGetGenres(t *testing.T) {
	e := newEnv(t)
	got := map[string][2]int{}
	for _, g := range e.ok("getGenres").obj("genres").list("genre") {
		got[g.str("value")] = [2]int{g.num("songCount"), g.num("albumCount")}
	}
	// "Electronic" and "electronic" are one genre: 3 + 2 songs on 2 albums.
	if len(got) != 3 || got["Electronic"] != [2]int{5, 2} || got["Rock"] != [2]int{2, 1} || got["Pop"] != [2]int{2, 1} {
		t.Errorf("genres = %v", got)
	}
}

func TestInfo(t *testing.T) {
	e := newEnv(t)
	bjork := ids("ar", e.ids["Björk"])
	// Without collected information there is only the MusicBrainz id (none here).
	info := e.ok("getArtistInfo2", "id", bjork).obj("artistInfo2")
	if info.str("biography") != "" || len(info.list("similarArtist")) != 0 {
		t.Errorf("empty info = %v", info)
	}

	e.exec(`UPDATE artists SET mbid = '87c5dedd-371d-4a53-9f7f-80522fb7f3cb' WHERE id = $1`, e.ids["Björk"])
	e.exec(`INSERT INTO artist_info (artist_id, bio_de, bio_en, image_source, image_path, image_url)
	        VALUES ($1, 'Isländische Sängerin.', 'Icelandic singer.', 'fanart', 'x.jpg', 'https://assets.example/bjork.jpg')`, e.ids["Björk"])
	e.exec(`INSERT INTO artist_similarity (artist_id, source, similar_key, similar_name, similar_artist_id, score)
	        VALUES ($1, 'local', 'the beatles', 'The Beatles', $2, 0.8), ($1, 'local', 'faye wong', 'Faye Wong', NULL, 0.7)`, e.ids["Björk"], e.ids["The Beatles"])
	for _, m := range []string{"getArtistInfo2", "getArtistInfo"} {
		info := e.ok(m, "id", bjork).obj(strings.Replace("artistInfoX", "X", map[string]string{"getArtistInfo2": "2", "getArtistInfo": ""}[m], 1))
		if info.str("biography") != "Icelandic singer." || info.str("musicBrainzId") != "87c5dedd-371d-4a53-9f7f-80522fb7f3cb" ||
			info.str("largeImageUrl") != "https://assets.example/bjork.jpg" || info.str("smallImageUrl") == "" {
			t.Errorf("%s = %v", m, info)
		}
		// Only similar artists in this library are listed.
		sim := info.list("similarArtist")
		if len(sim) != 1 || sim[0].str("name") != "The Beatles" || sim[0].str("id") != ids("ar", e.ids["The Beatles"]) {
			t.Errorf("%s similar = %v", m, sim)
		}
	}
	// includeNotPresent adds the artists that are not in the library, with a name only.
	sim := e.ok("getArtistInfo2", "id", bjork, "includeNotPresent", "true").obj("artistInfo2").list("similarArtist")
	if len(sim) != 2 || sim[0].str("name") != "The Beatles" || sim[1].str("name") != "Faye Wong" || sim[1].str("id") != "" {
		t.Errorf("includeNotPresent = %v", sim)
	}
	if sim := e.ok("getArtistInfo", "id", bjork, "includeNotPresent", "true", "count", "1").obj("artistInfo").list("similarArtist"); len(sim) != 1 || sim[0].str("name") != "The Beatles" {
		t.Errorf("includeNotPresent, count=1 = %v", sim)
	}
	// German bio for German clients.
	_, body := e.rawAs(e.authParams(), "getArtistInfo2", "f", "json", "id", bjork)
	if strings.Contains(string(body), "Isländische") {
		t.Error("German bio without asking")
	}
	// count=0 skips the similar artists.
	if n := len(e.ok("getArtistInfo2", "id", bjork, "count", "0").obj("artistInfo2").list("similarArtist")); n != 0 {
		t.Errorf("count=0: %d", n)
	}
	e.fail(CodeNotFound, "getArtistInfo2", "id", "ar-999999")
	e.fail(CodeMissingParam, "getArtistInfo")

	e.exec(`UPDATE albums SET mbid = '11111111-2222-3333-4444-555555555555', art_url = 'https://caa.example/1.jpg' WHERE id = $1`, e.ids["Debut"])
	for _, m := range []string{"getAlbumInfo", "getAlbumInfo2"} {
		ai := e.ok(m, "id", ids("al", e.ids["Debut"])).obj("albumInfo")
		if ai.str("musicBrainzId") != "11111111-2222-3333-4444-555555555555" || ai.str("largeImageUrl") != "https://caa.example/1.jpg" || ai.str("notes") != "" {
			t.Errorf("%s = %v", m, ai)
		}
	}
	e.fail(CodeNotFound, "getAlbumInfo2", "id", "al-999999")
}

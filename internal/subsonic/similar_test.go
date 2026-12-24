package subsonic

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/jeansy91/fjolka/internal/discovery"
)

func songIDs(items []obj) []string {
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.str("id")
	}
	return out
}

func TestSimilarSongsLeaveOutDislikes(t *testing.T) {
	e := newEnv(t)
	hunter, crying := ids("tr", e.ids["Hunter"]), e.ids["Crying"]
	e.exec(`INSERT INTO dislikes (user_id, track_id) VALUES ($1, $2)`, e.user.ID, crying)
	list := songIDs(e.ok("getSimilarSongs", "id", hunter).obj("similarSongs").list("song"))
	if len(list) != 8 || slices.Contains(list, ids("tr", crying)) {
		t.Errorf("similar songs = %v", list)
	}
	// A radio started from the disliked song still plays it.
	list = songIDs(e.ok("getSimilarSongs", "id", ids("tr", crying)).obj("similarSongs").list("song"))
	if len(list) == 0 || list[0] != ids("tr", crying) {
		t.Errorf("radio of the disliked song = %v", list)
	}
}

func TestSimilarSongs(t *testing.T) {
	e := newEnv(t)
	hunter := ids("tr", e.ids["Hunter"])
	e.exec(`INSERT INTO likes (user_id, track_id) VALUES ($1, $2)`, e.user.ID, e.ids["Crying"])
	e.exec(`INSERT INTO track_ratings (user_id, track_id, rating) VALUES ($1, $2, 4)`, e.user.ID, e.ids["Crying"])

	// A song radio starts with the song itself, like the web radio, and has
	// each song once, with the person's star and rating.
	for _, m := range []string{"getSimilarSongs", "getSimilarSongs2"} {
		list := e.ok(m, "id", hunter, "count", "6").obj(strings.Replace("similarSongsX", "X", map[string]string{"getSimilarSongs": "", "getSimilarSongs2": "2"}[m], 1)).list("song")
		if len(list) != 6 || list[0].str("id") != hunter {
			t.Fatalf("%s = %v", m, songIDs(list))
		}
		seen := map[string]bool{}
		for _, s := range list {
			if seen[s.str("id")] {
				t.Errorf("%s: %s twice", m, s.str("id"))
			}
			seen[s.str("id")] = true
			if s.str("id") == ids("tr", e.ids["Crying"]) && (s.str("starred") == "" || s.num("userRating") != 4) {
				t.Errorf("%s: Crying without star and rating: %v", m, s)
			}
		}
	}
	// count is respected; more than one round of the engine (50) is no problem.
	if n := len(e.ok("getSimilarSongs", "id", hunter, "count", "2").obj("similarSongs").list("song")); n != 2 {
		t.Errorf("count=2: %d", n)
	}
	// The default is 50, and there are only 9 songs, each once.
	if n := len(e.ok("getSimilarSongs", "id", hunter).obj("similarSongs").list("song")); n != 9 {
		t.Errorf("default count: %d", n)
	}
	if n := len(e.ok("getSimilarSongs", "id", hunter, "count", "0").obj("similarSongs").list("song")); n != 0 {
		t.Errorf("count=0: %d", n)
	}

	// An artist radio, and an album radio (the artist of the album; a
	// compilation starts from its first song).
	bjork := e.ok("getSimilarSongs2", "id", ids("ar", e.ids["Björk"]), "count", "4").obj("similarSongs2").list("song")
	if len(bjork) != 4 {
		t.Errorf("artist radio = %v", songIDs(bjork))
	}
	if n := len(e.ok("getSimilarSongs", "id", ids("al", e.ids["Debut"]), "count", "3").obj("similarSongs").list("song")); n != 3 {
		t.Errorf("album radio: %d", n)
	}
	e.exec(`UPDATE albums SET compilation = true WHERE id = $1`, e.ids["Hits"])
	hits := e.ok("getSimilarSongs", "id", ids("al", e.ids["Hits"]), "count", "3").obj("similarSongs").list("song")
	if len(hits) != 3 || hits[0].str("id") != ids("tr", e.ids["Zed Song"]) {
		t.Errorf("compilation radio = %v, zed %d, amy %d", songIDs(hits), e.ids["Zed Song"], e.ids["Amy Song"])
	}

	e.fail(CodeNotFound, "getSimilarSongs", "id", "tr-99999")
	e.fail(CodeNotFound, "getSimilarSongs2", "id", "ar-99999")
	e.fail(CodeNotFound, "getSimilarSongs", "id", "al-99999")
	e.fail(CodeNotFound, "getSimilarSongs", "id", "pl-1")
	e.fail(CodeNotFound, "getSimilarSongs", "id", "nonsense")
	e.fail(CodeMissingParam, "getSimilarSongs")
}

// recordingRadio notes the requests of the engine and answers with no songs.
type recordingRadio struct {
	seeds []discovery.Seed
	opts  []discovery.Options
	users []int64
}

func (r *recordingRadio) Radio(_ context.Context, user int64, seed discovery.Seed, o discovery.Options) ([]discovery.Pick, error) {
	r.seeds, r.opts, r.users = append(r.seeds, seed), append(r.opts, o), append(r.users, user)
	return nil, nil
}

// The request reaches the engine with the person, their discovery range and the seed kind.
func TestSimilarSongsOptions(t *testing.T) {
	e := newEnv(t)
	rec := &recordingRadio{}
	e.inner.radio = rec
	e.exec(`UPDATE users SET discovery_range = 3 WHERE id = $1`, e.anna.ID)
	r := e.jsonAs(e.tokenAuth("anna", e.annaPW), "getSimilarSongs2", "id", ids("ar", e.ids["Björk"]))
	if r.str("status") != "ok" || len(rec.seeds) != 1 {
		t.Fatalf("%v, calls %d", r, len(rec.seeds))
	}
	if rec.seeds[0] != (discovery.Seed{Kind: discovery.KindArtist, ID: e.ids["Björk"]}) || rec.opts[0].Range != 3 ||
		rec.opts[0].Limit != discovery.MaxLimit || rec.users[0] != e.anna.ID {
		t.Errorf("radio called with %+v %+v user %d", rec.seeds[0], rec.opts[0], rec.users[0])
	}
	e.ok("getSimilarSongs", "id", ids("tr", e.ids["Hunter"]))
	if rec.seeds[1] != (discovery.Seed{Kind: discovery.KindTrack, ID: e.ids["Hunter"]}) || rec.opts[1].Range != e.user.DiscoveryRange {
		t.Errorf("song radio called with %+v %+v", rec.seeds[1], rec.opts[1])
	}
	// Without an engine the answer is an empty list.
	e.inner.radio = nil
	if n := len(e.ok("getSimilarSongs", "id", ids("tr", e.ids["Hunter"])).obj("similarSongs").list("song")); n != 0 {
		t.Errorf("no engine: %d", n)
	}
}

func TestSimilarSongsLongList(t *testing.T) {
	e := newEnv(t)
	// 120 more songs by 12 artists, so that a list longer than one round of the engine is possible.
	e.exec(`INSERT INTO artists (name, name_key, sort_key, search_key) SELECT 'Gen ' || g, 'gen ' || g, 'gen ' || g, 'gen ' || g FROM generate_series(1, 12) g`)
	e.exec(`INSERT INTO albums (artist_id, title, album_key, sort_key, search_key, year)
	        SELECT id, 'Album ' || name, 'album ' || name, 'album ' || name, 'album ' || name, 2000 FROM artists WHERE name LIKE 'Gen %'`)
	e.exec(`INSERT INTO tracks (album_id, artist_id, title, search_key, track_no, duration_ms, path, format, size, mtime_us)
	        SELECT al.id, al.artist_id, 'Song ' || n, 'song ' || n, n, 1000, '/x/' || al.id || '/' || n || '.mp3', 'mp3', 1, 0
	          FROM albums al, generate_series(1, 10) n WHERE al.title LIKE 'Album Gen %'`)
	list := e.ok("getSimilarSongs", "id", ids("tr", e.ids["Hunter"]), "count", "120").obj("similarSongs").list("song")
	if len(list) != 120 {
		t.Fatalf("got %d songs", len(list))
	}
	seen := map[string]bool{}
	for _, s := range list {
		if seen[s.str("id")] {
			t.Fatalf("%s twice", s.str("id"))
		}
		seen[s.str("id")] = true
	}
	if list[0].str("id") != ids("tr", e.ids["Hunter"]) {
		t.Errorf("first = %s", list[0].str("id"))
	}
	// More than the maximum is cut to it.
	if n := len(e.ok("getSimilarSongs", "id", ids("tr", e.ids["Hunter"]), "count", "9999").obj("similarSongs").list("song")); n != 129 {
		t.Errorf("count=9999: %d", n)
	}
}

func TestTopSongs(t *testing.T) {
	e := newEnv(t)
	play := func(user int64, track string, n int) {
		e.exec(`INSERT INTO plays (user_id, track_id, title, artist, album, started_at, played_ms, duration_ms, skipped)
		        SELECT $1, $2, 'x', 'x', 'x', now(), 1000, 1000, false FROM generate_series(1, $3)`, user, e.ids[track], n)
	}
	top := func(kv ...string) []string {
		return titles(e.ok("getTopSongs", kv...).obj("topSongs").list("song"))
	}
	// Without plays: album order (Debut 1993 before Homogenic 1997).
	if got := join(top("artist", "Björk")); got != "Human Behaviour,Crying,Venus as a Boy,Hunter,Joga" {
		t.Errorf("no plays = %s", got)
	}
	// Other people's plays count after the person's own.
	play(e.anna.ID, "Joga", 5)
	play(e.anna.ID, "Hunter", 2)
	if got := join(top("artist", "bjork")); got != "Joga,Hunter,Human Behaviour,Crying,Venus as a Boy" {
		t.Errorf("others' plays = %s", got)
	}
	play(e.user.ID, "Crying", 1)
	e.exec(`INSERT INTO plays (user_id, track_id, title, artist, album, started_at, played_ms, duration_ms, skipped)
	        VALUES ($1, $2, 'x', 'x', 'x', now(), 10, 1000, true)`, e.user.ID, e.ids["Hunter"])
	if got := join(top("artist", "Björk")); got != "Crying,Joga,Hunter,Human Behaviour,Venus as a Boy" {
		t.Errorf("own plays first (skips don't count) = %s", got)
	}
	// ListenBrainz listens decide among songs nobody played.
	e.exec(`INSERT INTO track_popularity (track_id, listeners, listens, source) VALUES ($1, 10, 500, 'listenbrainz')`, e.ids["Venus as a Boy"])
	if got := join(top("artist", "Björk", "count", "4")); got != "Crying,Joga,Hunter,Venus as a Boy" {
		t.Errorf("popularity, count=4 = %s", got)
	}
	// Song entries carry the person's star; the artist is found by track artist (a compilation's guest).
	e.exec(`INSERT INTO likes (user_id, track_id) VALUES ($1, $2)`, e.user.ID, e.ids["Crying"])
	if s := e.ok("getTopSongs", "artist", "Björk", "count", "1").obj("topSongs").list("song"); len(s) != 1 || s[0].str("starred") == "" {
		t.Errorf("starred = %v", s)
	}
	if got := join(top("artist", "Zed")); got != "Zed Song" {
		t.Errorf("guest artist = %s", got)
	}
	// An unknown artist has no songs; the artist is required.
	if got := top("artist", "Nobody"); len(got) != 0 {
		t.Errorf("unknown artist = %v", got)
	}
	if got := top("artist", "Björk", "count", "0"); len(got) != 0 {
		t.Errorf("count=0 = %v", got)
	}
	e.fail(CodeMissingParam, "getTopSongs")
}

func TestUnsupportedLists(t *testing.T) {
	e := newEnv(t)
	for m, key := range map[string]string{
		"getInternetRadioStations": "internetRadioStations", "getPodcasts": "podcasts", "getNewestPodcasts": "newestPodcasts",
		"getShares": "shares", "getChatMessages": "chatMessages",
	} {
		r := e.ok(m)
		if _, ok := r[key]; !ok {
			t.Errorf("%s: no %s in %v", m, key, r)
		}
	}
	// Unknown methods are error 0, also with a made-up case.
	e.fail(CodeGeneric, "createShare")
	e.fail(CodeGeneric, "getpodcasts")
}

// JSON answers never contain null: apps expect a list or no key at all, and
// many of them crash on null.
func TestJSONHasNoNull(t *testing.T) {
	e := newEnv(t)
	bjork, debut := ids("ar", e.ids["Björk"]), ids("al", e.ids["Debut"])
	nothing := "ar-999999"
	e.exec(`INSERT INTO artist_similarity (artist_id, source, similar_key, similar_name, similar_artist_id, score) VALUES ($1, 'local', 'faye wong', 'Faye Wong', NULL, 0.7)`, e.ids["Björk"])
	calls := [][]string{
		{"ping"}, {"getLicense"}, {"getOpenSubsonicExtensions"}, {"getMusicFolders"}, {"getIndexes"}, {"getArtists"}, {"getGenres"},
		{"getArtist", "id", bjork}, {"getAlbum", "id", debut}, {"getMusicDirectory", "id", bjork}, {"getMusicDirectory", "id", debut},
		{"getSong", "id", ids("tr", e.ids["Crying"])},
		{"getAlbumList", "type", "starred"}, {"getAlbumList2", "type", "frequent"}, {"getRandomSongs"}, {"getSongsByGenre", "genre", "nothing"},
		{"search3", "query", "zzzz"}, {"search2", "query", "zzzz"}, {"search", "any", "zzzz"}, {"search3", "query", ""},
		{"getStarred"}, {"getStarred2"}, {"getNowPlaying"}, {"getPlaylists"}, {"getPlayQueue"}, {"getBookmarks"}, {"getUsers"}, {"getUser"},
		{"getArtistInfo", "id", bjork, "includeNotPresent", "true"}, {"getArtistInfo2", "id", bjork, "includeNotPresent", "true"},
		{"getAlbumInfo2", "id", debut}, {"getLyricsBySongId", "id", ids("tr", e.ids["Crying"])}, {"getLyrics", "artist", "x", "title", "y"},
		{"getSimilarSongs", "id", ids("tr", e.ids["Hunter"])}, {"getSimilarSongs2", "id", bjork}, {"getTopSongs", "artist", "Nobody"},
		{"getInternetRadioStations"}, {"getPodcasts"}, {"getShares"}, {"getChatMessages"},
		{"getArtist", "id", nothing}, {"nonexistentMethod"},
	}
	for _, c := range calls {
		_, body := e.rawAs(e.authParams(), c[0], append([]string{"f", "json"}, c[1:]...)...)
		if strings.Contains(string(body), "null") {
			t.Errorf("%v contains null: %s", c, body)
		}
	}
}

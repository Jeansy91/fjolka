package subsonic

import (
	"context"
	"net/url"
	"testing"
	"time"
)

func TestStarRemovesDislike(t *testing.T) {
	e := newEnv(t)
	for _, u := range []int64{e.user.ID, e.anna.ID} {
		e.exec(`INSERT INTO dislikes (user_id, track_id) VALUES ($1, $2)`, u, e.ids["Crying"])
	}
	e.fail(CodeNotFound, "star", "id", "tr-99999")
	e.ok("star", "id", ids("tr", e.ids["Crying"]))
	if n := count(e, `SELECT count(*) FROM likes WHERE user_id = $1`, e.user.ID); n != 1 {
		t.Errorf("likes = %d", n)
	}
	if n := count(e, `SELECT count(*) FROM dislikes WHERE user_id = $1`, e.user.ID); n != 0 {
		t.Errorf("dislikes = %d", n)
	}
	if n := count(e, `SELECT count(*) FROM dislikes WHERE user_id = $1`, e.anna.ID); n != 1 {
		t.Errorf("anna's dislikes = %d", n)
	}
}

func TestStarAndUnstar(t *testing.T) {
	e := newEnv(t)
	song, album, artist := ids("tr", e.ids["Crying"]), ids("al", e.ids["Debut"]), ids("ar", e.ids["Björk"])

	e.fail(CodeMissingParam, "star")
	e.fail(CodeNotFound, "star", "id", "xx-1")
	e.fail(CodeNotFound, "star", "id", "nonsense")

	// An unknown id fails the whole request: nothing is starred.
	e.failQ(CodeNotFound, "star", url.Values{"id": {song}, "albumId": {"al-99999"}})
	if n := count(e, `SELECT count(*) FROM likes`); n != 0 {
		t.Fatalf("likes after failed star = %d", n)
	}

	// Songs are the likes of the web app; albums and artists have their own.
	e.ok("star", "id", song, "albumId", album, "artistId", artist)
	if n := count(e, `SELECT count(*) FROM likes WHERE user_id = $1 AND track_id = $2`, e.user.ID, e.ids["Crying"]); n != 1 {
		t.Errorf("song like = %d", n)
	}
	if got := e.ok("getSong", "id", song).obj("song").str("starred"); got == "" {
		t.Error("song not starred")
	}
	if got := e.ok("getAlbum", "id", album).obj("album").str("starred"); got == "" {
		t.Error("album not starred")
	}
	if got := e.ok("getArtist", "id", artist).obj("artist").str("starred"); got == "" {
		t.Error("artist not starred")
	}
	// A liked song doesn't star its album.
	if got := e.ok("getAlbum", "id", ids("al", e.ids["Homogenic"])).obj("album").str("starred"); got != "" {
		t.Error("other album starred")
	}
	// Starring again keeps the first date.
	var before time.Time
	if err := e.pool.QueryRow(context.Background(), `SELECT created_at FROM likes WHERE user_id = $1`, e.user.ID).Scan(&before); err != nil {
		t.Fatal(err)
	}
	e.ok("star", "id", song)
	var after time.Time
	if err := e.pool.QueryRow(context.Background(), `SELECT created_at FROM likes WHERE user_id = $1`, e.user.ID).Scan(&after); err != nil || !after.Equal(before) {
		t.Errorf("date changed: %v -> %v (%v)", before, after, err)
	}
	// Albums and artists in "id" (folder-style apps) work, several ids at once.
	e.okQ("star", url.Values{"id": {ids("al", e.ids["Homogenic"]), ids("tr", e.ids["Hunter"]), ids("tr", e.ids["Hunter"])}})
	if n := count(e, `SELECT count(*) FROM album_likes`); n != 2 {
		t.Errorf("album likes = %d", n)
	}
	// Others don't see my stars.
	anna := e.tokenAuth("anna", e.annaPW)
	if got := e.jsonAs(anna, "getSong", "id", song).obj("song").str("starred"); got != "" {
		t.Error("anna sees my star")
	}

	e.ok("unstar", "id", song, "albumId", album, "artistId", artist)
	e.okQ("unstar", url.Values{"id": {ids("tr", e.ids["Hunter"]), "al-99999"}}) // unknown ids are no error here
	if n := count(e, `SELECT (SELECT count(*) FROM likes) + (SELECT count(*) FROM artist_likes)`); n != 0 {
		t.Errorf("likes left = %d", n)
	}
	if n := count(e, `SELECT count(*) FROM album_likes`); n != 1 { // Homogenic
		t.Errorf("album likes left = %d", n)
	}
	e.fail(CodeMissingParam, "unstar")

	tooMany := make([]string, maxRequestIDs+1)
	for i := range tooMany {
		tooMany[i] = song
	}
	e.failQ(CodeGeneric, "star", url.Values{"id": tooMany})
}

func count(e *env, sql string, args ...any) int {
	e.t.Helper()
	var n int
	if err := e.pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func TestGetStarred(t *testing.T) {
	e := newEnv(t)
	for _, m := range []string{"getStarred", "getStarred2"} {
		r := e.ok(m).obj(map[string]string{"getStarred": "starred", "getStarred2": "starred2"}[m])
		if len(r.list("artist"))+len(r.list("album"))+len(r.list("song")) != 0 {
			t.Errorf("%s without stars = %v", m, r)
		}
	}
	// Newest first.
	e.exec(`INSERT INTO likes (user_id, track_id, created_at) VALUES ($1, $2, now() - interval '3 hours'), ($1, $3, now() - interval '1 hour'), ($1, $4, now() - interval '2 hours')`,
		e.user.ID, e.ids["Crying"], e.ids["Hunter"], e.ids["Come Together"])
	e.exec(`INSERT INTO album_likes (user_id, album_id, created_at) VALUES ($1, $2, now() - interval '1 hour'), ($1, $3, now())`, e.user.ID, e.ids["Debut"], e.ids["Abbey Road"])
	e.exec(`INSERT INTO artist_likes (user_id, artist_id) VALUES ($1, $2), ($1, $3)`, e.user.ID, e.ids["Björk"], e.ids["Zed"]) // Zed has no album
	e.exec(`INSERT INTO likes (user_id, track_id) VALUES ($1, $2)`, e.anna.ID, e.ids["Zed Song"])

	r := e.ok("getStarred2").obj("starred2")
	if join(titles(r.list("song"))) != "Hunter,Come Together,Crying" || join(titles(r.list("album"))) != "Abbey Road,Debut" ||
		join(titles(r.list("artist"))) != "Björk" { // artists without albums are not listed
		t.Errorf("getStarred2 = %v", r)
	}
	if r.list("song")[0].str("starred") == "" || r.list("album")[0].str("starred") == "" || r.list("artist")[0].str("starred") == "" {
		t.Errorf("no starred dates: %v", r)
	}
	f := e.ok("getStarred").obj("starred")
	if join(titles(f.list("song"))) != "Hunter,Come Together,Crying" || len(f.list("album")) != 2 || f.list("album")[0]["isDir"] != true ||
		join(titles(f.list("artist"))) != "Björk" {
		t.Errorf("getStarred = %v", f)
	}
	// Anna's list is her own.
	anna := e.tokenAuth("anna", e.annaPW)
	if got := e.jsonAs(anna, "getStarred2").obj("starred2"); join(titles(got.list("song"))) != "Zed Song" || len(got.list("album")) != 0 {
		t.Errorf("anna = %v", got)
	}
	if got := e.ok("getStarred2", "musicFolderId", "9").obj("starred2"); len(got.list("song")) != 0 {
		t.Errorf("unknown folder = %v", got)
	}
}

func TestSetRating(t *testing.T) {
	e := newEnv(t)
	song, album, artist := ids("tr", e.ids["Crying"]), ids("al", e.ids["Debut"]), ids("ar", e.ids["Björk"])
	for _, id := range []string{song, album, artist} {
		e.ok("setRating", "id", id, "rating", "4")
	}
	if got := e.ok("getSong", "id", song).obj("song").num("userRating"); got != 4 {
		t.Errorf("song rating = %d", got)
	}
	if got := e.ok("getAlbum", "id", album).obj("album"); got.num("userRating") != 4 || got.list("song")[1].num("userRating") != 4 {
		t.Errorf("album = %v", got)
	}
	ar := e.ok("getArtist", "id", artist).obj("artist")
	if ar.num("userRating") != 4 {
		t.Errorf("artist rating = %v", ar)
	}
	if got := e.ok("getMusicDirectory", "id", artist).obj("directory").list("child")[0]; got.num("userRating") != 4 {
		t.Errorf("directory album rating = %v", got)
	}
	if got := e.ok("getIndexes").obj("indexes").list("index"); len(got) == 0 {
		t.Error("no indexes")
	}
	// Rating again replaces; 0 removes.
	e.ok("setRating", "id", song, "rating", "2")
	if got := e.ok("getSong", "id", song).obj("song").num("userRating"); got != 2 {
		t.Errorf("changed rating = %d", got)
	}
	e.ok("setRating", "id", song, "rating", "0")
	if _, has := e.ok("getSong", "id", song).obj("song")["userRating"]; has {
		t.Error("rating not removed")
	}
	e.ok("setRating", "id", song, "rating", "0") // removing nothing is fine
	// Ratings are per person.
	anna := e.tokenAuth("anna", e.annaPW)
	if got := e.jsonAs(anna, "getAlbum", "id", album).obj("album").num("userRating"); got != 0 {
		t.Errorf("anna sees rating %d", got)
	}
	// Errors.
	e.fail(CodeMissingParam, "setRating", "rating", "3")
	e.fail(CodeMissingParam, "setRating", "id", song)
	e.fail(CodeGeneric, "setRating", "id", song, "rating", "6")
	e.fail(CodeGeneric, "setRating", "id", song, "rating", "-1")
	e.fail(CodeGeneric, "setRating", "id", song, "rating", "x")
	e.fail(CodeNotFound, "setRating", "id", "tr-99999", "rating", "3")
	e.fail(CodeNotFound, "setRating", "id", "tr-99999", "rating", "0")
	e.fail(CodeNotFound, "setRating", "id", "pl-1", "rating", "3")
	if n := count(e, `SELECT count(*) FROM track_ratings`); n != 0 {
		t.Errorf("track ratings = %d", n)
	}
}

func TestBookmarks(t *testing.T) {
	e := newEnv(t)
	if got := e.ok("getBookmarks").obj("bookmarks").list("bookmark"); len(got) != 0 {
		t.Fatalf("bookmarks = %v", got)
	}
	a, b := ids("tr", e.ids["Crying"]), ids("tr", e.ids["Hunter"])
	e.ok("createBookmark", "id", a, "position", "12345", "comment", "chapter 2")
	e.ok("createBookmark", "id", b, "position", "1")
	e.ok("createBookmark", "id", a, "position", "20000", "comment", "chapter 3") // replaces
	got := e.ok("getBookmarks").obj("bookmarks").list("bookmark")
	if len(got) != 2 || got[0].obj("entry").str("title") != "Crying" || got[0].num("position") != 20000 || got[0].str("username") != "jens" ||
		got[0].str("comment") != "chapter 3" || got[0].str("created") == "" || got[1].num("position") != 1 {
		t.Errorf("bookmarks = %v", got)
	}
	anna := e.tokenAuth("anna", e.annaPW)
	if got := e.jsonAs(anna, "getBookmarks").obj("bookmarks").list("bookmark"); len(got) != 0 {
		t.Errorf("anna sees %v", got)
	}
	e.ok("deleteBookmark", "id", a)
	e.fail(CodeNotFound, "deleteBookmark", "id", a)
	e.fail(CodeNotFound, "createBookmark", "id", "tr-99999", "position", "1")
	e.fail(CodeMissingParam, "createBookmark", "id", a)
	e.fail(CodeMissingParam, "deleteBookmark")
	if got := e.ok("getBookmarks").obj("bookmarks").list("bookmark"); len(got) != 1 {
		t.Errorf("bookmarks left = %v", got)
	}
}

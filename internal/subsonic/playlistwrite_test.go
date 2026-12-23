package subsonic

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// failMsg checks the code and the exact message of a refused call.
func failMsg(t *testing.T, e *env, code int, msg, method string, q url.Values) {
	t.Helper()
	r := e.jsonQ(method, q)
	if r.str("status") != "failed" || r.obj("error").num("code") != code || r.obj("error").str("message") != msg {
		brief := q.Encode()
		if len(brief) > 200 {
			brief = brief[:200]
		}
		t.Errorf("%s %s: want %d %q, got %v", method, brief, code, msg, r.obj("error"))
	}
}

// annasPlaylist makes a playlist of anna and returns its id.
func annasPlaylist(e *env, name string, public bool) string {
	e.t.Helper()
	var id int64
	if err := e.pool.QueryRow(context.Background(), `INSERT INTO playlists (user_id, name, public) VALUES ($1, $2, $3) RETURNING id`,
		e.anna.ID, name, public).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	return playlistID(id)
}

func positions(e *env, id string) []int {
	e.t.Helper()
	var out []int
	if err := e.pool.QueryRow(context.Background(), `SELECT coalesce(array_agg(position ORDER BY position), '{}') FROM playlist_tracks WHERE playlist_id = $1`,
		mustID(e.t, id)).Scan(&out); err != nil {
		e.t.Fatal(err)
	}
	return out
}

// TestPlaylistWriteErrors pins which error wins when a request has several.
func TestPlaylistWriteErrors(t *testing.T) {
	e := newEnv(t)
	tr := func(name string) string { return ids("tr", e.ids[name]) }
	mine := e.ok("createPlaylist", "name", "Mine").obj("playlist").str("id")
	private, public := annasPlaylist(e, "Private", false), annasPlaylist(e, "Public", true)
	long := strings.Repeat("x", maxPlaylistName+1)
	v := func(kv ...string) url.Values { return merge(url.Values{}, kv...) }

	const (
		noSong     = "Song not found"
		noList     = "Playlist not found"
		readonly   = "This playlist can't be changed"
		notChange  = "Only the owner can change a playlist"
		notDelete  = "Only the owner can delete a playlist"
		longName   = "The name is too long"
		noName     = "Required parameter is missing: name"
		noListID   = "Required parameter is missing: playlistId"
		badIndex   = "Invalid songIndexToRemove"
		badPublic  = "public must be true or false"
		longRemark = "The comment is too long"
	)

	// createPlaylist: the songs are checked before the playlist and the name.
	for _, q := range []url.Values{
		v("songId", "tr-99999"),
		v("songId", "tr-99999", "name", long),
		v("songId", "tr-99999", "playlistId", ""),
		v("songId", "tr-99999", "playlistId", "junk"),
		v("songId", "tr-99999", "playlistId", "mx-1"),
		v("songId", "tr-99999", "playlistId", "pl-99999"),
		v("songId", "tr-99999", "playlistId", private, "name", long),
		v("songId", "al-1", "playlistId", "junk"),
	} {
		failMsg(t, e, CodeNotFound, noSong, "createPlaylist", q)
	}
	failMsg(t, e, CodeMissingParam, noName, "createPlaylist", v())
	failMsg(t, e, CodeGeneric, longName, "createPlaylist", v("name", long))
	failMsg(t, e, CodeMissingParam, noListID, "createPlaylist", v("playlistId", "", "name", long))
	failMsg(t, e, CodeNotFound, noList, "createPlaylist", v("playlistId", "junk", "name", long))
	failMsg(t, e, CodeNotAuthorized, readonly, "createPlaylist", v("playlistId", "mx-1", "name", long))
	failMsg(t, e, CodeGeneric, longName, "createPlaylist", v("playlistId", private, "name", long))
	failMsg(t, e, CodeGeneric, longName, "createPlaylist", v("playlistId", "pl-99999", "name", long))
	failMsg(t, e, CodeNotFound, noList, "createPlaylist", v("playlistId", "pl-99999"))
	// A private playlist of somebody else answers like a missing one.
	failMsg(t, e, CodeNotFound, noList, "createPlaylist", v("playlistId", private))
	failMsg(t, e, CodeNotFound, noList, "createPlaylist", v("playlistId", private, "name", "x", "songId", tr("Hunter")))
	failMsg(t, e, CodeNotAuthorized, notChange, "createPlaylist", v("playlistId", public, "songId", tr("Hunter")))

	// updatePlaylist: the parameters are read first, then the playlist is
	// looked up, then the songs.
	failMsg(t, e, CodeNotAuthorized, readonly, "updatePlaylist", v("playlistId", "mx-1", "name", long))
	failMsg(t, e, CodeGeneric, longName, "updatePlaylist", v("playlistId", private, "name", long, "comment", strings.Repeat("x", maxPlaylistComment+1)))
	failMsg(t, e, CodeGeneric, longRemark, "updatePlaylist", v("playlistId", private, "comment", strings.Repeat("x", maxPlaylistComment+1), "public", "maybe"))
	failMsg(t, e, CodeGeneric, badPublic, "updatePlaylist", v("playlistId", private, "public", "maybe", "songIdToAdd", "junk"))
	failMsg(t, e, CodeNotFound, noSong, "updatePlaylist", v("playlistId", private, "songIdToAdd", "junk", "songIndexToRemove", "x"))
	failMsg(t, e, CodeGeneric, badIndex, "updatePlaylist", v("playlistId", private, "songIndexToRemove", "x"))
	failMsg(t, e, CodeNotFound, noList, "updatePlaylist", v("playlistId", "pl-99999", "songIdToAdd", "tr-99999"))
	failMsg(t, e, CodeNotFound, noList, "updatePlaylist", v("playlistId", private))
	failMsg(t, e, CodeNotFound, noList, "updatePlaylist", v("playlistId", private, "songIdToAdd", "tr-99999"))
	failMsg(t, e, CodeNotAuthorized, notChange, "updatePlaylist", v("playlistId", public, "songIdToAdd", "tr-99999"))
	failMsg(t, e, CodeNotAuthorized, notChange, "updatePlaylist", v("playlistId", public))
	failMsg(t, e, CodeNotFound, noSong, "updatePlaylist", v("playlistId", mine, "songIdToAdd", "tr-99999"))

	// deletePlaylist.
	failMsg(t, e, CodeNotAuthorized, readonly, "deletePlaylist", v("id", "mx-1"))
	failMsg(t, e, CodeNotFound, noList, "deletePlaylist", v("id", "pl-99999"))
	failMsg(t, e, CodeNotFound, noList, "deletePlaylist", v("id", private))
	failMsg(t, e, CodeNotAuthorized, notDelete, "deletePlaylist", v("id", public))
	if n := count(e, `SELECT count(*) FROM playlists`); n != 3 {
		t.Errorf("playlists = %d", n)
	}

	// The number of song ids is checked before the ids themselves. Over HTTP
	// net/url refuses that many parameters first, so this asks the parser.
	many := make([]string, maxPlaylistSongs+1)
	for i := range many {
		many[i] = "junk"
	}
	var apiErr *Error
	if _, err := songIDParams(&call{p: params{"songId": many}}, "songId"); !errors.As(err, &apiErr) || *apiErr != (Error{CodeGeneric, "Too many songs"}) {
		t.Errorf("too many songs: %v", err)
	}
	if _, err := songIDParams(&call{p: params{"songId": many[:maxPlaylistSongs]}}, "songId"); !errors.As(err, &apiErr) || apiErr.Message != noSong {
		t.Errorf("song ids at the limit: %v", err)
	}

	// The limit of playlists comes after the songs and the name, and doesn't
	// stop replacing the songs of an existing one.
	e.exec(`INSERT INTO playlists (user_id, name) SELECT $1, 'n' || g FROM generate_series(1, $2::int) g`, e.user.ID, maxPlaylists-1)
	failMsg(t, e, CodeGeneric, "Too many playlists", "createPlaylist", v("name", "one more", "songId", tr("Hunter")))
	failMsg(t, e, CodeNotFound, noSong, "createPlaylist", v("name", "one more", "songId", "tr-99999"))
	failMsg(t, e, CodeMissingParam, noName, "createPlaylist", v())
	e.okQ("createPlaylist", v("playlistId", mine, "songId", tr("Hunter")))
	if n := count(e, `SELECT count(*) FROM playlists WHERE user_id = $1`, e.user.ID); n != maxPlaylists {
		t.Errorf("own playlists = %d", n)
	}
}

// TestPlaylistWrites pins what the write endpoints store.
func TestPlaylistWrites(t *testing.T) {
	e := newEnv(t)
	tr := func(name string) string { return ids("tr", e.ids[name]) }
	id := e.okQ("createPlaylist", url.Values{"name": {"P"}, "songId": {tr("Crying"), tr("Hunter"), tr("Joga")}}).obj("playlist").str("id")
	n := mustID(t, id)
	old := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	age := func() { e.exec(`UPDATE playlists SET updated_at = $2 WHERE id = $1`, n, old) }
	touched := func(what string) {
		t.Helper()
		if count(e, `SELECT count(*) FROM playlists WHERE id = $1 AND updated_at > $2`, n, old) != 1 {
			t.Errorf("%s: updated_at not set", what)
		}
	}
	stored := func(want string) {
		t.Helper()
		var got string
		if err := e.pool.QueryRow(context.Background(), `SELECT concat_ws('|', name, comment, public, blend) FROM playlists WHERE id = $1`, n).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("stored %q, want %q", got, want)
		}
	}
	stored("P||f|t")

	// updated_at is set always, the suggestions switch stays.
	e.exec(`UPDATE playlists SET blend = false WHERE id = $1`, n)
	age()
	e.ok("updatePlaylist", "playlistId", id)
	touched("empty update")
	age()
	e.okQ("createPlaylist", url.Values{"playlistId": {id}, "name": {" "}, "songId": {tr("Crying"), tr("Hunter"), tr("Joga")}})
	touched("replace")
	stored("P||f|f")

	// Adds alone go after the last position and leave gaps as they are.
	e.exec(`UPDATE playlist_tracks SET position = position * 10 WHERE playlist_id = $1`, n)
	age()
	e.okQ("updatePlaylist", url.Values{"playlistId": {id}, "songIdToAdd": {tr("Something"), tr("Crying")}})
	touched("add")
	if got := positions(e, id); !slices.Equal(got, []int{0, 10, 20, 21, 22}) {
		t.Errorf("positions after add = %v", got)
	}
	// Any removal index, also one past the end, rewrites the list gap-free.
	e.ok("updatePlaylist", "playlistId", id, "songIndexToRemove", "99")
	if got := positions(e, id); !slices.Equal(got, []int{0, 1, 2, 3, 4}) {
		t.Errorf("positions after removal = %v", got)
	}

	// Everything in one call; indexes count the list as read, repeats count once.
	all := url.Values{
		"playlistId": {id}, "name": {" All "}, "comment": {" c "}, "public": {"1"},
		"songIndexToRemove": {"0", "2", "0"}, "songIdToAdd": {tr("Joga")},
	}
	e.okQ("updatePlaylist", all)
	if got := e.ok("getPlaylist", "id", id).obj("playlist"); entryTitles(got) != "Hunter,Something,Crying,Joga" {
		t.Errorf("songs = %q", entryTitles(got))
	}
	stored("All|c|t|f")

	// A refused call changes nothing.
	e.failQ(CodeNotFound, "updatePlaylist", url.Values{"playlistId": {id}, "name": {"no"}, "songIndexToRemove": {"0"}, "songIdToAdd": {"tr-99999"}})
	e.failQ(CodeNotFound, "createPlaylist", url.Values{"playlistId": {id}, "name": {"no"}, "songId": {"tr-99999"}})
	stored("All|c|t|f")
	if got := positions(e, id); len(got) != 4 {
		t.Errorf("positions = %v", got)
	}

	// A list at the limit: neither way of adding gets past it.
	e.exec(`DELETE FROM playlist_tracks WHERE playlist_id = $1`, n)
	e.exec(`INSERT INTO playlist_tracks (playlist_id, position, track_id) SELECT $1, g, $2 FROM generate_series(1, $3::int) g`, n, e.ids["Crying"], maxPlaylistSongs)
	age()
	const tooLong = "The playlist would get too long"
	failMsg(t, e, CodeGeneric, tooLong, "updatePlaylist", url.Values{"playlistId": {id}, "name": {"no"}, "songIdToAdd": {tr("Joga")}})
	failMsg(t, e, CodeGeneric, tooLong, "updatePlaylist", url.Values{
		"playlistId": {id}, "name": {"no"}, "songIndexToRemove": {strconv.Itoa(maxPlaylistSongs)}, "songIdToAdd": {tr("Joga")},
	})
	stored("All|c|t|f")
	if count(e, `SELECT count(*) FROM playlists WHERE id = $1 AND updated_at = $2`, n, old) != 1 {
		t.Errorf("refused call set updated_at")
	}
	e.ok("updatePlaylist", "playlistId", id, "songIndexToRemove", "0", "songIdToAdd", tr("Joga"))
	if count(e, `SELECT count(*) FROM playlist_tracks WHERE playlist_id = $1`, n) != maxPlaylistSongs {
		t.Errorf("swap at the limit failed")
	}
}

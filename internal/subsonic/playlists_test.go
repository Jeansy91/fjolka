package subsonic

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jeansy91/fjolka/internal/discovery"
	"github.com/jeansy91/fjolka/internal/library"
)

func entryTitles(p obj) string {
	var out []string
	for _, s := range p.list("entry") {
		out = append(out, s.str("title"))
	}
	return join(out)
}

func TestPlaylists(t *testing.T) {
	e := newEnv(t)
	tr := func(name string) string { return ids("tr", e.ids[name]) }
	anna := e.tokenAuth("anna", e.annaPW)
	annaQ := func(method string, q url.Values) obj {
		t.Helper()
		full := e.tokenAuth("anna", e.annaPW)
		full.Set("f", "json")
		for k, v := range q {
			full[k] = v
		}
		res, err := http.Get(e.url(method, full))
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, _ := io.ReadAll(res.Body)
		var out struct {
			R obj `json:"subsonic-response"`
		}
		if err := json.Unmarshal(body, &out); err != nil {
			t.Fatal(err)
		}
		return out.R
	}
	isErr := func(r obj, code int) bool { return r.str("status") == "failed" && r.obj("error").num("code") == code }

	if got := e.ok("getPlaylists").obj("playlists").list("playlist"); len(got) != 0 {
		t.Fatalf("playlists = %v", got)
	}
	// Create with songs, one of them twice. The first song's album has no
	// cover, so the playlist takes the cover of the next one.
	p := e.okQ("createPlaylist", url.Values{"name": {"  Road trip "}, "songId": {tr("Zed Song"), tr("Crying"), tr("Zed Song")}}).obj("playlist")
	id := p.str("id")
	if p.str("name") != "Road trip" || p.str("owner") != "jens" || entryTitles(p) != "Zed Song,Crying,Zed Song" || p.num("songCount") != 3 ||
		p.num("duration") != 3 || p["public"] != false || p["readonly"] == true || p.str("created") == "" || p.str("changed") == "" ||
		p.str("coverArt") != fmt.Sprintf("al-%d", e.ids["Debut"]) {
		t.Errorf("created = %v", p)
	}
	if !strings.HasPrefix(id, "pl-") {
		t.Fatalf("id = %q", id)
	}
	list := e.ok("getPlaylists").obj("playlists").list("playlist")
	if len(list) != 1 || list[0].str("id") != id || list[0].num("songCount") != 3 || list[0]["entry"] != nil {
		t.Errorf("list = %v", list)
	}
	// Songs carry the viewer's stars, like everywhere.
	e.ok("star", "id", tr("Crying"))
	if got := e.ok("getPlaylist", "id", id).obj("playlist").list("entry"); got[1].str("starred") == "" || got[0].str("starred") != "" || got[2].str("id") != tr("Zed Song") {
		t.Errorf("entries = %v", got)
	}

	// Name, comment, visibility.
	e.ok("updatePlaylist", "playlistId", id, "name", "Trip", "comment", "for the car", "public", "true")
	got := e.ok("getPlaylist", "id", id).obj("playlist")
	if got.str("name") != "Trip" || got.str("comment") != "for the car" || got["public"] != true || entryTitles(got) != "Zed Song,Crying,Zed Song" {
		t.Errorf("updated = %v", got)
	}
	e.ok("updatePlaylist", "playlistId", id, "comment", "") // an empty comment clears it
	if got := e.ok("getPlaylist", "id", id).obj("playlist"); got.str("comment") != "" || got.str("name") != "Trip" || got["public"] != true {
		t.Errorf("cleared = %v", got)
	}
	// Add: appended in order.
	e.okQ("updatePlaylist", url.Values{"playlistId": {id}, "songIdToAdd": {tr("Hunter"), tr("Joga")}})
	if got := e.ok("getPlaylist", "id", id).obj("playlist"); entryTitles(got) != "Zed Song,Crying,Zed Song,Hunter,Joga" || got.num("songCount") != 5 {
		t.Errorf("added = %v", got)
	}
	// Remove by index (as listed); out-of-range indexes are ignored.
	e.okQ("updatePlaylist", url.Values{"playlistId": {id}, "songIndexToRemove": {"0", "2", "99"}})
	if got := e.ok("getPlaylist", "id", id).obj("playlist"); entryTitles(got) != "Crying,Hunter,Joga" {
		t.Errorf("removed = %v", got)
	}
	// Removal and add together: removals first, then the new songs at the end.
	e.okQ("updatePlaylist", url.Values{"playlistId": {id}, "songIndexToRemove": {"1"}, "songIdToAdd": {tr("Come Together")}})
	if got := e.ok("getPlaylist", "id", id).obj("playlist"); entryTitles(got) != "Crying,Joga,Come Together" {
		t.Errorf("remove and add = %v", got)
	}
	// Positions stay gap-free after a rewrite.
	if n := count(e, `SELECT count(*) FROM playlist_tracks WHERE position BETWEEN 0 AND 2`); n != 3 {
		t.Errorf("positions = %d", n)
	}
	// A rename keeps the songs.
	e.ok("updatePlaylist", "playlistId", id, "name", "Drive")
	if got := e.ok("getPlaylist", "id", id).obj("playlist"); entryTitles(got) != "Crying,Joga,Come Together" {
		t.Errorf("renamed = %v", got)
	}
	e.failQ(CodeNotFound, "updatePlaylist", url.Values{"playlistId": {id}, "songIdToAdd": {tr("Hunter"), "tr-99999"}})
	e.fail(CodeGeneric, "updatePlaylist", "playlistId", id, "songIndexToRemove", "x")
	e.fail(CodeGeneric, "updatePlaylist", "playlistId", id, "songIndexToRemove", "-1")
	e.fail(CodeGeneric, "updatePlaylist", "playlistId", id, "public", "maybe")
	e.fail(CodeMissingParam, "updatePlaylist", "playlistId", id, "name", " ")
	e.fail(CodeGeneric, "updatePlaylist", "playlistId", id, "name", strings.Repeat("x", maxPlaylistName+1))
	e.fail(CodeGeneric, "updatePlaylist", "playlistId", id, "comment", strings.Repeat("x", maxPlaylistComment+1))
	e.fail(CodeMissingParam, "updatePlaylist")
	e.fail(CodeNotFound, "updatePlaylist", "playlistId", "pl-99999", "name", "x")
	e.fail(CodeNotFound, "updatePlaylist", "playlistId", "tr-1", "name", "x")
	if got := e.ok("getPlaylist", "id", id).obj("playlist"); entryTitles(got) != "Crying,Joga,Come Together" || got.str("name") != "Drive" {
		t.Errorf("failed updates changed the playlist: %v", got)
	}

	// Sharing: others see public playlists, read-only; private ones don't exist for them.
	private := e.ok("createPlaylist", "name", "Secret").obj("playlist")
	if private.num("songCount") != 0 || private.str("coverArt") != "" {
		t.Errorf("empty playlist = %v", private)
	}
	e.ok("updatePlaylist", "playlistId", id, "public", "true")
	seen := e.jsonAs(anna, "getPlaylists").obj("playlists").list("playlist")
	if len(seen) != 1 || seen[0].str("id") != id || seen[0]["readonly"] != true || seen[0].str("owner") != "jens" {
		t.Errorf("anna's list = %v", seen)
	}
	if got := e.jsonAs(anna, "getPlaylist", "id", id).obj("playlist"); entryTitles(got) != "Crying,Joga,Come Together" || got["readonly"] != true {
		t.Errorf("anna reads public = %v", got)
	}
	if r := e.jsonAs(anna, "getPlaylist", "id", private.str("id")); !isErr(r, CodeNotFound) {
		t.Errorf("anna reads private = %v", r)
	}
	for _, q := range []struct {
		method string
		kv     url.Values
	}{
		{"updatePlaylist", url.Values{"playlistId": {id}, "name": {"mine"}}},
		{"updatePlaylist", url.Values{"playlistId": {id}, "songIdToAdd": {tr("Hunter")}}},
		{"createPlaylist", url.Values{"playlistId": {id}, "songId": {tr("Hunter")}}},
		{"deletePlaylist", url.Values{"id": {id}}},
	} {
		if r := annaQ(q.method, q.kv); !isErr(r, CodeNotAuthorized) {
			t.Errorf("anna %s %v = %v", q.method, q.kv, r)
		}
	}
	// The private one is not there for her.
	for _, q := range []struct {
		method string
		kv     url.Values
	}{
		{"updatePlaylist", url.Values{"playlistId": {private.str("id")}, "name": {"mine"}}},
		{"deletePlaylist", url.Values{"id": {private.str("id")}}},
	} {
		if r := annaQ(q.method, q.kv); !isErr(r, CodeNotFound) {
			t.Errorf("anna %s %v = %v", q.method, q.kv, r)
		}
	}
	if got := e.ok("getPlaylist", "id", id).obj("playlist"); got.str("name") != "Drive" || got.num("songCount") != 3 {
		t.Errorf("anna changed jens' playlist: %v", got)
	}
	// Her own playlists are hers; jens doesn't see her private ones in his list.
	mine := annaQ("createPlaylist", url.Values{"name": {"Anna's"}, "songId": {tr("Hunter")}}).obj("playlist")
	if mine.str("owner") != "anna" || mine["readonly"] == true {
		t.Errorf("anna's playlist = %v", mine)
	}
	if got := e.ok("getPlaylists").obj("playlists").list("playlist"); len(got) != 2 {
		t.Errorf("jens' list = %v", got)
	}
	// Admins can list another person's playlists (all of them); others can't.
	if got := e.ok("getPlaylists", "username", "anna").obj("playlists").list("playlist"); len(got) != 1 || got[0].str("name") != "Anna's" {
		t.Errorf("admin list = %v", got)
	}
	if r := annaQ("getPlaylists", url.Values{"username": {"jens"}}); !isErr(r, CodeNotAuthorized) {
		t.Errorf("anna asks for jens = %v", r)
	}
	if r := annaQ("getPlaylists", url.Values{"username": {"Anna"}}); r.str("status") != "ok" || len(r.obj("playlists").list("playlist")) != 2 {
		t.Errorf("anna asks for herself = %v", r)
	}

	// Replace the songs with createPlaylist(playlistId); empty songs empties it.
	r := e.okQ("createPlaylist", url.Values{"playlistId": {id}, "songId": {tr("Something")}}).obj("playlist")
	if entryTitles(r) != "Something" || r.str("name") != "Drive" || r.str("id") != id {
		t.Errorf("replaced = %v", r)
	}
	r = e.ok("createPlaylist", "playlistId", id, "name", "Empty").obj("playlist")
	if r.num("songCount") != 0 || r.str("name") != "Empty" || len(r.list("entry")) != 0 {
		t.Errorf("emptied = %v", r)
	}
	e.failQ(CodeNotFound, "createPlaylist", url.Values{"playlistId": {id}, "songId": {tr("Hunter"), "tr-99999"}})
	if n := count(e, `SELECT count(*) FROM playlist_tracks WHERE playlist_id = $1`, mustID(t, id)); n != 0 {
		t.Errorf("failed replace left %d songs", n)
	}
	e.fail(CodeMissingParam, "createPlaylist")
	e.fail(CodeMissingParam, "createPlaylist", "name", "  ")
	e.fail(CodeGeneric, "createPlaylist", "name", strings.Repeat("x", maxPlaylistName+1))
	e.fail(CodeNotFound, "createPlaylist", "playlistId", "pl-99999")
	e.failQ(CodeNotFound, "createPlaylist", url.Values{"name": {"x"}, "songId": {"al-1"}})
	if n := count(e, `SELECT count(*) FROM playlists WHERE name = 'x'`); n != 0 {
		t.Errorf("failed create left a playlist")
	}

	// Delete.
	e.ok("deletePlaylist", "id", id)
	e.fail(CodeNotFound, "getPlaylist", "id", id)
	e.fail(CodeNotFound, "deletePlaylist", "id", id)
	e.fail(CodeMissingParam, "deletePlaylist")
	e.fail(CodeNotFound, "getPlaylist", "id", "tr-1")
	e.fail(CodeMissingParam, "getPlaylist")
	if n := count(e, `SELECT count(*) FROM playlist_tracks WHERE playlist_id = $1`, mustID(t, id)); n != 0 {
		t.Errorf("songs of a deleted playlist = %d", n)
	}
	// Deleting a person takes the playlists along.
	e.exec(`DELETE FROM users WHERE id = $1`, e.anna.ID)
	if n := count(e, `SELECT count(*) FROM playlists WHERE name = 'Anna''s'`); n != 0 {
		t.Errorf("playlists of a deleted user = %d", n)
	}
}

func mustID(t *testing.T, s string) int64 {
	t.Helper()
	_, id, ok := parseID(s)
	if !ok {
		t.Fatalf("bad id %q", s)
	}
	return id
}

// TestPlaylistSongsDisappear: songs that leave the library vanish from
// playlists, and indexes count what is listed.
func TestPlaylistSongsDisappear(t *testing.T) {
	e := newEnv(t)
	tr := func(name string) string { return ids("tr", e.ids[name]) }
	p := e.okQ("createPlaylist", url.Values{"name": {"P"}, "songId": {tr("Crying"), tr("Hunter"), tr("Joga"), tr("Something")}}).obj("playlist")
	id := p.str("id")
	e.exec(`DELETE FROM tracks WHERE id = $1`, e.ids["Hunter"])
	got := e.ok("getPlaylist", "id", id).obj("playlist")
	if entryTitles(got) != "Crying,Joga,Something" || got.num("songCount") != 3 || got.num("duration") != 3 {
		t.Errorf("after delete = %v", got)
	}
	e.ok("updatePlaylist", "playlistId", id, "songIndexToRemove", "1") // Joga, as listed
	if got := e.ok("getPlaylist", "id", id).obj("playlist"); entryTitles(got) != "Crying,Something" {
		t.Errorf("after removal = %v", got)
	}
	// Adding after a gap keeps the order.
	e.exec(`DELETE FROM tracks WHERE id = $1`, e.ids["Something"])
	e.okQ("updatePlaylist", url.Values{"playlistId": {id}, "songIdToAdd": {tr("Joga")}})
	if got := e.ok("getPlaylist", "id", id).obj("playlist"); entryTitles(got) != "Crying,Joga" {
		t.Errorf("after add = %v", got)
	}
}

// TestLargePlaylist: 5,000 songs are read and rewritten in one go.
func TestLargePlaylist(t *testing.T) {
	e := newEnv(t)
	p := e.ok("createPlaylist", "name", "Big").obj("playlist")
	id := mustID(t, p.str("id"))
	e.exec(`INSERT INTO playlist_tracks (playlist_id, position, track_id) SELECT $1, g, $2 FROM generate_series(0, 4999) g`, id, e.ids["Crying"])

	start := time.Now()
	got := e.ok("getPlaylist", "id", p.str("id")).obj("playlist")
	read := time.Since(start)
	if got.num("songCount") != 5000 || len(got.list("entry")) != 5000 {
		t.Fatalf("songs = %d / %d", got.num("songCount"), len(got.list("entry")))
	}
	start = time.Now()
	e.okQ("updatePlaylist", url.Values{"playlistId": {p.str("id")}, "songIndexToRemove": {"0", "4999"}, "songIdToAdd": {ids("tr", e.ids["Hunter"])}})
	rewrite := time.Since(start)
	if n := count(e, `SELECT count(*) FROM playlist_tracks WHERE playlist_id = $1 AND position BETWEEN 0 AND 4998`, id); n != 4999 {
		t.Errorf("rewritten = %d", n)
	}
	if got := e.ok("getPlaylist", "id", p.str("id")).obj("playlist").list("entry"); len(got) != 4999 || got[4998].str("title") != "Hunter" {
		t.Errorf("after rewrite = %d", len(got))
	}
	t.Logf("5000 songs: read %v, rewrite %v", read, rewrite)

	// Up to the limit is fine, one more is refused and changes nothing.
	fill := make([]string, maxPlaylistSongs-4999)
	for i := range fill {
		fill[i] = ids("tr", e.ids["Crying"])
	}
	e.okQ("updatePlaylist", url.Values{"playlistId": {p.str("id")}, "songIdToAdd": fill})
	e.failQ(CodeGeneric, "updatePlaylist", url.Values{"playlistId": {p.str("id")}, "songIdToAdd": {ids("tr", e.ids["Joga"])}})
	e.failQ(CodeGeneric, "updatePlaylist", url.Values{"playlistId": {p.str("id")}, "songIndexToRemove": {"0"}, "songIdToAdd": {ids("tr", e.ids["Joga"]), ids("tr", e.ids["Joga"])}})
	if n := count(e, `SELECT count(*) FROM playlist_tracks WHERE playlist_id = $1`, id); n != maxPlaylistSongs {
		t.Errorf("songs = %d", n)
	}
}

// getWith calls a method as jens with an Accept-Language header.
func (e *env) getWith(lang, method string, kv ...string) obj {
	e.t.Helper()
	q := merge(e.authParams(), append([]string{"f", "json"}, kv...)...)
	req, _ := http.NewRequest(http.MethodGet, e.url(method, q), nil)
	req.Header.Set("Accept-Language", lang)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	var out struct {
		R obj `json:"subsonic-response"`
	}
	if err := json.Unmarshal(body, &out); err != nil {
		e.t.Fatal(err)
	}
	return out.R
}

func TestMixPlaylists(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	tr := func(name string) int64 { return e.ids[name] }
	// Two mixes of jens as the discovery engine stores them, and one of anna.
	insert := func(user int64, kind string, pos int, tracks ...int64) int64 {
		var id int64
		if err := e.pool.QueryRow(ctx, `INSERT INTO mixes (user_id, kind, position, range_used) VALUES ($1, $2, $3, 2) RETURNING id`, user, kind, pos).Scan(&id); err != nil {
			t.Fatal(err)
		}
		for i, tid := range tracks {
			e.exec(`INSERT INTO mix_tracks (mix_id, pos, track_id, reason) VALUES ($1, $2, $3, '{}')`, id, i, tid)
		}
		return id
	}
	daily := insert(e.user.ID, "daily", 1, tr("Hunter"), tr("Crying"), tr("Hunter"))
	disc := insert(e.user.ID, "discovery", 1, tr("Something"))
	annas := insert(e.anna.ID, "daily", 1, tr("Joga"))
	created := time.Now().Add(-time.Hour).Truncate(time.Second)
	e.mixer.mixes[e.user.ID] = []discovery.Mix{
		{ID: daily, Kind: discovery.MixDaily, Position: 1, TrackCount: 3, DurationMS: 3000, CreatedAt: created,
			Artists: []library.Ref{{ID: 1, Name: "Björk"}, {ID: 2, Name: "The Beatles"}, {ID: 3, Name: "Amy"}},
			Albums:  []discovery.MixAlbum{{ID: tr("Hits"), HasCover: false}, {ID: tr("Debut"), HasCover: true, CoverRev: 2}}},
		{ID: disc, Kind: discovery.MixDiscovery, Position: 1, TrackCount: 1, DurationMS: 1000, CreatedAt: created},
	}
	e.mixer.mixes[e.anna.ID] = []discovery.Mix{{ID: annas, Kind: discovery.MixDaily, Position: 1, TrackCount: 1, CreatedAt: created,
		Artists: []library.Ref{{ID: 1, Name: "Björk"}}}}

	e.ok("createPlaylist", "name", "Mine")
	list := e.ok("getPlaylists").obj("playlists").list("playlist")
	if len(list) != 3 {
		t.Fatalf("list = %v", list)
	}
	m, d, mine := list[0], list[1], list[2]
	if m.str("id") != fmt.Sprintf("mx-%d", daily) || m.str("name") != "Mix 1" || m.str("comment") != "Björk, The Beatles and more" ||
		m["readonly"] != true || m.str("owner") != "jens" || m["public"] != false || m.num("songCount") != 3 || m.num("duration") != 3 ||
		m.str("coverArt") != fmt.Sprintf("al-%d_2", tr("Debut")) || m.str("created") == "" || m.str("changed") != m.str("created") {
		t.Errorf("daily mix = %v", m)
	}
	if d.str("id") != fmt.Sprintf("mx-%d", disc) || d.str("name") != "Discovery mix" || d.str("comment") != "Only artists you have never played" || d["readonly"] != true || d.str("coverArt") != "" {
		t.Errorf("discovery mix = %v", d)
	}
	if mine.str("name") != "Mine" || mine["readonly"] == true {
		t.Errorf("own playlist = %v", mine)
	}
	// The texts follow the language of the app.
	de := e.getWith("de-DE,de;q=0.9", "getPlaylists").obj("playlists").list("playlist")
	if de[0].str("name") != "Mix 1" || de[0].str("comment") != "Björk, The Beatles und mehr" || de[1].str("name") != "Entdeckungs-Mix" ||
		de[1].str("comment") != "Nur Künstler, die du noch nie gehört hast" {
		t.Errorf("german = %v", de)
	}
	two := e.mixer.mixes[e.user.ID][0]
	two.Artists = two.Artists[:2]
	if got := mixPlaylist(two, "jens", true).Comment; got != "Björk und The Beatles" {
		t.Errorf("two artists (de) = %q", got)
	}
	if got := mixPlaylist(two, "jens", false).Comment; got != "Björk and The Beatles" {
		t.Errorf("two artists = %q", got)
	}
	two.Artists = two.Artists[:1]
	if got := mixPlaylist(two, "jens", false).Comment; got != "Björk" {
		t.Errorf("one artist = %q", got)
	}
	two.Artists = nil
	if got := mixPlaylist(two, "jens", false).Comment; got != "" {
		t.Errorf("no artists = %q", got)
	}
	if got := replaceTwice("%s, %s and more", "100%", "%s"); got != "100%, %s and more" {
		t.Errorf("replaceTwice = %q", got)
	}

	// The tracks, in order (a song may be in twice).
	got := e.ok("getPlaylist", "id", m.str("id")).obj("playlist")
	if entryTitles(got) != "Hunter,Crying,Hunter" || got["readonly"] != true || got.str("name") != "Mix 1" {
		t.Errorf("mix = %v", got)
	}
	// Mixes can't be changed, by anybody.
	for _, call := range [][]string{
		{"updatePlaylist", "playlistId", m.str("id"), "name", "x"},
		{"deletePlaylist", "id", m.str("id")},
		{"createPlaylist", "playlistId", m.str("id"), "name", "x"},
	} {
		e.fail(CodeNotAuthorized, call[0], call[1:]...)
	}
	if n := count(e, `SELECT count(*) FROM mix_tracks WHERE mix_id = $1`, daily); n != 3 {
		t.Errorf("mix changed: %d tracks", n)
	}
	// Mixes of other people don't exist for me, even with their id.
	anna := e.tokenAuth("anna", e.annaPW)
	if r := e.jsonAs(anna, "getPlaylist", "id", m.str("id")); r.obj("error").num("code") != CodeNotFound {
		t.Errorf("anna reads jens' mix = %v", r)
	}
	if got := e.jsonAs(anna, "getPlaylist", "id", fmt.Sprintf("mx-%d", annas)).obj("playlist"); entryTitles(got) != "Joga" {
		t.Errorf("anna's mix = %v", got)
	}
	// ... and an id that was a mix yesterday is gone today.
	e.fail(CodeNotFound, "getPlaylist", "id", "mx-99999")
	// An admin looking at another person's playlists gets no mixes.
	if got := e.ok("getPlaylists", "username", "anna").obj("playlists").list("playlist"); len(got) != 0 {
		t.Errorf("admin view of anna = %v", got)
	}

	// A failing engine doesn't take the playlists down with it.
	e.mixer.err = fmt.Errorf("boom")
	e.mixer.mixes[e.user.ID] = nil
	if got := e.ok("getPlaylists").obj("playlists").list("playlist"); len(got) != 1 || got[0].str("name") != "Mine" {
		t.Errorf("with failing engine = %v", got)
	}
	e.fail(CodeNotFound, "getPlaylist", "id", m.str("id"))
	// No engine at all.
	e.mixer.err = nil
	e.inner.mixer = nil
	if got := e.ok("getPlaylists").obj("playlists").list("playlist"); len(got) != 1 {
		t.Errorf("without engine = %v", got)
	}
}

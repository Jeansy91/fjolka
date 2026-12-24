package playlistimport

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func (e *env) likedSongs(user int64) map[int64]time.Time {
	e.t.Helper()
	rows, err := e.pool.Query(context.Background(), `SELECT track_id, created_at FROM likes WHERE user_id = $1`, user)
	if err != nil {
		e.t.Fatal(err)
	}
	defer rows.Close()
	out := map[int64]time.Time{}
	for rows.Next() {
		var id int64
		var at time.Time
		if err := rows.Scan(&id, &at); err != nil {
			e.t.Fatal(err)
		}
		out[id] = at
	}
	return out
}

func TestLikesOnMatchOnArrivalAndNeverUnlike(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	a := e.song("Band", "Song A", "Album A", 200000, "", "")
	pre := e.song("Band", "Song P", "Album A", 200000, "", "")
	// P was liked before, long ago: it must stay as it is.
	long := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	if _, err := e.pool.Exec(ctx, `INSERT INTO likes (user_id, track_id, created_at) VALUES ($1, $2, $3)`, e.anna, pre, long); err != nil {
		t.Fatal(err)
	}
	e.mb.answers = []mbAnswer{{`"Song B"`, recordings(recording(recB, "Song B", "Band", 200000, rgOne+"|Album B||Album|2001"))}}
	added := time.Date(2024, 3, 4, 5, 6, 7, 0, time.UTC)
	tA, tP, tB := st("Song A", "Band", 200), st("Song P", "Band", 200), st("Song B", "Band", 200)
	tA.AddedAt = added
	imp := e.create(e.anna, Source{Name: "Favs", Favorites: true, Tracks: []SourceTrack{tA, tP, tB}}, CreateOptions{LikeSongs: true, NoPlaylist: true})
	// A likes-only import has no playlist.
	if imp.PlaylistID != 0 || !imp.LikeSongs || !imp.Favorites {
		t.Fatalf("import %+v", imp)
	}
	var n int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM playlists`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("playlists %d %v", n, err)
	}
	likes := e.likedSongs(e.anna)
	if len(likes) != 2 || !likes[a].Equal(added) || !likes[pre].Equal(long) {
		t.Fatalf("likes at creation %v", likes)
	}
	e.run()
	// A disliked song is not liked by the import (H arrives with B's album).
	hated := e.song("Band", "Song H", "Album A", 200000, "", "")
	if _, err := e.pool.Exec(ctx, `INSERT INTO dislikes (user_id, track_id) VALUES ($1, $2)`, e.anna, hated); err != nil {
		t.Fatal(err)
	}
	other := e.create(e.anna, Source{Name: "More", Favorites: true, Tracks: []SourceTrack{st("Song H", "Band", 200)}}, CreateOptions{LikeSongs: true, NoPlaylist: true})
	e.run()
	if l := e.likedSongs(e.anna); !l[hated].IsZero() {
		t.Fatalf("disliked song liked by import %d: %v", other.ID, l)
	}
	// B's album arrives later: B is liked on arrival.
	b := e.song("Band", "Song B", "Album B", 200000, rgOne, "")
	e.svc.RunOnce(ctx)
	if likes = e.likedSongs(e.anna); len(likes) != 3 || likes[b].IsZero() {
		t.Fatalf("likes after arrival %v", likes)
	}
	// The person unlikes A: it does not come back, not even after a sync and a deep look.
	if _, err := e.pool.Exec(ctx, `DELETE FROM likes WHERE user_id = $1 AND track_id = $2`, e.anna, a); err != nil {
		t.Fatal(err)
	}
	e.svc.LibraryChanged()
	e.svc.RunOnce(ctx)
	if likes = e.likedSongs(e.anna); len(likes) != 2 || !likes[a].IsZero() {
		t.Fatalf("unliked song came back: %v", likes)
	}
	// Sync: a new favorite is liked; nothing is ever unliked.
	c := e.song("Band", "Song C", "Album A", 200000, "", "")
	tC := st("Song C", "Band", 200)
	e.prov.set(Source{Name: "Favs", Favorites: true, Tracks: []SourceTrack{tA, tP, tB, tC}}, nil)
	if err := e.svc.RequestSync(ctx, e.anna, imp.ID); err != nil {
		t.Fatal(err)
	}
	e.run()
	if likes = e.likedSongs(e.anna); len(likes) != 3 || likes[c].IsZero() || !likes[a].IsZero() {
		t.Fatalf("likes after sync %v", likes)
	}
	// The source drops B: B stays liked.
	e.prov.set(Source{Name: "Favs", Favorites: true, Tracks: []SourceTrack{tA, tP, tC}}, nil)
	if err := e.svc.RequestSync(ctx, e.anna, imp.ID); err != nil {
		t.Fatal(err)
	}
	e.run()
	if likes = e.likedSongs(e.anna); len(likes) != 3 {
		t.Fatalf("a song was unliked: %v", likes)
	}
	imp, err := e.svc.Get(ctx, e.anna, imp.ID)
	if err != nil || imp.Liked != 4 || imp.Counts.Matched != 4 {
		t.Errorf("import %+v %v", imp, err)
	}
	// Nobody else is affected.
	if got := e.likedSongs(e.bob); len(got) != 0 {
		t.Errorf("bob's likes %v", got)
	}
}

func TestLikesAndPlaylistTogether(t *testing.T) {
	e := newEnv(t)
	a := e.song("Band", "Song A", "Album A", 200000, "", "")
	imp := e.create(e.anna, Source{Name: "Favs", Favorites: true, Tracks: []SourceTrack{st("Song A", "Band", 200)}}, CreateOptions{LikeSongs: true})
	if imp.PlaylistID == 0 || !slicesEqual(e.songs(imp.PlaylistID), []int64{a}) {
		t.Fatalf("playlist %+v", imp)
	}
	if likes := e.likedSongs(e.anna); len(likes) != 1 {
		t.Errorf("likes %v", likes)
	}
	// No likes without the switch.
	e2 := newEnv(t)
	e2.song("Band", "Song A", "Album A", 200000, "", "")
	e2.create(e2.anna, Source{Name: "L", Tracks: []SourceTrack{st("Song A", "Band", 200)}}, CreateOptions{})
	if likes := e2.likedSongs(e2.anna); len(likes) != 0 {
		t.Errorf("likes without the switch %v", likes)
	}
	// NoPlaylist without LikeSongs would make an import that does nothing: a playlist is made.
	e3 := newEnv(t)
	imp = e3.create(e3.anna, Source{Name: "L", Tracks: []SourceTrack{st("Song A", "Band", 200)}}, CreateOptions{NoPlaylist: true})
	if imp.PlaylistID == 0 {
		t.Error("an import with neither playlist nor likes")
	}
}

func slicesEqual(a, b []int64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// ---- Deezer profile ----

func deezerProfileServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		const noData = `{"error":{"type":"DataException","message":"no data","code":800}}`
		switch r.URL.Path {
		case "/user/123":
			_, _ = io.WriteString(w, `{"id":123,"name":"Jane","picture_xl":"https://cdn.example/jane.jpg"}`)
		case "/user/123/playlists":
			_, _ = io.WriteString(w, `{"data":[
				{"id":1,"title":"Loved Tracks","nb_tracks":3,"is_loved_track":true,"public":true},
				{"id":2,"title":"Road trip","nb_tracks":12,"public":true,"picture_big":"https://cdn.example/p2.jpg"},
				{"id":3,"title":"Secret","nb_tracks":4,"public":false}],"total":3}`)
		case "/user/123/tracks":
			idx := r.URL.Query().Get("index")
			if r.URL.Query().Get("limit") == "1" {
				_, _ = io.WriteString(w, `{"data":[{"id":10,"title":"One"}],"total":3}`)
			} else if idx == "0" || idx == "" {
				_, _ = io.WriteString(w, `{"data":[
					{"id":10,"title":"One","duration":200,"artist":{"name":"Band"},"album":{"title":"Alb"},"time_add":1700000000},
					{"id":11,"title":"Two","duration":180,"explicit_lyrics":true,"artist":{"name":"Band"},"album":{"title":"Alb"},"time_add":1700000100}],"total":3,"next":"x"}`)
			} else {
				_, _ = io.WriteString(w, `{"data":[{"id":12,"title":"Three","duration":100,"artist":{"name":"Other"},"album":{"title":"Z"},"time_add":1700000200}],"total":3}`)
			}
		case "/user/999": // a private profile: the user exists, the lists are not shown
			_, _ = io.WriteString(w, `{"id":999,"name":"Hidden"}`)
		case "/user/999/playlists", "/user/999/tracks":
			_, _ = io.WriteString(w, `{"error":{"type":"OAuthException","message":"permission","code":200}}`)
		case "/user/998": // looks public but shows nothing
			_, _ = io.WriteString(w, `{"id":998,"name":"Empty"}`)
		case "/user/998/playlists", "/user/998/tracks":
			_, _ = io.WriteString(w, `{"data":[],"total":0}`)
		default:
			_, _ = io.WriteString(w, noData)
		}
	}))
}

func TestDeezerProfile(t *testing.T) {
	srv := deezerProfileServer(t)
	defer srv.Close()
	d := NewDeezer(ProviderOptions{DeezerURL: srv.URL})
	ctx := context.Background()
	for link, want := range map[string]string{
		"https://www.deezer.com/de/profile/123": "user:123", "https://www.deezer.com/profile/123/": "user:123",
		"deezer.com/en/profile/123?utm=x": "user:123",
	} {
		if got, err := d.ResolveProfile(ctx, link); err != nil || got != want {
			t.Errorf("%s: %q %v", link, got, err)
		}
	}
	for _, bad := range []string{"https://www.deezer.com/playlist/1", "https://evil.example/en/profile/123", "https://www.deezer.com/profile/abc", "x", "https://deezer.com.evil.example/profile/1"} {
		if _, err := d.ResolveProfile(ctx, bad); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%s: %v", bad, err)
		}
	}
	// A profile link in the paste field imports the favorites.
	if ref, ok := d.Parse("https://www.deezer.com/en/profile/123"); !ok || ref != "user:123:favorites" {
		t.Errorf("parse %q %v", ref, ok)
	}
	lib, err := d.Library(ctx, 0, "user:123")
	if err != nil {
		t.Fatal(err)
	}
	if lib.Account != "Jane" || lib.ImageURL == "" || len(lib.Sources) != 3 {
		t.Fatalf("library %+v", lib)
	}
	fav, road, secret := lib.Sources[0], lib.Sources[1], lib.Sources[2]
	if fav.Kind != KindFavorites || fav.Ref != "user:123:favorites" || fav.TrackCount != 3 || road.Kind != KindPlaylist || road.Ref != "2" || road.TrackCount != 12 || !road.Importable || secret.Importable {
		t.Errorf("sources %+v", lib.Sources)
	}
	src, err := d.Fetch(ctx, "user:123:favorites")
	if err != nil || !src.Favorites || len(src.Tracks) != 3 {
		t.Fatalf("favorites %+v %v", src, err)
	}
	if got := src.Tracks[0]; got.Title != "One" || got.AddedAt.Unix() != 1700000000 || got.Artists[0] != "Band" || got.ExternalID != "10" || !src.Tracks[1].Explicit {
		t.Errorf("track %+v", got)
	}
	// Private and unknown profiles.
	if _, err := d.Library(ctx, 0, "user:999"); !errors.Is(err, ErrProfilePrivate) {
		t.Errorf("private: %v", err)
	}
	if _, err := d.Library(ctx, 0, "user:998"); !errors.Is(err, ErrProfilePrivate) {
		t.Errorf("empty: %v", err)
	}
	if _, err := d.Library(ctx, 0, "user:5"); !errors.Is(err, ErrProfileNotFound) {
		t.Errorf("unknown: %v", err)
	}
	if _, err := d.Fetch(ctx, "user:999:favorites"); !errors.Is(err, ErrProfilePrivate) {
		t.Errorf("fetch private: %v", err)
	}
	if lib, err := d.Library(ctx, 0, ""); err != nil || lib.Connected || len(lib.Sources) != 0 {
		t.Errorf("no profile: %+v %v", lib, err)
	}
}

func TestDeezerShortLinkToProfile(t *testing.T) {
	var final *httptest.Server
	short := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, final.URL+"/de/profile/123", http.StatusFound)
	}))
	defer short.Close()
	final = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "<html></html>") }))
	defer final.Close()
	d := NewDeezer(ProviderOptions{ExtraHosts: []string{"127.0.0.1"}})
	if ref, err := d.resolve(context.Background(), "short:"+short.URL+"/s/x"); err != nil || ref != "user:123:favorites" {
		t.Errorf("short link: %q %v", ref, err)
	}
}

func TestDeezerProfileRemembered(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	srv := deezerProfileServer(t)
	defer srv.Close()
	e.svc.reg.Register(NewDeezer(ProviderOptions{DeezerURL: srv.URL}))
	lib, err := e.svc.Library(ctx, e.anna, "deezer")
	if err != nil || lib.Connected || lib.Mode != ModeProfile {
		t.Fatalf("before: %+v %v", lib, err)
	}
	if _, err := e.svc.SetProfile(ctx, e.anna, "deezer", "https://www.deezer.com/en/profile/999"); !errors.Is(err, ErrProfilePrivate) {
		t.Errorf("private: %v", err)
	}
	if lib, _ = e.svc.Library(ctx, e.anna, "deezer"); lib.Connected {
		t.Error("a profile that can't be read was remembered")
	}
	lib, err = e.svc.SetProfile(ctx, e.anna, "deezer", "https://www.deezer.com/en/profile/123")
	if err != nil || !lib.Connected || lib.Account != "Jane" || len(lib.Sources) != 3 {
		t.Fatalf("set: %+v %v", lib, err)
	}
	// Bob has his own.
	if lib, _ = e.svc.Library(ctx, e.bob, "deezer"); lib.Connected {
		t.Error("bob sees anna's profile")
	}
	// Import the favorites as likes only, then the list says it is imported.
	e.song("Band", "One", "Alb", 200000, "", "")
	imp, err := e.svc.CreateFromRef(ctx, e.anna, "deezer", "user:123:favorites", CreateOptions{LikeSongs: true, NoPlaylist: true, Sync: true})
	if err != nil || imp.PlaylistID != 0 || !imp.Favorites || !imp.Refreshable {
		t.Fatalf("import %+v %v", imp, err)
	}
	if likes := e.likedSongs(e.anna); len(likes) != 1 {
		t.Errorf("likes %v", likes)
	}
	for _, at := range e.likedSongs(e.anna) {
		if at.Unix() != 1700000000 {
			t.Errorf("the date of the like is the date added at the source: %v", at)
		}
	}
	lib, _ = e.svc.Library(ctx, e.anna, "deezer")
	if !lib.Sources[0].Imported || lib.Sources[0].ImportID != imp.ID || lib.Sources[1].Imported {
		t.Errorf("imported marks %+v", lib.Sources)
	}
	if err := e.svc.ForgetLibrary(ctx, e.anna, "deezer"); err != nil {
		t.Fatal(err)
	}
	if lib, _ = e.svc.Library(ctx, e.anna, "deezer"); lib.Connected {
		t.Error("forgotten profile")
	}
}

// ---- Takeout ----

func makeZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(w, body)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func readArchive(t *testing.T, data []byte, name string) (Archive, error) {
	t.Helper()
	y := NewYTMusic(ProviderOptions{})
	return y.ReadArchive(bytes.NewReader(data), int64(len(data)), name)
}

func srcByName(a Archive, name string) *ArchiveSource {
	for i := range a.Sources {
		if a.Sources[i].Name == name {
			return &a.Sources[i]
		}
	}
	return nil
}

const (
	enLiked = "Video ID,Playlist Video Creation Timestamp\naaaaaaaaaa1,2024-01-02T10:00:00+00:00\naaaaaaaaaa2,2024-03-02T10:00:00+00:00\naaaaaaaaaa1,2024-04-02T10:00:00+00:00\nbad id!,2024-01-01T00:00:00+00:00\n"
	enPl    = "Video ID,Playlist Video Creation Timestamp\nbbbbbbbbbb1,2023-01-02T10:00:00+00:00\nbbbbbbbbbb2,2023-01-03T10:00:00+00:00\n"
	enLib   = "Video ID,Song Title,Album Title,Artist Name 1,Artist Name 2\ncccccccccc1,Song One,Album X,Artist A,Artist B\ncccccccccc2,Song Two,,Artist C,\n"
	enIndex = "Playlist ID,Add new videos to top,Playlist Title (Original),Playlist Visibility\nPL1,False,Road / trip?,Private\nPL2,False,Liked music,Private\n"
)

func TestTakeoutEnglishLayout(t *testing.T) {
	data := makeZip(t, map[string]string{
		"Takeout/YouTube and YouTube Music/playlists/Liked music-videos.csv":                    enLiked,
		"Takeout/YouTube and YouTube Music/playlists/Road  trip-videos.csv":                     enPl,
		"Takeout/YouTube and YouTube Music/music (library and uploads)/music library songs.csv": enLib,
		"Takeout/YouTube and YouTube Music/playlists/playlists.csv":                             enIndex,
		"Takeout/YouTube and YouTube Music/subscriptions/subscriptions.csv":                     "Channel ID,Channel URL,Channel title\nUC1,http://x,Y\n",
		"Takeout/YouTube and YouTube Music/history/watch-history.json":                          `[{"title":"x"}]`,
		"Takeout/Drive/other.csv": "Video ID,Playlist Video Creation Timestamp\nzzzzzzzzzz1,2020-01-01T00:00:00+00:00\n",
		"../evil.csv":             enPl,
	})
	a, err := readArchive(t, data, "takeout.zip")
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Sources) != 3 {
		t.Fatalf("sources %+v", a.Sources)
	}
	fav := a.Sources[0]
	if fav.Kind != KindFavorites || fav.Name != "Liked music" || len(fav.Tracks) != 2 || fav.Tracks[0].ExternalID != "aaaaaaaaaa2" || fav.Tracks[0].AddedAt.IsZero() {
		t.Errorf("favorites %+v", fav)
	}
	lib := a.Sources[1]
	if lib.Kind != KindLibrary || len(lib.Tracks) != 2 || lib.Tracks[0].Title != "Song One" || lib.Tracks[0].Album != "Album X" || strings.Join(lib.Tracks[0].Artists, "+") != "Artist A+Artist B" || len(lib.Tracks[1].Artists) != 1 {
		t.Errorf("library %+v", lib)
	}
	pl := a.Sources[2]
	if pl.Kind != KindPlaylist || len(pl.Tracks) != 2 || pl.Tracks[0].Title != "" || pl.Tracks[0].ExternalID != "bbbbbbbbbb1" {
		t.Errorf("playlist %+v", pl)
	}
	// The index gives the real title of the playlist: "Road / trip?" can't be a file name.
	if pl.Name != "Road  trip" && pl.Name != "Road / trip?" {
		t.Errorf("name %q", pl.Name)
	}
	// subscriptions.csv is unknown; the JSON, the folder of another service and the unsafe name are not read.
	if a.SkippedCount != 1 || len(a.Skipped) != 1 || a.Skipped[0] != "subscriptions.csv" {
		t.Errorf("skipped %v %d", a.Skipped, a.SkippedCount)
	}
	for _, s := range a.Sources {
		if !strings.HasPrefix(s.Ref, "takeout:") {
			t.Errorf("ref %q", s.Ref)
		}
		for _, tr := range s.Tracks {
			if tr.ExternalID == "zzzzzzzzzz1" {
				t.Error("a file outside the YouTube folder was read")
			}
		}
	}
}

func TestTakeoutGermanLayout(t *testing.T) {
	de := "Video-ID,Zeitstempel der Playlist-Videoerstellung\nddddddddd01,2024-05-01 10:00:00 UTC\nddddddddd02,2024-05-02 10:00:00 UTC\n"
	deLib := "Video-ID;Songtitel;Albumtitel;Name des Interpreten 1\neeeeeeeee01;Lied;Album;Künstler\n"
	data := makeZip(t, map[string]string{
		"Takeout/YouTube und YouTube Music/Playlists/Musik, die ich mag-Videos.csv":  de,
		"Takeout/YouTube und YouTube Music/Playlists/Mag ich-Videos.csv":             de,
		"Takeout/YouTube und YouTube Music/Playlists/Sommer-Videos.csv":              de,
		"Takeout/YouTube und YouTube Music/Musik-Mediathek/Musikmediathek-Songs.csv": deLib,
	})
	a, err := readArchive(t, data, "takeout.zip")
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Sources) != 4 {
		t.Fatalf("sources %+v", a.Sources)
	}
	favs := 0
	for _, s := range a.Sources {
		if s.Kind == KindFavorites {
			favs++
		}
	}
	if favs != 2 || a.Sources[2].Kind != KindLibrary && a.Sources[2].Kind != KindPlaylist {
		t.Errorf("kinds %+v", a.Sources)
	}
	sommer := srcByName(a, "Sommer")
	if sommer == nil || sommer.Kind != KindPlaylist || sommer.Tracks[0].AddedAt.Year() != 2024 {
		t.Errorf("sommer %+v", sommer)
	}
	var lib *ArchiveSource
	for i := range a.Sources {
		if a.Sources[i].Kind == KindLibrary {
			lib = &a.Sources[i]
		}
	}
	if lib == nil || lib.Tracks[0].Title != "Lied" || lib.Tracks[0].Artists[0] != "Künstler" || lib.Tracks[0].Album != "Album" {
		t.Errorf("library %+v", lib)
	}
	refs := map[string]bool{}
	for _, s := range a.Sources {
		if refs[s.Ref] {
			t.Errorf("duplicate ref %s", s.Ref)
		}
		refs[s.Ref] = true
	}
}

func TestTakeoutSingleCSVAndGarbage(t *testing.T) {
	a, err := readArchive(t, []byte(enPl), "Meine Liste-Videos.csv")
	if err != nil || len(a.Sources) != 1 || a.Sources[0].Name != "Meine Liste" {
		t.Errorf("single csv: %+v %v", a, err)
	}
	if a, err = readArchive(t, []byte("just some text, not a csv\nat all"), "x.csv"); err != nil || len(a.Sources) != 0 || a.SkippedCount != 1 {
		t.Errorf("garbage: %+v %v", a, err)
	}
	if _, err = readArchive(t, []byte("PK\x03\x04 but not a zip at all"), "x.zip"); !errors.Is(err, ErrBadFile) {
		t.Errorf("broken zip: %v", err)
	}
}

func TestTakeoutRefusesZipBombsAndHugeFiles(t *testing.T) {
	// A file that says it is 40 MB: refused without reading it.
	big := makeZip(t, map[string]string{"Takeout/YouTube/playlists/a-videos.csv": "Video ID,Playlist Video Creation Timestamp\n" + strings.Repeat("a", 40<<20)})
	if _, err := readArchive(t, big, "t.zip"); !errors.Is(err, ErrBadFile) {
		t.Errorf("40 MB file: %v", err)
	}
	// 5 MB of zeros compress to a few KB: suspicious.
	bomb := makeZip(t, map[string]string{"Takeout/YouTube/playlists/a-videos.csv": "Video ID,Playlist Video Creation Timestamp\n" + strings.Repeat("\x00", 5<<20)})
	if _, err := readArchive(t, bomb, "t.zip"); !errors.Is(err, ErrBadFile) {
		t.Errorf("bomb: %v", err)
	}
	// Several small files are fine.
	files := map[string]string{}
	row := "Video ID,Playlist Video Creation Timestamp\n" + strings.Repeat("abcdefghijk,2024-01-01T00:00:00+00:00\n", 1)
	for i := 0; i < 3; i++ {
		files[fmt.Sprintf("Takeout/YouTube/playlists/p%d-videos.csv", i)] = row
	}
	if _, err := readArchive(t, makeZip(t, files), "t.zip"); err != nil {
		t.Errorf("small files: %v", err)
	}
	// A non-zip file that is too large is refused too.
	y := NewYTMusic(ProviderOptions{})
	if _, err := y.ReadArchive(bytes.NewReader(nil), maxCSVBytes+1, "x.csv"); !errors.Is(err, ErrBadFile) {
		t.Errorf("huge csv: %v", err)
	}
}

func TestTakeoutRowCap(t *testing.T) {
	var b strings.Builder
	b.WriteString("Video ID,Playlist Video Creation Timestamp\n")
	files := map[string]string{}
	n := 0
	for f := 0; f < 7; f++ {
		b.Reset()
		b.WriteString("Video ID,Playlist Video Creation Timestamp\n")
		for i := 0; i < 9000; i++ {
			n++
			fmt.Fprintf(&b, "v%010d,2024-01-01T00:00:00+00:00\n", n)
		}
		files[fmt.Sprintf("Takeout/YouTube/playlists/list%d-videos.csv", f)] = b.String()
	}
	a, err := readArchive(t, makeZip(t, files), "t.zip")
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, s := range a.Sources {
		total += len(s.Tracks)
	}
	if total != maxArchiveRows || !a.Truncated {
		t.Errorf("total %d truncated %v", total, a.Truncated)
	}
}

func TestCleanTitles(t *testing.T) {
	for in, want := range map[string]string{
		"Song (Official Video)": "Song", "Song [Official Music Video]": "Song", "Song (Lyrics)": "Song", "Song - Official Audio": "Song",
		"Song (feat. X)": "Song (feat. X)", "Live (Official Video) HD": "Live HD",
	} {
		if got := cleanVideoTitle(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
	if cleanChannel("Artist - Topic") != "Artist" || cleanChannel("ArtistVEVO") != "Artist" || cleanChannel("Vevo") != "Vevo" {
		t.Error("channel names")
	}
}

// innerTube answers /next and /player for the video ids it knows.
func innerTube(t *testing.T, calls *[]string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = jsonDecode(r.Body, &body)
		id, _ := body["videoId"].(string)
		*calls = append(*calls, strings.TrimPrefix(r.URL.Path, "/youtubei/v1/")+":"+id)
		switch {
		case strings.HasSuffix(r.URL.Path, "/next") && id == "aaaaaaaaaa1":
			_, _ = io.WriteString(w, `{"contents":{"singleColumnMusicWatchNextResultsRenderer":{"tabbedRenderer":{"watchNextTabbedResultsRenderer":{"tabs":[{"tabRenderer":{"content":{"musicQueueRenderer":{"content":{"playlistPanelRenderer":{"contents":[
				{"playlistPanelVideoRenderer":{"videoId":"aaaaaaaaaa1","title":{"runs":[{"text":"Song A (Official Video)"}]},
				 "longBylineText":{"runs":[
				   {"text":"Band - Topic","navigationEndpoint":{"browseEndpoint":{"browseEndpointContextSupportedConfigs":{"browseEndpointContextMusicConfig":{"pageType":"MUSIC_PAGE_TYPE_ARTIST"}}}}},
				   {"text":" • "},
				   {"text":"Album A","navigationEndpoint":{"browseEndpoint":{"browseEndpointContextSupportedConfigs":{"browseEndpointContextMusicConfig":{"pageType":"MUSIC_PAGE_TYPE_ALBUM"}}}}},
				   {"text":" • "},{"text":"2020"}]},
				 "lengthText":{"runs":[{"text":"3:20"}]}}}]}}}}}}]}}}}}`)
		case strings.HasSuffix(r.URL.Path, "/next"):
			_, _ = io.WriteString(w, `{}`)
		case strings.HasSuffix(r.URL.Path, "/player") && id == "aaaaaaaaaa2":
			_, _ = io.WriteString(w, `{"videoDetails":{"videoId":"aaaaaaaaaa2","title":"Band - Song B (Official Video)","author":"SomeChannel","lengthSeconds":"201","musicVideoType":"MUSIC_VIDEO_TYPE_UGC"}}`)
		default:
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":{"code":400}}`)
		}
	}))
}

func TestResolveTrackStub(t *testing.T) {
	var calls []string
	srv := innerTube(t, &calls)
	defer srv.Close()
	y := NewYTMusic(ProviderOptions{YTMusicURL: srv.URL})
	ctx := context.Background()
	tr, ok, err := y.ResolveTrack(ctx, "aaaaaaaaaa1")
	if err != nil || !ok || tr.Title != "Song A" || len(tr.Artists) != 1 || tr.Artists[0] != "Band" || tr.Album != "Album A" || tr.DurationMs != 200000 {
		t.Fatalf("next: %+v %v %v", tr, ok, err)
	}
	tr, ok, err = y.ResolveTrack(ctx, "aaaaaaaaaa2")
	if err != nil || !ok || tr.Title != "Song B" || tr.Artists[0] != "Band" || tr.DurationMs != 201000 {
		t.Fatalf("player: %+v %v %v", tr, ok, err)
	}
	if _, ok, err = y.ResolveTrack(ctx, "zzzzzzzzzz9"); ok || err != nil {
		t.Errorf("unknown: %v %v", ok, err)
	}
	if _, ok, _ = y.ResolveTrack(ctx, "../x"); ok {
		t.Error("bad id")
	}
}

func TestTakeoutImportEndToEnd(t *testing.T) {
	var calls []string
	srv := innerTube(t, &calls)
	defer srv.Close()
	e := newEnv(t)
	ctx := context.Background()
	yt := NewYTMusic(ProviderOptions{YTMusicURL: srv.URL})
	e.svc.reg.Register(yt)
	yt.SetArchives(e.svc)
	e.svc.resolveEvery = 0
	a := e.song("Band", "Song A", "Album A", 200000, "", "")
	e.mb.answers = []mbAnswer{{`"Song B"`, recordings(recording(recB, "Song B", "Band", 201000, rgOne+"|Album B||Album|2001"))}}

	upload := func(files map[string]string) Library {
		data := makeZip(t, files)
		lib, err := e.svc.Upload(ctx, e.anna, "ytmusic", bytes.NewReader(data), int64(len(data)), "takeout.zip")
		if err != nil {
			t.Fatal(err)
		}
		return lib
	}
	lib := upload(map[string]string{
		"Takeout/YouTube and YouTube Music/playlists/Liked music-videos.csv": "Video ID,Playlist Video Creation Timestamp\naaaaaaaaaa1,2024-01-02T10:00:00+00:00\naaaaaaaaaa2,2024-03-02T10:00:00+00:00\n",
	})
	if !lib.Connected || lib.Mode != ModeArchive || len(lib.Sources) != 1 || lib.Sources[0].Kind != KindFavorites || lib.Sources[0].Imported || !lib.Sources[0].Updatable || lib.UploadedAt == nil {
		t.Fatalf("library %+v", lib)
	}
	if other, _ := e.svc.Library(ctx, e.bob, "ytmusic"); other.Connected || len(other.Sources) != 0 {
		t.Error("bob sees anna's upload")
	}
	ref := lib.Sources[0].Ref
	imp, err := e.svc.CreateFromRef(ctx, e.anna, "ytmusic", ref, CreateOptions{LikeSongs: true, NoPlaylist: true, Sync: true})
	if err != nil {
		t.Fatal(err)
	}
	if imp.PlaylistID != 0 || imp.Sync || imp.Refreshable || !imp.Favorites || imp.Counts.Resolving != 2 || !imp.Working {
		t.Fatalf("import %+v", imp)
	}
	if err := e.svc.RequestSync(ctx, e.anna, imp.ID); !errors.Is(err, ErrNoSync) {
		t.Errorf("sync of an upload: %v", err)
	}
	e.run()
	// Titles resolved, then matched (newest first): B needs its album, A is in the library and liked.
	got := e.statuses(imp.ID)
	if strings.Join(got, ",") != "missing,matched" {
		t.Fatalf("statuses %v (calls %v)", got, calls)
	}
	if likes := e.likedSongs(e.anna); len(likes) != 1 || likes[a].IsZero() {
		t.Errorf("likes %v", likes)
	}
	if likes := e.likedSongs(e.anna); likes[a].Year() != 2024 {
		t.Errorf("date of the like %v", likes[a])
	}
	n1 := len(calls)
	// The cache: the same videos on a new upload cost no request.
	upload(map[string]string{
		"Takeout/YouTube und YouTube Music/Playlists/Musik, die ich mag-Videos.csv": "Video-ID,Zeitstempel\naaaaaaaaaa1,2024-01-02 10:00:00 UTC\naaaaaaaaaa2,2024-03-02 10:00:00 UTC\naaaaaaaaaa3,2024-06-02 10:00:00 UTC\n",
	})
	lib, _ = e.svc.Library(ctx, e.anna, "ytmusic")
	if len(lib.Sources) != 1 || lib.Sources[0].Ref != ref || !lib.Sources[0].Imported {
		t.Fatalf("library after the second upload %+v (ref %s)", lib.Sources, ref)
	}
	// Importing the same list again merges: only the new video is added.
	imp2, err := e.svc.CreateFromRef(ctx, e.anna, "ytmusic", ref, CreateOptions{LikeSongs: true})
	if err != nil || imp2.ID != imp.ID || imp2.Total != 3 {
		t.Fatalf("merge %+v %v", imp2, err)
	}
	e.run()
	// Only the new video is asked for (next, then player, as nothing is known about it).
	if len(calls) != n1+2 {
		t.Errorf("requests after the merge: %d, before %d: %v", len(calls), n1, calls)
	}
	if got := e.statuses(imp.ID); strings.Join(got, ",") != "missing,matched,not_found" {
		t.Errorf("statuses after the merge %v", got)
	}
	var imports int
	_ = e.pool.QueryRow(ctx, `SELECT count(*) FROM playlist_imports`).Scan(&imports)
	if imports != 1 {
		t.Errorf("%d imports", imports)
	}
	// B arrives later and is liked.
	b := e.song("Band", "Song B", "Album B", 201000, rgOne, "")
	e.svc.RunOnce(ctx)
	if likes := e.likedSongs(e.anna); len(likes) != 2 || likes[b].IsZero() {
		t.Errorf("likes after arrival %v", likes)
	}
	// Too large for the limit.
	e.svc.maxArchive = 10
	if _, err := e.svc.Upload(ctx, e.anna, "ytmusic", bytes.NewReader(make([]byte, 20)), 20, "x.zip"); !errors.Is(err, ErrTooLarge) {
		t.Errorf("limit: %v", err)
	}
	// An upload without anything useful is refused and keeps the old list.
	e.svc.maxArchive = DefaultMaxArchive
	if _, err := e.svc.Upload(ctx, e.anna, "ytmusic", bytes.NewReader([]byte("a,b\n1,2\n")), 8, "x.csv"); !errors.Is(err, ErrBadFile) {
		t.Errorf("empty upload: %v", err)
	}
	if lib, _ = e.svc.Library(ctx, e.anna, "ytmusic"); len(lib.Sources) != 1 {
		t.Error("the old list was lost")
	}
}

func jsonDecode(r io.Reader, v any) error { return json.NewDecoder(r).Decode(v) }

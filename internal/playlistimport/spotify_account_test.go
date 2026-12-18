package playlistimport

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeansy91/fjolka/internal/auth"
	"github.com/jeansy91/fjolka/internal/spotifyaccount"
	"github.com/jeansy91/fjolka/internal/spotifyaccount/spotifytest"
)

const (
	ownID     = "0123456789abcdefghij01"
	foreignID = "37i9dQZF1DXcBWIGoYBM5M" // the embed fixture
	hiddenID  = "0123456789abcdefghij02"
	goneID    = "0123456789abcdefghij03"
)

type spotifyEnv struct {
	*env
	stub  *spotifytest.Stub
	acct  *spotifyaccount.Service
	embed atomic.Int32
}

func newSpotifyEnv(t *testing.T) *spotifyEnv {
	t.Helper()
	e := &spotifyEnv{env: newEnv(t), stub: spotifytest.New(t)}
	embed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.embed.Add(1)
		if strings.HasSuffix(r.URL.Path, foreignID) {
			_, _ = w.Write(fixture(t, "spotify_embed.html"))
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(embed.Close)
	keys, err := auth.NewKeys(base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	if err != nil {
		t.Fatal(err)
	}
	e.acct = spotifyaccount.New(spotifyaccount.Options{
		Pool: e.pool, Keys: keys, AccountsURL: e.stub.URL, APIURL: e.stub.URL, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Sleep: func(context.Context, time.Duration) error { return nil },
	})
	e.svc.Registry().Register(NewSpotify(ProviderOptions{SpotifyURL: embed.URL, Spotify: e.acct}))
	e.stub.Playlists = []spotifytest.Playlist{
		{ID: ownID, Name: "My Roadtrip", OwnerID: "jens", Tracks: []spotifytest.Track{
			{ID: "t1", Name: "Song One", Artists: []string{"Band"}, Album: "First", ISRC: "GBAYE9700001", Ms: 200000},
			{ID: "t2", Name: "Song Two", Artists: []string{"Band", "Guest"}, Album: "Second", ISRC: "GBAYE9700002", Ms: 210000, Explicit: true},
		}},
		{ID: foreignID, Name: "Today's Top Hits", OwnerID: "spotify", Hidden: true},
		{ID: hiddenID, Name: "Other", OwnerID: "someone", Forbidden: true},
	}
	e.stub.Liked = []spotifytest.Track{{ID: "l1", Name: "Liked One", Artists: []string{"Band"}, Album: "L", Ms: 100000}}
	return e
}

func (e *spotifyEnv) connect(user int64) {
	e.t.Helper()
	ctx := context.Background()
	if err := e.acct.SetApp(ctx, user, spotifyaccount.App{ClientID: e.stub.ClientID}); err != nil {
		e.t.Fatal(err)
	}
	u, _, err := e.acct.Connect(ctx, user)
	if err != nil {
		e.t.Fatal(err)
	}
	code, state, err := spotifyaccount.ParseCallback(e.stub.Approve(e.t, u))
	if err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.acct.Complete(ctx, user, code, state); err != nil {
		e.t.Fatal(err)
	}
}

func TestSpotifyAccountReadsOwnPlaylistThroughTheAPI(t *testing.T) {
	e := newSpotifyEnv(t)
	ctx := context.Background()
	e.connect(e.anna)
	imp, err := e.svc.Create(ctx, e.anna, "https://open.spotify.com/playlist/"+ownID+"?si=x", CreateOptions{Sync: true})
	if err != nil {
		t.Fatal(err)
	}
	if imp.Provider != "spotify" || imp.SourceName != "My Roadtrip" || imp.Truncated || imp.Total != 2 || !strings.HasSuffix(imp.SourceURL, ownID) {
		t.Errorf("%+v", imp)
	}
	if e.embed.Load() != 0 {
		t.Errorf("the embed page was read %d times", e.embed.Load())
	}
	page, err := e.svc.Tracks(ctx, e.anna, imp.ID, "", 10, 0)
	if err != nil || len(page.Items) != 2 {
		t.Fatal(page, err)
	}
	if tk := page.Items[1]; tk.ISRC != "GBAYE9700002" || tk.Album != "Second" || !tk.Explicit || tk.DurationMs != 210000 || len(tk.Artists) != 2 {
		t.Errorf("track %+v", tk)
	}
	// Somebody without a connection gets the public embed path (and not found for a list it can't show).
	if _, err := e.svc.Create(ctx, e.bob, "spotify:playlist:"+ownID, CreateOptions{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("bob: %v", err)
	}
}

func TestSpotifyForeignPlaylistsFallBackToEmbed(t *testing.T) {
	e := newSpotifyEnv(t)
	ctx := context.Background()
	e.connect(e.anna)
	// The API names a Spotify playlist but shows no songs: the embed page does.
	src, err := e.svc.Registry().All()[0].(UserFetcher).FetchFor(ctx, e.anna, foreignID)
	if err != nil || len(src.Tracks) != 3 || src.Name != "Today's Top Hits" {
		t.Fatalf("%v %+v", err, src)
	}
	if e.embed.Load() != 1 || e.stub.CallCount("/v1/playlists/"+foreignID+"/items") != 0 {
		t.Errorf("embed %d, API item calls %d (a foreign playlist needs no items call)", e.embed.Load(), e.stub.CallCount("/v1/playlists/"+foreignID+"/items"))
	}
	// 403 on a list, and a list the API does not know: the embed page decides (404 there).
	for _, id := range []string{hiddenID, goneID} {
		if _, err := e.svc.Preview(ctx, e.anna, "spotify:playlist:"+id); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: %v", id, err)
		}
	}
	// An own playlist that is empty for the API: embed has nothing either, so it is empty.
	e.stub.Do(func() { e.stub.Playlists[0].Tracks = nil })
	if _, err := e.svc.Preview(ctx, e.anna, "spotify:playlist:"+ownID); !errors.Is(err, ErrEmpty) {
		t.Errorf("empty: %v", err)
	}
	// A throttled API is no reason to fall back.
	e.stub.Do(func() { e.stub.Throttle = 100 })
	if _, err := e.svc.Preview(ctx, e.anna, "spotify:playlist:"+ownID); !errors.Is(err, ErrRateLimited) {
		t.Errorf("throttled: %v", err)
	}
}

func TestSpotifyLikedSongs(t *testing.T) {
	e := newSpotifyEnv(t)
	ctx := context.Background()
	for _, in := range []string{"spotify:liked", "spotify:user:jens:collection", "https://open.spotify.com/collection/tracks"} {
		if _, ref, err := e.svc.Registry().Detect(in); err != nil || ref != SpotifyLiked {
			t.Errorf("%s: %q %v", in, ref, err)
		}
	}
	// Without an account there is nothing to read.
	if _, err := e.svc.Create(ctx, e.anna, "spotify:liked", CreateOptions{}); !errors.Is(err, ErrNeedsAccount) {
		t.Errorf("not connected: %v", err)
	}
	e.connect(e.anna)
	imp, err := e.svc.CreateFromRef(ctx, e.anna, "spotify", SpotifyLiked, CreateOptions{Name: "Lieblingssongs von Spotify", Sync: true})
	if err != nil {
		t.Fatal(err)
	}
	if imp.Total != 1 || imp.SourceName != "Liked Songs" || !imp.Sync || imp.Truncated {
		t.Errorf("%+v", imp)
	}
	// The other person has none of it.
	if _, err := e.svc.CreateFromRef(ctx, e.bob, "spotify", SpotifyLiked, CreateOptions{}); !errors.Is(err, ErrNeedsAccount) {
		t.Errorf("bob: %v", err)
	}
	if _, err := e.svc.CreateFromRef(ctx, e.anna, "file", "x", CreateOptions{}); !errors.Is(err, ErrUnsupported) {
		t.Errorf("file: %v", err)
	}
	if _, err := e.svc.CreateFromRef(ctx, e.anna, "spotify", "../x", CreateOptions{}); !errors.Is(err, ErrUnsupported) {
		t.Errorf("bad ref: %v", err)
	}
	if _, err := e.svc.CreateFromRef(ctx, e.anna, "spotify", ownID, CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	refs, err := e.svc.ImportedRefs(ctx, e.anna, "spotify")
	if err != nil || len(refs) != 2 || refs[SpotifyLiked].PlaylistID == 0 || refs[ownID].PlaylistID == 0 {
		t.Errorf("refs %v %v", refs, err)
	}
	if refs, _ = e.svc.ImportedRefs(ctx, e.bob, "spotify"); len(refs) != 0 {
		t.Errorf("bob's refs %v", refs)
	}
}

func TestSpotifySyncUsesTheToken(t *testing.T) {
	e := newSpotifyEnv(t)
	ctx := context.Background()
	e.connect(e.anna)
	imp, err := e.svc.CreateFromRef(ctx, e.anna, "spotify", ownID, CreateOptions{Sync: true})
	if err != nil {
		t.Fatal(err)
	}
	e.run()
	e.stub.Do(func() {
		e.stub.Playlists[0].Tracks = append(e.stub.Playlists[0].Tracks, spotifytest.Track{ID: "t3", Name: "Song Three", Artists: []string{"Band"}, Album: "Third", Ms: 190000})
	})
	// The token is stale at Spotify's end: the sync refreshes it and carries on.
	e.stub.ExpireAccess()
	*e.clock = e.clock.Add(25 * time.Hour)
	e.run()
	if e.stub.Refreshes != 1 {
		t.Errorf("refreshes %d", e.stub.Refreshes)
	}
	w, err := e.svc.Get(ctx, e.anna, imp.ID)
	if err != nil || w.Total != 3 || w.LastError != "" {
		t.Errorf("%+v %v", w, err)
	}
	// The person disconnects: the sync of a list the embed page can't show fails with a code, the import stays.
	if err := e.acct.Disconnect(ctx, e.anna); err != nil {
		t.Fatal(err)
	}
	*e.clock = e.clock.Add(25 * time.Hour)
	e.svc.RunOnce(ctx)
	if w, _ = e.svc.Get(ctx, e.anna, imp.ID); w.LastError != "playlist_not_found" || w.Total != 3 {
		t.Errorf("after disconnect %+v", w)
	}
	// Liked Songs without the account can't be read at all.
	if _, err := e.svc.CreateFromRef(ctx, e.anna, "spotify", SpotifyLiked, CreateOptions{}); !errors.Is(err, ErrNeedsAccount) {
		t.Errorf("liked after disconnect: %v", err)
	}
}

func TestSpotifyLibraryAndLikedSongsAsLikes(t *testing.T) {
	e := newSpotifyEnv(t)
	ctx := context.Background()
	if lib, err := e.svc.Library(ctx, e.anna, "spotify"); err != nil || lib.Connected || len(lib.Sources) != 0 {
		t.Fatalf("not connected: %+v %v", lib, err)
	}
	e.connect(e.anna)
	lib, err := e.svc.Library(ctx, e.anna, "spotify")
	if err != nil || !lib.Connected || lib.Mode != ModeAccount || len(lib.Sources) != 4 {
		t.Fatalf("library %+v %v", lib, err)
	}
	if f := lib.Sources[0]; f.Kind != KindFavorites || f.Ref != SpotifyLiked || f.TrackCount != 1 || !f.Importable {
		t.Errorf("liked %+v", f)
	}
	own := map[string]bool{}
	for _, s := range lib.Sources[1:] {
		own[s.Ref] = s.Importable
	}
	if !own[ownID] || own[foreignID] || own[hiddenID] {
		t.Errorf("importable %v", own)
	}
	song := e.song("Band", "Liked One", "L", 100000, "", "")
	imp, err := e.svc.CreateFromRef(ctx, e.anna, "spotify", SpotifyLiked, CreateOptions{LikeSongs: true, NoPlaylist: true, Sync: true})
	if err != nil || !imp.Favorites || imp.PlaylistID != 0 {
		t.Fatalf("%+v %v", imp, err)
	}
	likes := e.likedSongs(e.anna)
	if at, ok := likes[song]; !ok || !at.Equal(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("likes %v (the date is the one Spotify gives)", likes)
	}
	lib, _ = e.svc.Library(ctx, e.anna, "spotify")
	if !lib.Sources[0].Imported || lib.Sources[0].ImportID != imp.ID || lib.Sources[0].PlaylistID != 0 {
		t.Errorf("imported %+v", lib.Sources[0])
	}
}

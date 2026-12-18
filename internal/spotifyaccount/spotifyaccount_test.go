package spotifyaccount_test

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/auth"
	"github.com/jeansy91/fjolka/internal/safehttp"
	"github.com/jeansy91/fjolka/internal/spotifyaccount"
	"github.com/jeansy91/fjolka/internal/spotifyaccount/spotifytest"
	"github.com/jeansy91/fjolka/internal/testdb"
)

func TestMain(m *testing.M) {
	safehttp.AllowLoopback = true
	os.Exit(m.Run())
}

type env struct {
	t     *testing.T
	pool  *pgxpool.Pool
	stub  *spotifytest.Stub
	svc   *spotifyaccount.Service
	keys  *auth.Keys
	clock time.Time
	slept []time.Duration
	jens  int64
	anna  int64
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{t: t, pool: testdb.New(t), stub: spotifytest.New(t), clock: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)}
	keys, err := auth.NewKeys(base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	if err != nil {
		t.Fatal(err)
	}
	e.keys = keys
	e.svc = spotifyaccount.New(spotifyaccount.Options{
		Pool: e.pool, Keys: keys, AccountsURL: e.stub.URL, APIURL: e.stub.URL, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now:   func() time.Time { return e.clock },
		Sleep: func(_ context.Context, d time.Duration) error { e.slept = append(e.slept, d); return nil },
	})
	e.jens, e.anna = e.user("jens"), e.user("anna")
	return e
}

func (e *env) user(name string) int64 {
	e.t.Helper()
	var id int64
	if err := e.pool.QueryRow(context.Background(), `INSERT INTO users (username, username_key, display_name, password_hash, role) VALUES ($1, $1, $1, 'x', 'user') RETURNING id`, name).Scan(&id); err != nil {
		e.t.Fatal(err)
	}
	return id
}

// connect runs the whole flow for the person as the browser would.
func (e *env) connect(user int64) spotifyaccount.Account {
	e.t.Helper()
	ctx := context.Background()
	if err := e.svc.SetApp(ctx, user, spotifyaccount.App{ClientID: e.stub.ClientID}); err != nil {
		e.t.Fatal(err)
	}
	authURL, redirect, err := e.svc.Connect(ctx, user)
	if err != nil {
		e.t.Fatal(err)
	}
	if redirect != spotifyaccount.DefaultRedirectURI {
		e.t.Errorf("redirect %q", redirect)
	}
	pasted := e.stub.Approve(e.t, authURL)
	code, state, err := spotifyaccount.ParseCallback(pasted)
	if err != nil {
		e.t.Fatal(err)
	}
	acct, err := e.svc.Complete(ctx, user, code, state)
	if err != nil {
		e.t.Fatal(err)
	}
	return acct
}

func tr(id, title, artist string) spotifytest.Track {
	return spotifytest.Track{ID: id, Name: title, Artists: []string{artist, "Second"}, Album: "Album " + id, ISRC: "gbaye97" + id, Ms: 200000, Explicit: id == "t2"}
}

const pl1, pl2, pl3 = "0123456789abcdefghij01", "0123456789abcdefghij02", "0123456789abcdefghij03"

func TestConnectFlowStoresSealedTokens(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if _, _, err := e.svc.Connect(ctx, e.jens); !errors.Is(err, spotifyaccount.ErrNoApp) {
		t.Fatalf("without Client ID: %v", err)
	}
	acct := e.connect(e.jens)
	if acct.SpotifyUserID != "jens" || acct.DisplayName != "Jens" {
		t.Errorf("%+v", acct)
	}
	// The PKCE verifier was checked by the stub (the exchange would have failed); the state is used up.
	if e.stub.Exchanges != 1 || len(e.stub.LastVerifier) < 43 {
		t.Errorf("exchanges %d verifier %q", e.stub.Exchanges, e.stub.LastVerifier)
	}
	var n int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM spotify_auth_states`).Scan(&n); err != nil || n != 0 {
		t.Errorf("states left %d %v", n, err)
	}
	// Tokens are sealed in the database, never plain.
	var rt, at []byte
	var keyID string
	if err := e.pool.QueryRow(ctx, `SELECT refresh_token_enc, access_token_enc, key_id FROM spotify_accounts WHERE user_id = $1`, e.jens).Scan(&rt, &at, &keyID); err != nil {
		t.Fatal(err)
	}
	if keyID != e.keys.ID() || strings.Contains(string(rt), "refresh-token") || strings.Contains(string(at), "access-token") {
		t.Errorf("not sealed: %q %q", rt, at)
	}
	if plain, err := e.keys.Open(rt, keyID); err != nil || !strings.HasPrefix(string(plain), "refresh-token-") {
		t.Errorf("open: %q %v", plain, err)
	}
	got, err := e.svc.Account(ctx, e.jens)
	if err != nil || got.DisplayName != "Jens" {
		t.Errorf("account %+v %v", got, err)
	}
	if _, err := e.svc.Account(ctx, e.anna); !errors.Is(err, spotifyaccount.ErrNotConnected) {
		t.Errorf("anna: %v", err)
	}
	if err := e.svc.Disconnect(ctx, e.jens); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Account(ctx, e.jens); !errors.Is(err, spotifyaccount.ErrNotConnected) {
		t.Errorf("after disconnect: %v", err)
	}
}

func TestStateIsBoundToTheUserAndExpires(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	for _, u := range []int64{e.jens, e.anna} {
		if err := e.svc.SetApp(ctx, u, spotifyaccount.App{ClientID: e.stub.ClientID}); err != nil {
			t.Fatal(err)
		}
	}
	authURL, _, err := e.svc.Connect(ctx, e.jens)
	if err != nil {
		t.Fatal(err)
	}
	code, state, _ := spotifyaccount.ParseCallback(e.stub.Approve(t, authURL))
	// Anna can't use Jens's state, and that does not use it up for him.
	if _, err := e.svc.Complete(ctx, e.anna, code, state); !errors.Is(err, spotifyaccount.ErrBadState) {
		t.Errorf("foreign state: %v", err)
	}
	if _, err := e.svc.Complete(ctx, e.jens, code, "nope"); !errors.Is(err, spotifyaccount.ErrBadState) {
		t.Errorf("unknown state: %v", err)
	}
	// Expired.
	e.clock = e.clock.Add(spotifyaccount.StateTTL + time.Second)
	if _, err := e.svc.Complete(ctx, e.jens, code, state); !errors.Is(err, spotifyaccount.ErrBadState) {
		t.Errorf("expired state: %v", err)
	}
	if e.stub.Exchanges != 0 {
		t.Errorf("the code was exchanged %d times", e.stub.Exchanges)
	}
	// Used once.
	e.clock = e.clock.Add(-time.Hour)
	authURL, _, _ = e.svc.Connect(ctx, e.jens)
	code, state, _ = spotifyaccount.ParseCallback(e.stub.Approve(t, authURL))
	if _, err := e.svc.Complete(ctx, e.jens, code, state); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Complete(ctx, e.jens, code, state); !errors.Is(err, spotifyaccount.ErrBadState) {
		t.Errorf("state used twice: %v", err)
	}
}

func TestParseCallback(t *testing.T) {
	for _, c := range []struct {
		in          string
		code, state string
		err         error
	}{
		{"http://127.0.0.1:8888/callback?code=AQB&state=st1", "AQB", "st1", nil},
		{"  http://127.0.0.1:8888/callback?code=A%2FB&state=st1#frag ", "A/B", "st1", nil},
		{"?code=AQB&state=st1", "AQB", "st1", nil},
		{"code=AQB&state=st1", "AQB", "st1", nil},
		{"https://music.example.com/api/spotify/callback?code=x&state=y", "x", "y", nil},
		{"http://127.0.0.1:8888/callback?error=access_denied&state=st1", "", "st1", spotifyaccount.ErrDenied},
		{"http://127.0.0.1:8888/callback", "", "", spotifyaccount.ErrBadCallback},
		{"http://127.0.0.1:8888/callback?code=AQB", "", "", spotifyaccount.ErrBadCallback},
		{"AQBcode", "", "", spotifyaccount.ErrBadCallback},
		{"", "", "", spotifyaccount.ErrBadCallback},
	} {
		code, state, err := spotifyaccount.ParseCallback(c.in)
		if code != c.code || state != c.state || !errors.Is(err, c.err) {
			t.Errorf("%q: %q %q %v", c.in, code, state, err)
		}
	}
}

func TestExchangeRejectedAndAppValidation(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	if err := e.svc.SetApp(ctx, e.jens, spotifyaccount.App{ClientID: "bad id!"}); !errors.Is(err, spotifyaccount.ErrBadClientID) {
		t.Errorf("client id: %v", err)
	}
	for _, r := range []string{"http://localhost:8888/callback", "http://example.com/cb", "ftp://x/y", "http://127.0.0.1/cb"} {
		if err := e.svc.SetApp(ctx, e.jens, spotifyaccount.App{ClientID: e.stub.ClientID, RedirectURI: r}); !errors.Is(err, spotifyaccount.ErrBadRedirect) {
			t.Errorf("redirect %q: %v", r, err)
		}
	}
	for _, r := range []string{"https://music.example.com/api/spotify/callback", "http://127.0.0.1:9999/x", "http://[::1]:8888/callback"} {
		if err := e.svc.SetApp(ctx, e.jens, spotifyaccount.App{ClientID: e.stub.ClientID, RedirectURI: r}); err != nil {
			t.Errorf("redirect %q: %v", r, err)
		}
	}
	// A wrong Client ID: Spotify refuses the code.
	if err := e.svc.SetApp(ctx, e.jens, spotifyaccount.App{ClientID: "0123456789abcdef"}); err != nil {
		t.Fatal(err)
	}
	authURL, _, _ := e.svc.Connect(ctx, e.jens)
	u, _ := url.Parse(authURL)
	if u.Query().Get("client_id") != "0123456789abcdef" {
		t.Errorf("client id in the address: %v", u.Query())
	}
	if _, err := e.svc.Complete(ctx, e.jens, "made-up", u.Query().Get("state")); !errors.Is(err, spotifyaccount.ErrCodeRejected) {
		t.Errorf("rejected: %v", err)
	}
	if err := e.svc.SetApp(ctx, e.jens, spotifyaccount.App{}); err != nil {
		t.Fatal(err)
	}
	if app, _ := e.svc.App(ctx, e.jens); app.ClientID != "" {
		t.Errorf("app not removed: %+v", app)
	}
}

func TestReadsPlaylistsAndLikedSongs(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.stub.PageCap = 2
	var mine []spotifytest.Track
	for i := 1; i <= 5; i++ {
		mine = append(mine, tr(fmt.Sprintf("t%d", i), fmt.Sprintf("Song %d", i), "Band"))
	}
	mine = append(mine, spotifytest.Track{ID: "ep", Name: "Podcast", Episode: true})
	e.stub.Playlists = []spotifytest.Playlist{
		{ID: pl1, Name: "Mine", OwnerID: "jens", Tracks: mine},
		{ID: pl2, Name: "Foreign", OwnerID: "someone", Tracks: mine, Hidden: true},
		{ID: pl3, Name: "Together", OwnerID: "friend", Collaborative: true, Tracks: mine[:1]},
	}
	e.stub.Liked = []spotifytest.Track{tr("l1", "Liked 1", "A"), tr("l2", "Liked 2", "B"), tr("l3", "Liked 3", "C")}
	e.connect(e.jens)

	lists, err := e.svc.Playlists(ctx, e.jens)
	if err != nil || len(lists) != 3 {
		t.Fatalf("%v %v", lists, err)
	}
	// Both spellings of the count; owned = own or collaborative.
	if lists[0].TrackCount != 6 || lists[1].TrackCount != 6 || !lists[0].Owned("jens") || lists[1].Owned("jens") || !lists[2].Owned("jens") || lists[0].ImageURL == "" {
		t.Errorf("%+v", lists)
	}
	meta, err := e.svc.PlaylistMeta(ctx, e.jens, pl1)
	if err != nil || meta.Name != "Mine" || meta.OwnerID != "jens" || meta.Description == "" {
		t.Errorf("meta %+v %v", meta, err)
	}
	// Paged in full (3 pages of 2), the episode is left out, ISRC, album and explicit are there.
	tracks, truncated, err := e.svc.PlaylistItems(ctx, e.jens, pl1)
	if err != nil || truncated || len(tracks) != 5 {
		t.Fatalf("%d %v %v", len(tracks), truncated, err)
	}
	if tracks[1].Title != "Song 2" || tracks[1].ISRC != "GBAYE97T2" || tracks[1].Album != "Album t2" || !tracks[1].Explicit || tracks[1].DurationMs != 200000 || len(tracks[1].Artists) != 2 {
		t.Errorf("%+v", tracks[1])
	}
	if n := e.stub.CallCount("/v1/playlists/" + pl1 + "/items"); n != 3 {
		t.Errorf("%d pages", n)
	}
	// The older spelling "track" is read as well.
	e.stub.Do(func() { e.stub.LegacyTrackKey = true })
	if tracks, _, err = e.svc.PlaylistItems(ctx, e.jens, pl1); err != nil || len(tracks) != 5 {
		t.Errorf("legacy key: %d %v", len(tracks), err)
	}
	// A foreign playlist gives no songs, or 403.
	if tracks, _, err = e.svc.PlaylistItems(ctx, e.jens, pl2); err != nil || len(tracks) != 0 {
		t.Errorf("hidden: %d %v", len(tracks), err)
	}
	e.stub.Do(func() { e.stub.Playlists[1].Forbidden = true })
	if _, _, err = e.svc.PlaylistItems(ctx, e.jens, pl2); !errors.Is(err, spotifyaccount.ErrNotFound) {
		t.Errorf("forbidden: %v", err)
	}
	if _, _, err = e.svc.PlaylistItems(ctx, e.jens, "0123456789abcdefghij99"); !errors.Is(err, spotifyaccount.ErrNotFound) {
		t.Errorf("unknown: %v", err)
	}
	if _, _, err = e.svc.PlaylistItems(ctx, e.jens, "../me"); !errors.Is(err, spotifyaccount.ErrNotFound) {
		t.Errorf("bad id: %v", err)
	}
	liked, truncated, err := e.svc.LikedTracks(ctx, e.jens)
	if err != nil || truncated || len(liked) != 3 || liked[0].Title != "Liked 1" {
		t.Errorf("liked %v %v", liked, err)
	}
	if n, err := e.svc.LikedTotal(ctx, e.jens); err != nil || n != 3 {
		t.Errorf("total %d %v", n, err)
	}
	if _, err := e.svc.Playlists(ctx, e.anna); !errors.Is(err, spotifyaccount.ErrNotConnected) {
		t.Errorf("anna: %v", err)
	}
}

func TestRefreshRotationAnd401Retry(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.stub.RotateRefresh = true
	e.stub.Liked = []spotifytest.Track{tr("l1", "Liked 1", "A")}
	e.connect(e.jens)

	// The access token runs out by time: a refresh with the PKCE client, the new refresh token is kept.
	e.clock = e.clock.Add(2 * time.Hour)
	if _, _, err := e.svc.LikedTracks(ctx, e.jens); err != nil {
		t.Fatal(err)
	}
	if e.stub.Refreshes != 1 {
		t.Errorf("refreshes %d", e.stub.Refreshes)
	}
	var rt []byte
	var keyID string
	if err := e.pool.QueryRow(ctx, `SELECT refresh_token_enc, key_id FROM spotify_accounts WHERE user_id = $1`, e.jens).Scan(&rt, &keyID); err != nil {
		t.Fatal(err)
	}
	if plain, _ := e.keys.Open(rt, keyID); string(plain) == "refresh-token-1" {
		t.Errorf("the rotated refresh token was not kept: %s", plain)
	}
	// Valid token: no new refresh.
	if _, _, err := e.svc.LikedTracks(ctx, e.jens); err != nil || e.stub.Refreshes != 1 {
		t.Errorf("refreshes %d %v", e.stub.Refreshes, err)
	}
	// Spotify says 401 although the clock says valid: refresh once, retry, and the rotated token works again.
	e.stub.ExpireAccess()
	if tracks, _, err := e.svc.LikedTracks(ctx, e.jens); err != nil || len(tracks) != 1 {
		t.Fatalf("401 retry: %v %v", tracks, err)
	}
	if e.stub.Refreshes != 2 {
		t.Errorf("refreshes %d", e.stub.Refreshes)
	}
	// The refresh token was revoked: the connection is gone.
	e.stub.Do(func() { e.stub.RevokeRefresh = true })
	e.stub.ExpireAccess()
	if _, _, err := e.svc.LikedTracks(ctx, e.jens); !errors.Is(err, spotifyaccount.ErrNotConnected) {
		t.Errorf("revoked: %v", err)
	}
	if _, err := e.svc.Account(ctx, e.jens); !errors.Is(err, spotifyaccount.ErrNotConnected) {
		t.Errorf("account after revoke: %v", err)
	}
}

func TestRefreshWithoutRotationKeepsToken(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.stub.Liked = []spotifytest.Track{tr("l1", "Liked 1", "A")}
	e.connect(e.jens)
	for i := 0; i < 2; i++ {
		e.clock = e.clock.Add(2 * time.Hour)
		if _, _, err := e.svc.LikedTracks(ctx, e.jens); err != nil {
			t.Fatal(err)
		}
	}
	if e.stub.Refreshes != 2 {
		t.Errorf("refreshes %d", e.stub.Refreshes)
	}
}

func TestRateLimitWaitsForRetryAfter(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.stub.Liked = []spotifytest.Track{tr("l1", "Liked 1", "A")}
	e.connect(e.jens)
	e.stub.Do(func() { e.stub.Throttle = 2 })
	if n, err := e.svc.LikedTotal(ctx, e.jens); err != nil || n != 1 {
		t.Fatalf("%d %v", n, err)
	}
	if len(e.slept) != 2 || e.slept[0] != 2*time.Second {
		t.Errorf("slept %v", e.slept)
	}
	// Spotify keeps saying no: give up.
	e.stub.Do(func() { e.stub.Throttle = 100 })
	if _, err := e.svc.LikedTotal(ctx, e.jens); !errors.Is(err, spotifyaccount.ErrRateLimited) {
		t.Errorf("%v", err)
	}
}

func TestReencryptSecrets(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.stub.Liked = []spotifytest.Track{tr("l1", "Liked 1", "A")}
	e.connect(e.jens)
	other, err := auth.NewKeys(base64.StdEncoding.EncodeToString([]byte("fedcba9876543210fedcba9876543210")))
	if err != nil {
		t.Fatal(err)
	}
	svc2 := spotifyaccount.New(spotifyaccount.Options{Pool: e.pool, Keys: other, AccountsURL: e.stub.URL, APIURL: e.stub.URL, Now: func() time.Time { return e.clock }})
	// A key that does not know the old one leaves the tokens alone; the person connects again.
	if err := svc2.ReencryptSecrets(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc2.LikedTracks(ctx, e.jens); !errors.Is(err, spotifyaccount.ErrNotConnected) {
		t.Errorf("unknown key: %v", err)
	}
	if err := e.svc.ReencryptSecrets(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.svc.LikedTracks(ctx, e.jens); err != nil {
		t.Errorf("same key: %v", err)
	}
}

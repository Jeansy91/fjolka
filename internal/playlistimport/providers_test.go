package playlistimport

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/jeansy91/fjolka/internal/safehttp"
)

func TestMain(m *testing.M) {
	safehttp.AllowLoopback = true // fixtures are served from httptest servers
	os.Exit(m.Run())
}

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseTable(t *testing.T) {
	reg := DefaultRegistry(ProviderOptions{})
	cases := []struct {
		in       string
		provider string
		ref      string
	}{
		{"https://open.spotify.com/playlist/37i9dQZF1DXcBWIGoYBM5M", "spotify", "37i9dQZF1DXcBWIGoYBM5M"},
		{"https://open.spotify.com/playlist/37i9dQZF1DXcBWIGoYBM5M?si=abcdef123", "spotify", "37i9dQZF1DXcBWIGoYBM5M"},
		{"https://open.spotify.com/intl-de/playlist/37i9dQZF1DXcBWIGoYBM5M?si=1", "spotify", "37i9dQZF1DXcBWIGoYBM5M"},
		{"open.spotify.com/embed/playlist/37i9dQZF1DXcBWIGoYBM5M", "spotify", "37i9dQZF1DXcBWIGoYBM5M"},
		{"spotify:playlist:37i9dQZF1DXcBWIGoYBM5M", "spotify", "37i9dQZF1DXcBWIGoYBM5M"},
		{"spotify:user:someone:playlist:37i9dQZF1DXcBWIGoYBM5M", "spotify", "37i9dQZF1DXcBWIGoYBM5M"},
		{"  https://open.spotify.com/user/x/playlist/37i9dQZF1DXcBWIGoYBM5M  ", "spotify", "37i9dQZF1DXcBWIGoYBM5M"},
		{"https://www.deezer.com/de/playlist/1313621735", "deezer", "1313621735"},
		{"https://www.deezer.com/playlist/1313621735?utm_source=x", "deezer", "1313621735"},
		{"https://deezer.com/en/playlist/1313621735/", "deezer", "1313621735"},
		{"https://link.deezer.com/s/32AbCdEfGh", "deezer", "short:https://link.deezer.com/s/32AbCdEfGh"},
		{"https://deezer.page.link/abcDEF123", "deezer", "short:https://deezer.page.link/abcDEF123"},
		{"https://music.youtube.com/playlist?list=PLabcdefghijklmnop", "ytmusic", "PLabcdefghijklmnop"},
		{"https://www.youtube.com/playlist?list=PLabcdefghijklmnop&si=zz", "ytmusic", "PLabcdefghijklmnop"},
		{"https://music.youtube.com/watch?v=abc&list=OLAK5uy_kabcdefghijkl", "ytmusic", "OLAK5uy_kabcdefghijkl"},
		{"https://youtu.be/dQw4w9WgXcQ?list=PLabcdefghijklmnop", "ytmusic", "PLabcdefghijklmnop"},
		{"https://m.youtube.com/playlist?list=VLPLabcdefghijklmnop", "ytmusic", "PLabcdefghijklmnop"},
	}
	for _, c := range cases {
		p, ref, err := reg.Detect(c.in)
		if err != nil {
			t.Errorf("%q: %v", c.in, err)
			continue
		}
		if p.ID() != c.provider || ref != c.ref {
			t.Errorf("%q: %s %q, want %s %q", c.in, p.ID(), ref, c.provider, c.ref)
		}
	}
	// Everything else is not a link of a service, in particular nothing that
	// could make the server contact another host.
	for _, in := range []string{
		"", "hello", "http://127.0.0.1/playlist/123", "https://evil.example/open.spotify.com/playlist/37i9dQZF1DXcBWIGoYBM5M",
		"https://open.spotify.com.evil.example/playlist/37i9dQZF1DXcBWIGoYBM5M", "https://evil.example/https://www.deezer.com/playlist/1",
		"https://www.deezer.com.evil.example/playlist/1", "https://open.spotify.com/album/37i9dQZF1DXcBWIGoYBM5M",
		"https://open.spotify.com/playlist/short", "spotify:track:37i9dQZF1DXcBWIGoYBM5M", "spotify:playlist:../../x",
		"https://www.deezer.com/de/album/12345", "https://www.deezer.com/playlist/abc", "https://link.deezer.com/",
		"https://music.youtube.com/watch?v=abc", "https://www.youtube.com/playlist?list=LM", "https://www.youtube.com/playlist?list=WL",
		"https://www.youtube.com/channel/UCxxxxxxxxxxxxxxxxxxxxxxxx?list=PLabcdefghijklmnop", "ftp://open.spotify.com/playlist/37i9dQZF1DXcBWIGoYBM5M",
		"https://user:pw@open.spotify.com/playlist/37i9dQZF1DXcBWIGoYBM5M", strings.Repeat("a", 3000),
	} {
		if _, ref, err := reg.Detect(in); err == nil {
			t.Errorf("%q should not be recognised, got %q", in, ref)
		}
	}
}

func TestRegistryExtension(t *testing.T) {
	// Adding a service is one Provider and one Register.
	reg := DefaultRegistry(ProviderOptions{})
	reg.Register(fakeProvider{})
	p, ref, err := reg.Detect("applemusic://playlist/pl.abc")
	if err != nil || p.ID() != "apple" || ref != "pl.abc" {
		t.Fatalf("%v %v %q", p, err, ref)
	}
	if ids := idsOf(reg); strings.Join(ids, ",") != "spotify,deezer,ytmusic,file,apple" {
		t.Errorf("order %v", ids)
	}
	reg.Register(fakeProvider{}) // same ID replaces
	if len(reg.All()) != 5 {
		t.Errorf("duplicate registered: %d", len(reg.All()))
	}
}

func idsOf(r *Registry) []string {
	var out []string
	for _, p := range r.All() {
		out = append(out, p.ID())
	}
	return out
}

type fakeProvider struct{}

func (fakeProvider) ID() string      { return "apple" }
func (fakeProvider) Name() string    { return "Apple Music" }
func (fakeProvider) Example() string { return "applemusic://playlist/pl.x" }
func (fakeProvider) Parse(raw string) (string, bool) {
	return strings.CutPrefix(raw, "applemusic://playlist/")
}
func (fakeProvider) Fetch(context.Context, string) (Source, error) { return Source{}, nil }

func TestDeezerFetch(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.RequestURI())
		switch r.URL.Path {
		case "/playlist/1313621735":
			_, _ = w.Write(fixture(t, "deezer_playlist.json"))
		case "/playlist/1313621735/tracks":
			if r.URL.Query().Get("index") != "2" || r.URL.Query().Get("limit") != "100" {
				t.Errorf("paging: %s", r.URL.RawQuery)
			}
			_, _ = w.Write(fixture(t, "deezer_tracks_page2.json"))
		case "/playlist/404":
			_, _ = w.Write(fixture(t, "deezer_error.json"))
		case "/playlist/429":
			_, _ = w.Write(fixture(t, "deezer_quota.json"))
		case "/playlist/500":
			w.WriteHeader(500)
		case "/playlist/777":
			_, _ = w.Write([]byte(`{"id":777,"title":"Private","public":false,"tracks":{"data":[]}}`))
		case "/playlist/888":
			_, _ = w.Write([]byte(`{"id":888,"title":"Empty","public":true,"nb_tracks":0,"tracks":{"data":[]}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	d := NewDeezer(ProviderOptions{DeezerURL: srv.URL})
	src, err := d.Fetch(context.Background(), "1313621735")
	if err != nil {
		t.Fatal(err)
	}
	if src.Name != "Road Trip Classics" || src.Description != "Songs for the long drive" || src.URL != "https://www.deezer.com/playlist/1313621735" ||
		!strings.Contains(src.ImageURL, "1000x1000") || src.Truncated {
		t.Errorf("source %+v", src)
	}
	if len(src.Tracks) != 3 {
		t.Fatalf("tracks %+v", src.Tracks)
	}
	want := SourceTrack{Title: "Without Me", Artists: []string{"Eminem"}, Album: "The Eminem Show (Expanded Edition)", DurationMs: 290000, Explicit: true, ExternalID: "916424"}
	if got := src.Tracks[1]; got.Title != want.Title || got.Album != want.Album || got.DurationMs != want.DurationMs || !got.Explicit || got.ExternalID != want.ExternalID || got.Artists[0] != "Eminem" {
		t.Errorf("track %+v", got)
	}
	if len(paths) != 2 {
		t.Errorf("requests %v", paths)
	}
	for ref, want := range map[string]error{"404": ErrNotFound, "429": ErrRateLimited, "500": ErrUnreachable, "777": ErrNotFound, "888": ErrEmpty, "999": ErrNotFound} {
		if _, err := d.Fetch(context.Background(), ref); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", ref, err, want)
		}
	}
	if _, err := d.Fetch(context.Background(), "../etc"); !errors.Is(err, ErrUnsupported) {
		t.Errorf("bad ref: %v", err)
	}
}

func TestDeezerShortLink(t *testing.T) {
	var final *httptest.Server
	short := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/s/ok":
			http.Redirect(w, r, final.URL+"/en/playlist/1313621735", http.StatusFound)
		case "/s/evil":
			http.Redirect(w, r, "http://169.254.169.254/latest/meta-data", http.StatusFound)
		case "/s/loop":
			http.Redirect(w, r, "/s/loop", http.StatusFound)
		}
	}))
	defer short.Close()
	final = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "<html></html>")
	}))
	defer final.Close()
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/playlist/1313621735" {
			_, _ = w.Write(fixture(t, "deezer_playlist.json"))
			return
		}
		_, _ = w.Write(fixture(t, "deezer_tracks_page2.json"))
	}))
	defer api.Close()
	// 127.0.0.1 stands in for the Deezer hosts in this test.
	d := NewDeezer(ProviderOptions{DeezerURL: api.URL, ExtraHosts: []string{"127.0.0.1"}})
	src, err := d.Fetch(context.Background(), "short:"+short.URL+"/s/ok")
	if err != nil || len(src.Tracks) != 3 {
		t.Fatalf("short link: %v %d", err, len(src.Tracks))
	}
	if _, err := d.Fetch(context.Background(), "short:"+short.URL+"/s/evil"); err == nil {
		t.Error("a redirect to another host must fail")
	}
	if _, err := d.Fetch(context.Background(), "short:"+short.URL+"/s/loop"); err == nil {
		t.Error("a redirect loop must fail")
	}
	// Without the extra host the short link host itself is refused.
	strict := NewDeezer(ProviderOptions{DeezerURL: api.URL})
	if _, err := strict.Fetch(context.Background(), "short:"+short.URL+"/s/ok"); !errors.Is(err, ErrUnsupported) {
		t.Errorf("foreign short link host: %v", err)
	}
}

func TestSpotifyEmbed(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		switch r.URL.Path {
		case "/embed/playlist/37i9dQZF1DXcBWIGoYBM5M":
			_, _ = w.Write(fixture(t, "spotify_embed.html"))
		case "/embed/playlist/PRIVATE1234567890AB":
			_, _ = w.Write(fixture(t, "spotify_embed_private.html"))
		case "/embed/playlist/NODATA12345678901234":
			_, _ = io.WriteString(w, "<html>a captcha page</html>")
		case "/embed/playlist/GONE123456789012345":
			http.NotFound(w, r)
		case "/embed/playlist/SLOW123456789012345":
			w.WriteHeader(429)
		}
	}))
	defer srv.Close()
	s := NewSpotify(ProviderOptions{SpotifyURL: srv.URL})
	src, err := s.Fetch(context.Background(), "37i9dQZF1DXcBWIGoYBM5M")
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/embed/playlist/37i9dQZF1DXcBWIGoYBM5M" {
		t.Errorf("path %s", gotPath)
	}
	if src.Name != "Today's Top Hits" || src.Description != "The hottest tracks right now." || src.URL != "https://open.spotify.com/playlist/37i9dQZF1DXcBWIGoYBM5M" ||
		src.ImageURL != "https://image-cdn-ak.spotifycdn.com/image/ab67706c0000bebb" || src.Truncated {
		t.Errorf("source %+v", src)
	}
	if len(src.Tracks) != 3 {
		t.Fatalf("tracks %+v", src.Tracks)
	}
	t0, t2 := src.Tracks[0], src.Tracks[2]
	if t0.Title != "Shape of You" || len(t0.Artists) != 1 || t0.Artists[0] != "Ed Sheeran" || t0.DurationMs != 233713 || t0.ExternalID != "7qiZfU4dY1lWllzX7mPBI3" || t0.Explicit {
		t.Errorf("track 0 %+v", t0)
	}
	if t2.Title != "Time (feat. Someone) - Remastered 2011" || len(t2.Artists) != 2 || t2.Artists[1] != "Someone" || !t2.Explicit {
		t.Errorf("track 2 %+v", t2)
	}
	for ref, want := range map[string]error{"PRIVATE1234567890AB": ErrNotFound, "NODATA12345678901234": ErrUnreachable, "GONE123456789012345": ErrNotFound, "SLOW123456789012345": ErrRateLimited} {
		if _, err := s.Fetch(context.Background(), ref); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", ref, err, want)
		}
	}
}

func TestSpotifyTruncatedAtCap(t *testing.T) {
	var tracks []string
	for i := 0; i < 100; i++ {
		tracks = append(tracks, `{"uri":"spotify:track:t`+strings.Repeat("x", 20)+`","title":"Song","subtitle":"A","duration":1000}`)
	}
	page := `<script id="__NEXT_DATA__" type="application/json">{"props":{"pageProps":{"state":{"data":{"entity":{"name":"Long","trackList":[` + strings.Join(tracks, ",") + `]}}}}}}</script>`
	src, err := parseSpotifyEmbed([]byte(page))
	if err != nil || len(src.Tracks) != 100 || !src.Truncated {
		t.Fatalf("%v %d %v", err, len(src.Tracks), src.Truncated)
	}
	// A page that names the total decides.
	page = strings.Replace(page, `"name":"Long"`, `"name":"Long","totalTracks":100`, 1)
	if src, _ = parseSpotifyEmbed([]byte(page)); src.Truncated {
		t.Error("total equals the count: not truncated")
	}
	page = strings.Replace(page, `"totalTracks":100`, `"totalTracks":250`, 1)
	if src, _ = parseSpotifyEmbed([]byte(page)); !src.Truncated {
		t.Error("total above the count: truncated")
	}
	// The entity is found wherever the page puts it.
	moved := `<script id="__NEXT_DATA__" type="application/json">{"a":[{"b":{"trackList":[{"uri":"spotify:track:z","title":"Z","subtitle":"Q","duration":"1500"}]}}]}</script>`
	if src, err = parseSpotifyEmbed([]byte(moved)); err != nil || len(src.Tracks) != 1 || src.Tracks[0].DurationMs != 1500 {
		t.Errorf("moved entity: %v %+v", err, src)
	}
}

func ytServer(t *testing.T, onRequest func(body map[string]any)) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/youtubei/v1/browse" || r.URL.Query().Get("prettyPrint") != "false" {
			t.Errorf("request %s %s", r.Method, r.URL)
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if onRequest != nil {
			onRequest(body)
		}
		client := nav(body, "context", "client")
		if nav(client, "clientName") != "WEB_REMIX" || !strings.HasPrefix(nav(client, "clientVersion").(string), "1.") {
			t.Errorf("client %v", client)
		}
		switch {
		case body["browseId"] == "VLPLtestplaylist1":
			_, _ = w.Write(fixture(t, "ytmusic_playlist.json"))
		case body["continuation"] == "TOKEN_PAGE_2":
			_, _ = w.Write(fixture(t, "ytmusic_continuation.json"))
		case body["browseId"] == "VLPLmissingxxxxx":
			w.WriteHeader(404)
			_, _ = io.WriteString(w, `{"error":{"code":404,"message":"Requested entity was not found."}}`)
		case body["browseId"] == "VLPLnoshelfxxxxx":
			_, _ = io.WriteString(w, `{"contents":{"twoColumnBrowseResultsRenderer":{}}}`)
		case body["browseId"] == "VLPLbusyxxxxxxxx":
			w.WriteHeader(429)
		default:
			http.Error(w, "unexpected", 400)
		}
	}))
}

func TestYTMusicPaging(t *testing.T) {
	var bodies []map[string]any
	srv := ytServer(t, func(b map[string]any) { bodies = append(bodies, b) })
	defer srv.Close()
	y := NewYTMusic(ProviderOptions{YTMusicURL: srv.URL})
	src, err := y.Fetch(context.Background(), "PLtestplaylist1")
	if err != nil {
		t.Fatal(err)
	}
	if src.Name != "Gym Mix" || src.Description != "Pump it up" || src.ImageURL != "https://lh3.googleusercontent.com/big=w544" {
		t.Errorf("header %+v", src)
	}
	if a := src.Tracks[0]; a.Title != "Lose Yourself" || a.Artists[0] != "Eminem" || a.Album != "8 Mile" || a.DurationMs != 326000 || !a.Explicit || a.ExternalID != "vid1" {
		t.Errorf("track 0 %+v", a)
	}
	if b := src.Tracks[1]; b.Explicit || b.DurationMs != 355000 || b.Title != "Bohemian Rhapsody - Remastered 2011" {
		t.Errorf("track 1 %+v", b)
	}
	if len(src.Tracks) != 3 || src.Tracks[2].Title != "Under Pressure" || len(src.Tracks[2].Artists) != 2 || src.Tracks[2].Artists[1] != "David Bowie" {
		t.Fatalf("tracks %+v", src.Tracks)
	}
	if src.URL != "https://music.youtube.com/playlist?list=PLtestplaylist1" {
		t.Errorf("url %s", src.URL)
	}
	if len(bodies) != 2 || bodies[0]["browseId"] != "VLPLtestplaylist1" || bodies[1]["continuation"] != "TOKEN_PAGE_2" {
		t.Errorf("requests %v", bodies)
	}
	for ref, want := range map[string]error{"PLmissingxxxxx": ErrNotFound, "PLnoshelfxxxxx": ErrNotFound, "PLbusyxxxxxxxx": ErrRateLimited} {
		if _, err := y.Fetch(context.Background(), ref); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", ref, err, want)
		}
	}
}

func TestYTMusicUnavailableAndArtistsWithoutLinks(t *testing.T) {
	// An artist without a page has plain runs; "Artist - Topic" channels lose the suffix; unavailable rows keep preset columns.
	data := map[string]any{
		"flexColumns": []any{
			map[string]any{"musicResponsiveListItemFlexColumnRenderer": map[string]any{"text": map[string]any{"runs": []any{map[string]any{"text": "Old Song"}}}}},
			map[string]any{"musicResponsiveListItemFlexColumnRenderer": map[string]any{"text": map[string]any{"runs": []any{map[string]any{"text": "Some Band - Topic"}}}}},
			map[string]any{"musicResponsiveListItemFlexColumnRenderer": map[string]any{"text": map[string]any{"runs": []any{map[string]any{"text": "Old Album"}}}}},
		},
		"musicItemRendererDisplayPolicy": "MUSIC_ITEM_RENDERER_DISPLAY_POLICY_GREY_OUT",
	}
	got, ok := parseYTItem(data)
	if !ok || got.Title != "Old Song" || got.Artists[0] != "Some Band" || got.Album != "Old Album" {
		t.Errorf("%v %+v", ok, got)
	}
}

func TestParseCSV(t *testing.T) {
	src, err := ParseCSV(strings.NewReader(string(fixture(t, "exportify.csv"))), "My Spotify List.csv")
	if err != nil {
		t.Fatal(err)
	}
	if src.Name != "My Spotify List" || len(src.Tracks) != 2 {
		t.Fatalf("%+v", src)
	}
	if got := src.Tracks[1]; got.Title != "Time" || len(got.Artists) != 2 || got.Artists[1] != "Someone" || got.DurationMs != 413000 || !got.Explicit || got.Album != "The Dark Side of the Moon" {
		t.Errorf("track %+v", got)
	}

	src, err = ParseCSV(strings.NewReader(string(fixture(t, "tunemymusic.csv"))), "x.csv")
	if err != nil {
		t.Fatal(err)
	}
	if src.Name != "Road Songs" || len(src.Tracks) != 2 || src.Tracks[0].ISRC != "GBAYE9700001" || src.Tracks[1].ISRC != "" {
		t.Errorf("tunemymusic %+v", src)
	}
	if got := src.Tracks[1]; len(got.Artists) != 1 || got.Artists[0] != "Tyler, The Creator" {
		t.Errorf("comma artist %+v", got.Artists)
	}

	src, err = ParseCSV(strings.NewReader(string(fixture(t, "generic_de.csv"))), "Meine Liste.csv")
	if err != nil || len(src.Tracks) != 2 || src.Tracks[0].Artists[0] != "Helene Fischer" || src.Tracks[0].DurationMs != 218000 || src.Tracks[0].Title != "Atemlos durch die Nacht" {
		t.Errorf("generic %v %+v", err, src)
	}

	if _, err := ParseCSV(strings.NewReader(string(fixture(t, "takeout.csv"))), "t.csv"); !errors.Is(err, ErrBadFile) || !strings.Contains(err.Error(), "video ids") {
		t.Errorf("takeout: %v", err)
	}
	for name, in := range map[string]string{"empty": "", "no title": "a,b\n1,2\n", "no artist": "Title,Album\nx,y\n", "no rows": "Title,Artist\n"} {
		_, err := ParseCSV(strings.NewReader(in), "x.csv")
		if !errors.Is(err, ErrBadFile) && !errors.Is(err, ErrEmpty) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Semicolon files and Windows-1252 text work; the size and row limits hold.
	src, err = ParseCSV(strings.NewReader("Title;Artist;Duration\nCaf\xe9;Zaz;200\n"), "x.csv")
	if err != nil || src.Tracks[0].Title != "Café" || src.Tracks[0].DurationMs != 200000 {
		t.Errorf("1252 %v %+v", err, src)
	}
	big := "Title,Artist\n" + strings.Repeat("Song,Band\n", MaxFileRows+5)
	if src, err = ParseCSV(strings.NewReader(big), "x.csv"); err != nil || len(src.Tracks) != MaxFileRows || !src.Truncated {
		t.Errorf("row cap %v %d %v", err, len(src.Tracks), src.Truncated)
	}
	if _, err := ParseCSV(strings.NewReader(strings.Repeat("x", MaxFileSize+10)), "x.csv"); !errors.Is(err, ErrBadFile) {
		t.Errorf("size cap: %v", err)
	}
}

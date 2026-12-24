package playlistimport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"regexp"
	"strconv"
	"strings"

	"github.com/jeansy91/fjolka/internal/spotifyaccount"
)

// Spotify reads public playlists from the embed page of Spotify's web player
// (https://open.spotify.com/embed/playlist/{id}).
//
// The Web API is no use here: since 2026 an app in Development Mode no longer
// returns the songs of playlists its user doesn't own, and client credentials
// need a Premium account of the app owner. The embed page is what Spotify
// shows on other sites; it carries the songs as JSON in a
// <script id="__NEXT_DATA__"> tag. It lists only what a visitor sees: public
// playlists (a private one must be made public for the import), and long
// playlists may be cut after about 100 songs (Source.Truncated is set when the
// count looks like that cap). The page is not a documented API, so the parser
// searches the JSON for the entity with a "trackList" instead of relying on one path.
//
// For a person who connected their own Spotify account (see package
// spotifyaccount) FetchFor uses the Web API instead: private playlists the
// person owns or collaborates on, in full and with ISRC, album and explicit
// flag, and their Liked Songs (ref "me:liked"). Playlists of others, which
// the API does not show to a Development Mode app, fall back to the embed page.
type Spotify struct {
	base string
	f    *fetcher
	api  SpotifyAPI
}

// SpotifyLiked is the reference of the Liked Songs.
const SpotifyLiked = "me:liked"

// SpotifyAPI is what the provider needs of a connected account
// (spotifyaccount.Service).
type SpotifyAPI interface {
	Account(ctx context.Context, userID int64) (spotifyaccount.Account, error)
	PlaylistMeta(ctx context.Context, userID int64, id string) (spotifyaccount.Playlist, error)
	PlaylistItems(ctx context.Context, userID int64, id string) ([]spotifyaccount.Track, bool, error)
	LikedTracks(ctx context.Context, userID int64) ([]spotifyaccount.Track, bool, error)
	SearchPlaylists(ctx context.Context, userID int64, q string) ([]spotifyaccount.Playlist, error)
}

// DefaultSpotifyURL is the web player.
const DefaultSpotifyURL = "https://open.spotify.com"

// spotifyEmbedCap is the number of songs the embed page is known to show at most.
const spotifyEmbedCap = 100

// NewSpotify returns the Spotify provider; o.SpotifyURL overrides the web player address.
func NewSpotify(o ProviderOptions) *Spotify {
	s := &Spotify{base: strings.TrimRight(o.SpotifyURL, "/"), api: o.Spotify}
	if s.base == "" {
		s.base = DefaultSpotifyURL
	}
	// Redirects (a localised path) stay on the web player.
	host := strings.ToLower(strings.TrimPrefix(strings.TrimPrefix(s.base, "https://"), "http://"))
	if i := strings.IndexByte(host, ':'); i >= 0 {
		host = host[:i]
	}
	s.f = newFetcher(func(h string) bool { return h == "open.spotify.com" || h == host })
	return s
}

func (s *Spotify) ID() string      { return "spotify" }
func (s *Spotify) Name() string    { return "Spotify" }
func (s *Spotify) Example() string { return "https://open.spotify.com/playlist/37i9dQZF1DXcBWIGoYBM5M" }

var (
	spotifyID   = regexp.MustCompile(`^[0-9A-Za-z]{16,32}$`)
	spotifyPath = regexp.MustCompile(`^(?:/intl-[a-z]{2}(?:-[a-z]{2})?)?(?:/embed)?(?:/user/[^/]+)?/playlist/([0-9A-Za-z]{16,32})/?$`)
)

// Parse recognises open.spotify.com/playlist/{id} (also with an intl-xx path
// prefix, /embed, or ?si=), spotify:playlist:{id} and the old
// spotify:user:{name}:playlist:{id}.
func (s *Spotify) Parse(raw string) (string, bool) {
	raw = strings.TrimSpace(raw)
	if rest, ok := strings.CutPrefix(raw, "spotify:"); ok {
		parts := strings.Split(rest, ":")
		// The Liked Songs: spotify:liked, or spotify:user:{name}:collection as the apps write it.
		if rest == "liked" || (len(parts) == 3 && parts[0] == "user" && parts[2] == "collection") {
			return SpotifyLiked, true
		}
		if n := len(parts); n >= 2 && parts[n-2] == "playlist" && spotifyID.MatchString(parts[n-1]) && (n == 2 || (n == 4 && parts[0] == "user")) {
			return parts[n-1], true
		}
		return "", false
	}
	u, ok := parseURL(raw)
	if !ok {
		return "", false
	}
	if h := strings.ToLower(u.Hostname()); h != "open.spotify.com" && h != "play.spotify.com" {
		return "", false
	}
	if m := spotifyPath.FindStringSubmatch(u.Path); m != nil {
		return m[1], true
	}
	if strings.TrimRight(u.Path, "/") == "/collection/tracks" {
		return SpotifyLiked, true
	}
	return "", false
}

var nextData = regexp.MustCompile(`(?s)<script[^>]*\bid="__NEXT_DATA__"[^>]*>(.*?)</script>`)

// Fetch reads the embed page of the playlist.
func (s *Spotify) Fetch(ctx context.Context, ref string) (Source, error) {
	if ref == SpotifyLiked {
		return Source{}, ErrNeedsAccount
	}
	if !spotifyID.MatchString(ref) {
		return Source{}, ErrUnsupported
	}
	body, _, code, err := s.f.get(ctx, s.base+"/embed/playlist/"+ref, nil)
	if err != nil {
		return Source{}, err
	}
	if e := statusError(code); e != nil {
		return Source{}, e
	}
	src, err := parseSpotifyEmbed(body)
	if err != nil {
		return Source{}, err
	}
	src.URL = "https://open.spotify.com/playlist/" + ref
	return src, nil
}

// FetchFor reads the list with the person's Spotify account if they have one,
// else (and for lists the API does not show) from the embed page.
func (s *Spotify) FetchFor(ctx context.Context, userID int64, ref string) (Source, error) {
	liked := ref == SpotifyLiked
	if !liked && !spotifyID.MatchString(ref) {
		return Source{}, ErrUnsupported
	}
	if s.api == nil {
		return s.Fetch(ctx, ref)
	}
	acct, err := s.api.Account(ctx, userID)
	if err != nil {
		if errors.Is(err, spotifyaccount.ErrNotConnected) {
			return s.Fetch(ctx, ref)
		}
		return Source{}, mapSpotifyErr(err)
	}
	if liked {
		tracks, truncated, err := s.api.LikedTracks(ctx, userID)
		if err != nil {
			if errors.Is(err, spotifyaccount.ErrNotConnected) {
				return Source{}, ErrNeedsAccount
			}
			return Source{}, mapSpotifyErr(err)
		}
		return Source{Name: "Liked Songs", URL: "https://open.spotify.com/collection/tracks", Tracks: convertSpotify(tracks), Truncated: truncated, Favorites: true}, nil
	}
	src, err := s.fromAPI(ctx, userID, acct, ref)
	switch {
	case err == nil:
		return src, nil
	case errors.Is(err, spotifyaccount.ErrNotFound), errors.Is(err, spotifyaccount.ErrNotConnected), errors.Is(err, errForeign):
		// Not the person's own: what the public embed page shows is all there is.
		return s.Fetch(ctx, ref)
	case errors.Is(err, errEmptyAPI):
		if emb, ferr := s.Fetch(ctx, ref); ferr == nil {
			return emb, nil
		}
		return Source{}, ErrEmpty
	}
	return Source{}, mapSpotifyErr(err)
}

// Connected reports whether the person can search: only the Web API can, with
// their own account.
func (s *Spotify) Connected(ctx context.Context, userID int64) (bool, error) {
	if s.api == nil {
		return false, ErrNoSearch
	}
	_, err := s.api.Account(ctx, userID)
	if errors.Is(err, spotifyaccount.ErrNotConnected) {
		return false, nil
	}
	return err == nil, err
}

// SearchPlaylists searches with the person's account. The Web API gives an app
// in Development Mode ten results at most, so limit can only lower that.
func (s *Spotify) SearchPlaylists(ctx context.Context, userID int64, q string, limit int) ([]Found, error) {
	if s.api == nil {
		return nil, ErrNoSearch
	}
	lists, err := s.api.SearchPlaylists(ctx, userID, q)
	if errors.Is(err, spotifyaccount.ErrNotConnected) {
		return nil, ErrNeedsAccount
	}
	if err != nil {
		return nil, mapSpotifyErr(err)
	}
	out := []Found{}
	for _, p := range lists {
		if len(out) >= limit {
			break
		}
		out = append(out, Found{
			Ref: p.ID, Name: p.Name, Owner: p.OwnerName, ImageURL: p.ImageURL,
			URL: "https://open.spotify.com/playlist/" + p.ID, TrackCount: p.TrackCount,
		})
	}
	return out, nil
}

var (
	errForeign  = errors.New("playlist of someone else")
	errEmptyAPI = errors.New("the API returned no songs")
)

// fromAPI reads a playlist through the Web API.
func (s *Spotify) fromAPI(ctx context.Context, userID int64, acct spotifyaccount.Account, ref string) (Source, error) {
	meta, err := s.api.PlaylistMeta(ctx, userID, ref)
	if err != nil {
		return Source{}, err
	}
	// The API shows the songs only of playlists the person owns or collaborates on.
	if !meta.Owned(acct.SpotifyUserID) {
		return Source{}, errForeign
	}
	tracks, truncated, err := s.api.PlaylistItems(ctx, userID, ref)
	if err != nil {
		return Source{}, err
	}
	if len(tracks) == 0 {
		return Source{}, errEmptyAPI
	}
	return Source{
		Name: meta.Name, Description: meta.Description, ImageURL: meta.ImageURL, URL: "https://open.spotify.com/playlist/" + ref,
		Tracks: convertSpotify(tracks), Truncated: truncated,
	}, nil
}

func convertSpotify(in []spotifyaccount.Track) []SourceTrack {
	out := make([]SourceTrack, 0, len(in))
	for _, t := range in {
		out = append(out, SourceTrack{Title: t.Title, Artists: t.Artists, Album: t.Album, ISRC: t.ISRC, DurationMs: t.DurationMs, Explicit: t.Explicit, ExternalID: t.ID, AddedAt: t.AddedAt})
	}
	return out
}

func mapSpotifyErr(err error) error {
	switch {
	case errors.Is(err, spotifyaccount.ErrRateLimited):
		return fmt.Errorf("%w: %w", ErrRateLimited, err)
	case errors.Is(err, spotifyaccount.ErrNotFound):
		return ErrNotFound
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	case errors.Is(err, spotifyaccount.ErrUnreachable):
		return fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	return fmt.Errorf("%w: %w", ErrUnreachable, err)
}

// parseSpotifyEmbed reads the songs out of the embed page.
func parseSpotifyEmbed(page []byte) (Source, error) {
	m := nextData.FindSubmatch(page)
	if m == nil {
		return Source{}, fmt.Errorf("%w: no data in the embed page", ErrUnreachable)
	}
	dec := json.NewDecoder(bytes.NewReader(m[1]))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return Source{}, fmt.Errorf("%w: unreadable embed data", ErrUnreachable)
	}
	ent := findEntity(doc, 0)
	if ent == nil {
		// A playlist that is private or gone has an entity without a list, or none.
		return Source{}, ErrNotFound
	}
	src := Source{
		Name:        firstNonEmpty(str(ent["name"]), str(ent["title"])),
		Description: str(ent["description"]),
		ImageURL:    spotifyImage(ent),
	}
	list, _ := ent["trackList"].([]any)
	for _, it := range list {
		o, ok := it.(map[string]any)
		if !ok {
			continue
		}
		title := str(o["title"])
		if title == "" || len(src.Tracks) >= MaxTracks {
			continue
		}
		t := SourceTrack{Title: title, Explicit: boolean(o["isExplicit"]), Artists: splitArtists(str(o["subtitle"]))}
		if d, ok := number(o["duration"]); ok {
			t.DurationMs = d
		}
		if uri := str(o["uri"]); uri != "" {
			t.ExternalID = uri[strings.LastIndex(uri, ":")+1:]
		}
		src.Tracks = append(src.Tracks, t)
	}
	if len(src.Tracks) == 0 {
		return Source{}, ErrEmpty
	}
	// The embed page shows at most about 100 songs. If the page names a total, trust it; otherwise a list of
	// exactly the cap is probably cut.
	total := 0
	for _, k := range []string{"totalTracks", "trackCount", "total", "numTracks"} {
		if n, ok := number(ent[k]); ok && n > total {
			total = n
		}
	}
	src.Truncated = total > len(src.Tracks) || (total == 0 && len(src.Tracks) == spotifyEmbedCap)
	return src, nil
}

// findEntity searches the JSON for the object that has a "trackList" array.
func findEntity(v any, depth int) map[string]any {
	if depth > 12 {
		return nil
	}
	switch x := v.(type) {
	case map[string]any:
		if _, ok := x["trackList"].([]any); ok {
			return x
		}
		// Look at the usual path first, then everywhere (sorted for stability is not needed: one entity per page).
		for _, k := range []string{"props", "pageProps", "state", "data", "entity"} {
			if c, ok := x[k]; ok {
				if e := findEntity(c, depth+1); e != nil {
					return e
				}
			}
		}
		for _, c := range x {
			if e := findEntity(c, depth+1); e != nil {
				return e
			}
		}
	case []any:
		for _, c := range x {
			if e := findEntity(c, depth+1); e != nil {
				return e
			}
		}
	}
	return nil
}

// spotifyImage picks the biggest cover of coverArt.sources (or images).
func spotifyImage(ent map[string]any) string {
	best, bestW := "", -1
	for _, key := range []string{"coverArt", "visualIdentity", "images"} {
		var srcs []any
		switch c := ent[key].(type) {
		case map[string]any:
			srcs, _ = c["sources"].([]any)
			if srcs == nil {
				srcs, _ = c["image"].([]any)
			}
		case []any:
			srcs = c
		}
		for _, s := range srcs {
			o, ok := s.(map[string]any)
			if !ok {
				continue
			}
			u := str(o["url"])
			if !strings.HasPrefix(u, "https://") {
				continue
			}
			w, _ := number(o["width"])
			if w > bestW {
				best, bestW = u, w
			}
		}
		if best != "" {
			return best
		}
	}
	return ""
}

// splitArtists splits the "A, B" subtitle of a song. A name with a comma
// ("Tyler, The Creator") is split as well; the matcher also tries the joined names.
func splitArtists(s string) []string {
	s = html.UnescapeString(s)
	var out []string
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' }) {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func str(v any) string {
	s, _ := v.(string)
	return strings.TrimSpace(html.UnescapeString(s))
}

func boolean(v any) bool {
	b, _ := v.(bool)
	return b
}

func number(v any) (int, bool) {
	switch n := v.(type) {
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return int(i), true
		}
		if f, err := n.Float64(); err == nil {
			return int(f), true
		}
	case float64:
		return int(n), true
	case string:
		if i, err := strconv.Atoi(n); err == nil {
			return i, true
		}
	}
	return 0, false
}

// SpotifyLister is what the library list needs of a connected account (spotifyaccount.Service).
type SpotifyLister interface {
	Playlists(ctx context.Context, userID int64) ([]spotifyaccount.Playlist, error)
	LikedTotal(ctx context.Context, userID int64) (int, error)
}

// LibraryMode: the person connects their own account.
func (s *Spotify) LibraryMode() string { return ModeAccount }

// Library lists the Liked Songs and the playlists of the connected account.
func (s *Spotify) Library(ctx context.Context, userID int64, _ string) (Library, error) {
	lib := Library{Mode: ModeAccount, Sources: []LibrarySource{}}
	l, ok := s.api.(SpotifyLister)
	if !ok {
		return lib, nil
	}
	acct, err := s.api.Account(ctx, userID)
	if err != nil {
		if errors.Is(err, spotifyaccount.ErrNotConnected) {
			return lib, nil
		}
		return lib, mapSpotifyErr(err)
	}
	lists, err := l.Playlists(ctx, userID)
	if err != nil {
		return lib, mapSpotifyErr(err)
	}
	lib.Connected, lib.Account = true, acct.DisplayName
	liked, lerr := l.LikedTotal(ctx, userID)
	if lerr != nil && errors.Is(lerr, spotifyaccount.ErrRateLimited) {
		return lib, mapSpotifyErr(lerr)
	}
	lib.Sources = append(lib.Sources, LibrarySource{Ref: SpotifyLiked, Kind: KindFavorites, Name: "Liked Songs", URL: "https://open.spotify.com/collection/tracks", TrackCount: liked, Importable: true})
	for _, p := range lists {
		lib.Sources = append(lib.Sources, LibrarySource{
			Ref: p.ID, Kind: KindPlaylist, Name: p.Name, ImageURL: safeImage(p.ImageURL), URL: "https://open.spotify.com/playlist/" + p.ID,
			TrackCount: p.TrackCount, Importable: p.Owned(acct.SpotifyUserID),
		})
	}
	return lib, nil
}

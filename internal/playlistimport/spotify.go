package playlistimport

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"html"
	"regexp"
	"strconv"
	"strings"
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
type Spotify struct {
	base string
	f    *fetcher
}

// DefaultSpotifyURL is the web player.
const DefaultSpotifyURL = "https://open.spotify.com"

// spotifyEmbedCap is the number of songs the embed page is known to show at most.
const spotifyEmbedCap = 100

// NewSpotify returns the Spotify provider; o.SpotifyURL overrides the web player address.
func NewSpotify(o ProviderOptions) *Spotify {
	s := &Spotify{base: strings.TrimRight(o.SpotifyURL, "/")}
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
	return "", false
}

var nextData = regexp.MustCompile(`(?s)<script[^>]*\bid="__NEXT_DATA__"[^>]*>(.*?)</script>`)

// Fetch reads the embed page of the playlist.
func (s *Spotify) Fetch(ctx context.Context, ref string) (Source, error) {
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

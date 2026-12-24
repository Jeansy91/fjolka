package playlistimport

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// Deezer reads public playlists through the public Deezer API (no key).
type Deezer struct {
	base  string
	f     *fetcher
	extra []string
}

// DefaultDeezerURL is the public Deezer API.
const DefaultDeezerURL = "https://api.deezer.com"

// NewDeezer returns the Deezer provider; o.DeezerURL overrides the API address.
func NewDeezer(o ProviderOptions) *Deezer {
	d := &Deezer{base: strings.TrimRight(o.DeezerURL, "/"), extra: o.ExtraHosts}
	if d.base == "" {
		d.base = DefaultDeezerURL
	}
	d.f = newFetcher(d.allowedHost)
	return d
}

func (d *Deezer) ID() string      { return "deezer" }
func (d *Deezer) Name() string    { return "Deezer" }
func (d *Deezer) Example() string { return "https://www.deezer.com/playlist/1313621735" }

// allowedHost lists the hosts a short link may lead to.
func (d *Deezer) allowedHost(h string) bool {
	if hostIs(h, "deezer.com") || hostIs(h, "deezer.page.link") {
		return true
	}
	for _, e := range d.extra {
		if h == strings.ToLower(e) {
			return true
		}
	}
	return false
}

var (
	deezerPlaylist = regexp.MustCompile(`^/(?:[a-z]{2}(?:-[a-z]{2})?/)?playlist/(\d{1,20})/?$`)
	deezerProfile  = regexp.MustCompile(`^/(?:[a-z]{2}(?:-[a-z]{2})?/)?profile/(\d{1,20})/?$`)
	deezerPrefix   = "short:"
)

// Parse recognises deezer.com/{lang}/playlist/{id}, deezer.com/playlist/{id},
// api.deezer.com/playlist/{id}, and the short links link.deezer.com and
// deezer.page.link (their reference is "short:" and the link; Fetch follows
// the redirect, to Deezer hosts only).
func (d *Deezer) Parse(raw string) (string, bool) {
	u, ok := parseURL(raw)
	if !ok {
		return "", false
	}
	h := strings.ToLower(u.Hostname())
	switch h {
	case "deezer.com", "www.deezer.com", "api.deezer.com":
		if m := deezerPlaylist.FindStringSubmatch(u.Path); m != nil {
			return m[1], true
		}
		if m := deezerProfile.FindStringSubmatch(u.Path); m != nil {
			return "user:" + m[1] + ":favorites", true
		}
	case "link.deezer.com", "deezer.page.link":
		if len(u.Path) > 1 {
			u.Scheme = "https"
			u.Fragment = ""
			return deezerPrefix + u.String(), true
		}
	}
	return "", false
}

// resolve follows a short link and returns the playlist id, or the reference of the favorites of a profile.
func (d *Deezer) resolve(ctx context.Context, ref string) (string, error) {
	raw := strings.TrimPrefix(ref, deezerPrefix)
	u, ok := parseURL(raw)
	if !ok || !d.allowedHost(strings.ToLower(u.Hostname())) {
		return "", ErrUnsupported
	}
	_, final, _, err := d.f.get(ctx, u.String(), nil)
	if err != nil {
		return "", err
	}
	if !d.allowedHost(strings.ToLower(final.Hostname())) {
		return "", ErrNotFound
	}
	if m := deezerPlaylist.FindStringSubmatch(final.Path); m != nil {
		return m[1], nil
	}
	if m := deezerProfile.FindStringSubmatch(final.Path); m != nil {
		return "user:" + m[1] + ":favorites", nil
	}
	return "", ErrNotFound
}

type deezerError struct {
	Type    string `json:"type"`
	Message string `json:"message"`
	Code    int    `json:"code"`
}

type deezerTrack struct {
	ID       json.Number `json:"id"`
	Title    string      `json:"title"`
	Duration int         `json:"duration"`
	Explicit bool        `json:"explicit_lyrics"`
	Readable *bool       `json:"readable"`
	Artist   struct {
		Name string `json:"name"`
	} `json:"artist"`
	Album struct {
		Title string `json:"title"`
	} `json:"album"`
}

type deezerPlaylistDoc struct {
	Error       *deezerError `json:"error"`
	Title       string       `json:"title"`
	Description string       `json:"description"`
	Link        string       `json:"link"`
	Picture     string       `json:"picture_xl"`
	PictureBig  string       `json:"picture_big"`
	NbTracks    int          `json:"nb_tracks"`
	Public      *bool        `json:"public"`
	Tracks      struct {
		Data []deezerTrack `json:"data"`
		Next string        `json:"next"`
	} `json:"tracks"`
}

// deezerErr maps the error object Deezer sends with HTTP 200.
func deezerErr(e *deezerError) error {
	switch {
	case e == nil:
		return nil
	case e.Code == 4 || e.Code == 700 || strings.Contains(strings.ToLower(e.Message), "quota"):
		return ErrRateLimited
	case e.Code == 800 || e.Code == 200 || e.Code == 300 || e.Code == 100 || e.Type == "DataException" || e.Type == "OAuthException" || e.Type == "PermissionException":
		return ErrNotFound
	}
	return fmt.Errorf("%w: deezer: %s", ErrUnreachable, e.Message)
}

const deezerPage = 100

// Fetch reads the playlist with all its songs, a page of 100 at a time.
func (d *Deezer) Fetch(ctx context.Context, ref string) (Source, error) {
	id := ref
	if strings.HasPrefix(ref, deezerPrefix) {
		var err error
		if id, err = d.resolve(ctx, ref); err != nil {
			return Source{}, err
		}
	}
	if uid, ok := deezerFavorites(id); ok {
		return d.fetchFavorites(ctx, uid)
	}
	if _, err := strconv.ParseUint(id, 10, 64); err != nil {
		return Source{}, ErrUnsupported
	}
	var doc deezerPlaylistDoc
	if err := d.getJSON(ctx, d.base+"/playlist/"+id, &doc); err != nil {
		return Source{}, err
	}
	if doc.Public != nil && !*doc.Public {
		return Source{}, ErrNotFound
	}
	src := Source{
		Name: doc.Title, Description: doc.Description, ImageURL: firstNonEmpty(doc.Picture, doc.PictureBig),
		URL: "https://www.deezer.com/playlist/" + id,
	}
	add := func(ts []deezerTrack) {
		for _, t := range ts {
			if t.Title == "" || len(src.Tracks) >= MaxTracks {
				continue
			}
			st := SourceTrack{Title: t.Title, Album: t.Album.Title, DurationMs: t.Duration * 1000, Explicit: t.Explicit, ExternalID: t.ID.String()}
			if t.Artist.Name != "" {
				st.Artists = []string{t.Artist.Name}
			}
			src.Tracks = append(src.Tracks, st)
		}
	}
	add(doc.Tracks.Data)
	// The playlist document carries the first songs only (up to 400); the rest
	// is read from the tracks endpoint, which is stable to page through.
	index := len(doc.Tracks.Data)
	more := doc.Tracks.Next != "" || (doc.NbTracks > index && index > 0)
	if index == 0 && doc.NbTracks > 0 {
		more = true
	}
	for page := 0; more && page < maxPages && len(src.Tracks) < MaxTracks; page++ {
		var pg struct {
			Error *deezerError  `json:"error"`
			Data  []deezerTrack `json:"data"`
			Next  string        `json:"next"`
		}
		q := url.Values{"index": {strconv.Itoa(index)}, "limit": {strconv.Itoa(deezerPage)}}
		if err := d.getJSON(ctx, d.base+"/playlist/"+id+"/tracks?"+q.Encode(), &pg); err != nil {
			return Source{}, err
		}
		if len(pg.Data) == 0 {
			break
		}
		add(pg.Data)
		index += len(pg.Data)
		more = pg.Next != "" || (doc.NbTracks > index)
	}
	if len(src.Tracks) == 0 {
		return Source{}, ErrEmpty
	}
	src.Truncated = len(src.Tracks) >= MaxTracks && doc.NbTracks > MaxTracks
	return src, nil
}

// SearchPlaylists searches the public playlists of Deezer.
func (d *Deezer) SearchPlaylists(ctx context.Context, _ int64, q string, limit int) ([]Found, error) {
	var doc struct {
		Data []struct {
			ID         json.Number `json:"id"`
			Title      string      `json:"title"`
			Public     *bool       `json:"public"`
			NbTracks   int         `json:"nb_tracks"`
			Picture    string      `json:"picture_medium"`
			PictureBig string      `json:"picture_big"`
			User       struct {
				Name string `json:"name"`
			} `json:"user"`
		} `json:"data"`
	}
	v := url.Values{"q": {q}, "limit": {strconv.Itoa(limit)}}
	if err := d.getJSON(ctx, d.base+"/search/playlist?"+v.Encode(), &doc); err != nil {
		return nil, err
	}
	out := []Found{}
	for _, p := range doc.Data {
		id := p.ID.String()
		if _, err := strconv.ParseUint(id, 10, 64); err != nil || (p.Public != nil && !*p.Public) {
			continue
		}
		out = append(out, Found{
			Ref: id, Name: p.Title, Owner: p.User.Name, ImageURL: firstNonEmpty(p.Picture, p.PictureBig),
			URL: "https://www.deezer.com/playlist/" + id, TrackCount: p.NbTracks,
		})
	}
	return out, nil
}

func (d *Deezer) getJSON(ctx context.Context, u string, v any) error {
	body, _, code, err := d.f.get(ctx, u, nil)
	if err != nil {
		return err
	}
	if e := statusError(code); e != nil {
		// Deezer may explain itself in the body.
		var env struct {
			Error *deezerError `json:"error"`
		}
		if json.Unmarshal(body, &env) == nil && env.Error != nil {
			return deezerErr(env.Error)
		}
		return e
	}
	var env struct {
		Error *deezerError `json:"error"`
	}
	if json.Unmarshal(body, &env) == nil && env.Error != nil {
		return deezerErr(env.Error)
	}
	if err := json.Unmarshal(body, v); err != nil {
		return fmt.Errorf("%w: unreadable answer", ErrUnreachable)
	}
	return nil
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}

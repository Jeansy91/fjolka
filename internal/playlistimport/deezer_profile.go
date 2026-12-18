package playlistimport

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// The public profile of a Deezer user, without a login: Deezer closed new API
// app registrations in 2025, but the public API still shows what a profile
// shares: GET /user/{id}, /user/{id}/playlists (which has the "Loved tracks"
// playlist, is_loved_track) and /user/{id}/tracks (the favorite songs, with
// the time they were added). A private profile answers with an error or with
// nothing; that is ErrProfilePrivate. Fjolka only needs the user id, which is
// in the profile link (deezer.com/en/profile/{id}).

var deezerFavRef = regexp.MustCompile(`^user:(\d{1,20}):favorites$`)

// deezerFavorites reads the user id out of the reference of a profile's favorites.
func deezerFavorites(ref string) (string, bool) {
	m := deezerFavRef.FindStringSubmatch(ref)
	if m == nil {
		return "", false
	}
	return m[1], true
}

// LibraryMode: the person names their public profile.
func (d *Deezer) LibraryMode() string { return ModeProfile }

// ResolveProfile reads a profile link (also link.deezer.com and deezer.page.link
// short links, which are followed to Deezer hosts only) and returns "user:{id}".
func (d *Deezer) ResolveProfile(ctx context.Context, link string) (string, error) {
	u, ok := parseURL(link)
	if !ok {
		return "", ErrUnsupported
	}
	switch h := strings.ToLower(u.Hostname()); h {
	case "deezer.com", "www.deezer.com":
		if m := deezerProfile.FindStringSubmatch(u.Path); m != nil {
			return "user:" + m[1], nil
		}
	case "link.deezer.com", "deezer.page.link":
		if len(u.Path) > 1 {
			u.Scheme, u.Fragment = "https", ""
			ref, err := d.resolve(ctx, deezerPrefix+u.String())
			if err != nil {
				return "", err
			}
			if uid, ok := deezerFavorites(ref); ok {
				return "user:" + uid, nil
			}
		}
	}
	return "", ErrUnsupported
}

type deezerUser struct {
	Error   *deezerError `json:"error"`
	ID      json.Number  `json:"id"`
	Name    string       `json:"name"`
	Picture string       `json:"picture_xl"`
	PicMed  string       `json:"picture_medium"`
}

type deezerListItem struct {
	ID       json.Number `json:"id"`
	Title    string      `json:"title"`
	NbTracks int         `json:"nb_tracks"`
	Public   *bool       `json:"public"`
	Loved    bool        `json:"is_loved_track"`
	Picture  string      `json:"picture_medium"`
	PicBig   string      `json:"picture_big"`
	PicXL    string      `json:"picture_xl"`
	Link     string      `json:"link"`
}

// Library lists the favorites and playlists the profile shares.
func (d *Deezer) Library(ctx context.Context, _ int64, profile string) (Library, error) {
	lib := Library{Mode: ModeProfile, Sources: []LibrarySource{}}
	uid := strings.TrimPrefix(profile, "user:")
	if profile == "" || uid == profile {
		return lib, nil
	}
	var u deezerUser
	if err := d.getJSON(ctx, d.base+"/user/"+uid, &u); err != nil {
		if errors.Is(err, ErrNotFound) {
			return lib, ErrProfileNotFound
		}
		return lib, err
	}
	lib.Connected, lib.Account, lib.ImageURL = true, u.Name, safeImage(firstNonEmpty(u.Picture, u.PicMed))
	var lists []deezerListItem
	index := 0
	for page := 0; page < 20; page++ {
		var pg struct {
			Data  []deezerListItem `json:"data"`
			Next  string           `json:"next"`
			Total int              `json:"total"`
		}
		q := url.Values{"index": {strconv.Itoa(index)}, "limit": {"100"}}
		if err := d.getJSON(ctx, d.base+"/user/"+uid+"/playlists?"+q.Encode(), &pg); err != nil {
			if errors.Is(err, ErrNotFound) {
				break // shows nothing: the favorites below decide whether the profile is private
			}
			return lib, err
		}
		lists = append(lists, pg.Data...)
		index += len(pg.Data)
		if len(pg.Data) == 0 || pg.Next == "" {
			break
		}
	}
	favTotal := 0
	var tr struct {
		Total int `json:"total"`
	}
	switch err := d.getJSON(ctx, d.base+"/user/"+uid+"/tracks?limit=1", &tr); {
	case err == nil:
		favTotal = tr.Total
	case errors.Is(err, ErrNotFound):
	default:
		return lib, err
	}
	var playlists []LibrarySource
	for _, l := range lists {
		if l.Loved {
			favTotal = max(favTotal, l.NbTracks)
			continue
		}
		if l.Title == "" {
			continue
		}
		playlists = append(playlists, LibrarySource{
			Ref: l.ID.String(), Kind: KindPlaylist, Name: l.Title, ImageURL: safeImage(firstNonEmpty(l.PicBig, l.Picture, l.PicXL)),
			URL: "https://www.deezer.com/playlist/" + l.ID.String(), TrackCount: l.NbTracks, Importable: l.Public == nil || *l.Public,
		})
	}
	if favTotal == 0 && len(playlists) == 0 {
		return lib, ErrProfilePrivate
	}
	if favTotal > 0 {
		lib.Sources = append(lib.Sources, LibrarySource{
			Ref: "user:" + uid + ":favorites", Kind: KindFavorites, Name: "Loved tracks", URL: "https://www.deezer.com/profile/" + uid,
			TrackCount: favTotal, Importable: true,
		})
	}
	lib.Sources = append(lib.Sources, playlists...)
	return lib, nil
}

type deezerFavTrack struct {
	deezerTrack
	TimeAdd int64 `json:"time_add"`
}

// fetchFavorites reads the favorite songs of a profile, a page of 100 at a time.
func (d *Deezer) fetchFavorites(ctx context.Context, uid string) (Source, error) {
	src := Source{Name: "Loved tracks", URL: "https://www.deezer.com/profile/" + uid, Favorites: true}
	index, total := 0, -1
	for page := 0; page < maxPages && len(src.Tracks) < MaxTracks; page++ {
		var pg struct {
			Data  []deezerFavTrack `json:"data"`
			Next  string           `json:"next"`
			Total int              `json:"total"`
		}
		q := url.Values{"index": {strconv.Itoa(index)}, "limit": {strconv.Itoa(deezerPage)}}
		if err := d.getJSON(ctx, d.base+"/user/"+uid+"/tracks?"+q.Encode(), &pg); err != nil {
			if errors.Is(err, ErrNotFound) {
				return Source{}, ErrProfilePrivate
			}
			return Source{}, err
		}
		total = pg.Total
		for _, t := range pg.Data {
			if t.Title == "" || len(src.Tracks) >= MaxTracks {
				continue
			}
			st := SourceTrack{Title: t.Title, Album: t.Album.Title, DurationMs: t.Duration * 1000, Explicit: t.Explicit, ExternalID: t.ID.String()}
			if t.Artist.Name != "" {
				st.Artists = []string{t.Artist.Name}
			}
			if t.TimeAdd > 0 {
				st.AddedAt = time.Unix(t.TimeAdd, 0).UTC()
			}
			src.Tracks = append(src.Tracks, st)
		}
		index += len(pg.Data)
		if len(pg.Data) == 0 || (pg.Next == "" && (total <= 0 || index >= total)) {
			break
		}
	}
	if len(src.Tracks) == 0 {
		if total <= 0 {
			return Source{}, ErrProfilePrivate // nothing shown: a private profile looks like an empty one
		}
		return Source{}, ErrEmpty
	}
	src.Truncated = len(src.Tracks) >= MaxTracks && total > MaxTracks
	return src, nil
}

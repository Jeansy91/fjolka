package artwork

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// DefaultFanartURL is the fanart.tv web service.
const DefaultFanartURL = "https://webservice.fanart.tv"

// Fanart is a client for fanart.tv. Without an API key every method
// returns nothing, so callers don't have to check.
type Fanart struct {
	base string
	key  string
	ua   string
	http *http.Client
}

// NewFanart creates the client; baseURL empty means the public service and
// key empty disables it.
func NewFanart(baseURL, key, version string) *Fanart {
	if baseURL == "" {
		baseURL = DefaultFanartURL
	}
	return &Fanart{base: strings.TrimRight(baseURL, "/"), key: strings.TrimSpace(key), ua: userAgent(version), http: newHTTP(20 * time.Second)}
}

// Enabled reports whether an API key is set.
func (f *Fanart) Enabled() bool { return f != nil && f.key != "" }

// FanartImage is an image with its votes.
type FanartImage struct {
	ID    string
	URL   string
	Likes int
}

type fanartImage struct {
	ID    flexString `json:"id"`
	URL   string     `json:"url"`
	Likes flexString `json:"likes"`
}

func (i fanartImage) convert() FanartImage {
	n, _ := strconv.Atoi(string(i.Likes))
	return FanartImage{ID: string(i.ID), URL: i.URL, Likes: n}
}

func convertAll(in []fanartImage) []FanartImage {
	var out []FanartImage
	for _, i := range in {
		if i.URL != "" {
			out = append(out, i.convert())
		}
	}
	return out
}

func (f *Fanart) get(ctx context.Context, path string, out any) error {
	return getJSON(ctx, f.http, f.ua, f.base+path+"?"+url.Values{"api_key": {f.key}}.Encode(), out)
}

// AlbumCovers returns the covers of a release group, most liked first as
// delivered. It returns nothing without a key or when fanart.tv has none.
func (f *Fanart) AlbumCovers(ctx context.Context, releaseGroupMBID string) ([]FanartImage, error) {
	if !f.Enabled() {
		return nil, nil
	}
	var r struct {
		Albums map[string]struct {
			Covers []fanartImage `json:"albumcover"`
		} `json:"albums"`
	}
	if err := f.get(ctx, "/v3/music/albums/"+url.PathEscape(releaseGroupMBID), &r); err != nil {
		if errors.Is(err, ErrNotFound) {
			return nil, nil
		}
		return nil, err
	}
	for id, a := range r.Albums {
		if strings.EqualFold(id, releaseGroupMBID) {
			return convertAll(a.Covers), nil
		}
	}
	return nil, nil
}

// ArtistImages are the images fanart.tv has for an artist.
type ArtistImages struct {
	Thumbs      []FanartImage
	Backgrounds []FanartImage
	Logos       []FanartImage
	Banners     []FanartImage
}

// ArtistImages returns the thumbs, backgrounds, logos and banners of an
// artist. Nothing is returned without a key or for unknown artists.
func (f *Fanart) ArtistImages(ctx context.Context, artistMBID string) (ArtistImages, error) {
	if !f.Enabled() {
		return ArtistImages{}, nil
	}
	var r struct {
		Thumbs      []fanartImage `json:"artistthumb"`
		Backgrounds []fanartImage `json:"artistbackground"`
		Logos       []fanartImage `json:"hdmusiclogo"`
		Banners     []fanartImage `json:"musicbanner"`
	}
	if err := f.get(ctx, "/v3/music/"+url.PathEscape(artistMBID), &r); err != nil {
		if errors.Is(err, ErrNotFound) {
			return ArtistImages{}, nil
		}
		return ArtistImages{}, err
	}
	return ArtistImages{
		Thumbs: convertAll(r.Thumbs), Backgrounds: convertAll(r.Backgrounds),
		Logos: convertAll(r.Logos), Banners: convertAll(r.Banners),
	}, nil
}

// preview returns the small version of a fanart.tv image URL.
func fanartPreview(u string) string {
	if strings.Contains(u, "/fanart/") {
		return strings.Replace(u, "/fanart/", "/preview/", 1)
	}
	return u
}

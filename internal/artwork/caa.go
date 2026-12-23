package artwork

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// DefaultCoverArtURL is the Cover Art Archive.
const DefaultCoverArtURL = "https://coverartarchive.org"

// CAA is a client for the Cover Art Archive. It needs no key and has no
// strict rate limit; callers fetch releases one after another.
type CAA struct {
	base string
	ua   string
	http *http.Client
}

// NewCAA creates the client; baseURL empty means the public service.
func NewCAA(baseURL, version string) *CAA {
	if baseURL == "" {
		baseURL = DefaultCoverArtURL
	}
	return &CAA{base: strings.TrimRight(baseURL, "/"), ua: userAgent(version), http: newHTTP(20 * time.Second)}
}

// Image is a front cover of a release.
type Image struct {
	ID       string
	Comment  string
	Approved bool
	// URL is the version to download: 1200 px, else 500 px, else the original.
	URL string
	// Width is the size the name of URL promises if it is a thumbnail (1200 or
	// 500), else 0. The image can be smaller than that.
	Width int
	// Small is the 500 px thumbnail, "" if there is none.
	Small string
	// Preview is a small version for lists (500 px, else 250 px, else URL).
	Preview string
}

type caaRelease struct {
	Images []struct {
		ID         flexString        `json:"id"`
		Image      string            `json:"image"`
		Comment    string            `json:"comment"`
		Approved   bool              `json:"approved"`
		Front      bool              `json:"front"`
		Back       bool              `json:"back"`
		Types      []string          `json:"types"`
		Thumbnails map[string]string `json:"thumbnails"`
	} `json:"images"`
}

// Fronts returns the front images of a release, in the Cover Art Archive's
// order. A release without artwork gives ErrNotFound.
func (c *CAA) Fronts(ctx context.Context, releaseMBID string) ([]Image, error) {
	return c.fronts(ctx, "/release/"+url.PathEscape(releaseMBID))
}

// GroupFronts returns the front images the Cover Art Archive has chosen for a
// release group (usually one). It is the fallback when MusicBrainz can't list
// the releases of the group. No release is known for these images. A group
// without artwork gives ErrNotFound.
func (c *CAA) GroupFronts(ctx context.Context, releaseGroupMBID string) ([]Image, error) {
	return c.fronts(ctx, "/release-group/"+url.PathEscape(releaseGroupMBID))
}

func (c *CAA) fronts(ctx context.Context, path string) ([]Image, error) {
	var r caaRelease
	if err := getJSON(ctx, c.http, c.ua, c.base+path, &r); err != nil {
		return nil, err
	}
	var out []Image
	for _, im := range r.Images {
		front := im.Front
		for _, t := range im.Types {
			front = front || strings.EqualFold(t, "front")
		}
		if !front || im.Back && !im.Front {
			continue
		}
		img := Image{ID: string(im.ID), Comment: im.Comment, Approved: im.Approved}
		img.Small = im.Thumbnails["500"]
		for _, size := range []int{1200, 500} {
			if u := im.Thumbnails[strconv.Itoa(size)]; u != "" {
				img.URL, img.Width = u, size
				break
			}
		}
		if img.URL == "" {
			img.URL = im.Image
		}
		if img.URL == "" {
			continue
		}
		for _, k := range []string{"500", "250", "large", "small"} {
			if u := im.Thumbnails[k]; u != "" {
				img.Preview = u
				break
			}
		}
		if img.Preview == "" {
			img.Preview = img.URL
		}
		img.URL, img.Preview, img.Small = upgrade(c.base, img.URL), upgrade(c.base, img.Preview), upgrade(c.base, img.Small)
		out = append(out, img)
	}
	return out, nil
}

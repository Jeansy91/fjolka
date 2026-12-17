package artwork

import (
	"context"
	"errors"
	"log/slog"
	"strings"

	"github.com/jeansy91/fjolka/internal/musicbrainz"
)

const (
	// DefaultMaxReleases is how many releases of a release group are asked
	// for images per album, best ranked first.
	DefaultMaxReleases = 12
	// maxPerRelease limits the front images taken from one release.
	maxPerRelease = 3
)

// Finder collects cover candidates for a release group.
type Finder struct {
	// MB is the shared, rate-limited MusicBrainz client.
	MB  *musicbrainz.Client
	CAA *CAA
	// Fanart is optional; without a key it finds nothing.
	Fanart *Fanart
	// MaxReleases defaults to DefaultMaxReleases.
	MaxReleases int
	Log         *slog.Logger
}

// Query says which album to look for.
type Query struct {
	// ReleaseGroup is required.
	ReleaseGroup string
	// Release is the release the album is matched to; its images win ties.
	Release string
}

// Find returns the candidates for a release group, best first (see Rank).
// It lists the releases of the group at MusicBrainz, asks the Cover Art
// Archive for the front images of the best-ranked ones (one request after
// the other, at most MaxReleases) and adds fanart.tv covers when a key is set.
func (f *Finder) Find(ctx context.Context, q Query) ([]Candidate, error) {
	var out []Candidate
	var firstErr error
	fail := func(err error) {
		if firstErr == nil {
			firstErr = err
		}
	}

	rels, err := f.MB.ReleasesOfGroup(ctx, q.ReleaseGroup)
	switch {
	case errors.Is(err, musicbrainz.ErrNotFound):
		rels = nil
	case err != nil:
		return nil, err
	}
	for _, rel := range pickReleases(rels, q.Release, f.maxReleases()) {
		fronts, err := f.CAA.Fronts(ctx, rel.ID)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if !errors.Is(err, ErrNotFound) {
				if f.Log != nil {
					f.Log.Warn("cover art archive lookup failed", "release", rel.ID, "err", err)
				}
				fail(err)
				continue
			}
		}
		for i, im := range fronts {
			if i >= maxPerRelease {
				break
			}
			out = append(out, Candidate{
				ID: MakeID(SourceCAA, im.URL), Source: SourceCAA, URL: im.URL, PreviewURL: im.Preview,
				Width: im.Width, Height: im.Width,
				ReleaseMBID: rel.ID, Country: rel.Country, Date: rel.Date, Disambiguation: rel.Disambiguation, Status: rel.Status,
				Comment: im.Comment, Approved: im.Approved,
				Clean: CleanOf(rel.Disambiguation, im.Comment), Mine: strings.EqualFold(rel.ID, q.Release),
			})
		}
	}

	if f.Fanart.Enabled() {
		covers, err := f.Fanart.AlbumCovers(ctx, q.ReleaseGroup)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if f.Log != nil {
				f.Log.Warn("fanart.tv lookup failed", "err", err)
			}
			fail(err)
		}
		for _, c := range covers {
			out = append(out, Candidate{
				ID: MakeID(SourceFanart, c.URL), Source: SourceFanart, URL: c.URL, PreviewURL: fanartPreview(c.URL), Likes: c.Likes,
			})
		}
	}
	// A failed lookup that left us with nothing is an error, so the album is
	// tried again instead of being remembered as "no art".
	if len(out) == 0 && firstErr != nil {
		return nil, firstErr
	}
	Rank(out)
	return out, nil
}

func (f *Finder) maxReleases() int {
	if f.MaxReleases > 0 {
		return f.MaxReleases
	}
	return DefaultMaxReleases
}

// pickReleases chooses the releases to ask the Cover Art Archive about: those
// with a front image, ranked like candidates would be (clean marked first,
// the album's own release, official, earliest), at most n.
func pickReleases(rels []musicbrainz.Release, mine string, n int) []musicbrainz.Release {
	var items []Candidate
	byID := map[string]musicbrainz.Release{}
	for _, r := range rels {
		if !r.CoverArt.Front {
			continue
		}
		byID[r.ID] = r
		items = append(items, Candidate{
			ID: r.ID, Status: r.Status, Date: r.Date, Clean: CleanStatus(r.Disambiguation),
			Mine: strings.EqualFold(r.ID, mine),
		})
	}
	Rank(items)
	var out []musicbrainz.Release
	for _, c := range items {
		if len(out) >= n {
			break
		}
		out = append(out, byID[c.ID])
	}
	return out
}

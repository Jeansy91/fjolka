package artwork

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/jeansy91/fjolka/internal/logsafe"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
)

const (
	// DefaultMaxReleases is how many releases of a release group are asked
	// for images per album, best ranked first.
	DefaultMaxReleases = 12
	// maxPerRelease limits the front images taken from one release.
	maxPerRelease = 3
	// DefaultCAATimeout caps the Cover Art Archive requests of one lookup.
	DefaultCAATimeout = 25 * time.Second
)

// Finder collects cover candidates for a release group.
type Finder struct {
	// MB is the shared, rate-limited MusicBrainz client.
	MB  *musicbrainz.Client
	CAA *CAA
	// Fanart is optional; without a key it finds nothing.
	Fanart *Fanart
	// Apple is optional (nil = off); only the manual picker uses it.
	Apple *Apple
	// CAATimeout caps all Cover Art Archive requests of one lookup; the
	// releases not yet asked then use the redirect URLs. Default DefaultCAATimeout.
	CAATimeout time.Duration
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
	// Artist and Title name the album for sources that search by name
	// (Apple Music).
	Artist, Title string
	// SortName is the artist's MusicBrainz sort name ("Crosses" for "†††"),
	// "" when unknown; Apple Music tries it as a second search term.
	SortName string
}

// Find returns the candidates of the automatic job for a release group, best
// first (see Rank): the Cover Art Archive (FindCAA) and, with a key,
// fanart.tv (FindFanart). Apple Music is deliberately not asked here: it
// matches by name only and is offered in the manual picker (FindApple).
//
// A failed source doesn't hide the others; only when nothing was found and a
// lookup failed is that error returned, so the album is tried again instead
// of being remembered as "no art".
func (f *Finder) Find(ctx context.Context, q Query) ([]Candidate, error) {
	out, firstErr := f.FindCAA(ctx, q)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	fan, err := f.FindFanart(ctx, q)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	out = append(out, fan...)
	if firstErr == nil {
		firstErr = err
	}
	if len(out) == 0 && firstErr != nil {
		return nil, firstErr
	}
	Rank(out)
	return out, nil
}

// FindCAA lists the releases of the group at MusicBrainz and asks the Cover
// Art Archive for the front images of the best-ranked ones (one request after
// the other, at most MaxReleases). A release whose lookup fails (other than 404) is offered by its redirect URLs
// ({base}/release/{id}/front-1200 and front-500), as the whole lookup is
// capped at CAATimeout. When MusicBrainz fails (other than not
// knowing the group), the front image the Cover Art Archive has chosen for
// the whole release group is returned instead, without release information;
// only if that fails too, the MusicBrainz error is returned.
func (f *Finder) FindCAA(ctx context.Context, q Query) ([]Candidate, error) {
	var out []Candidate
	rels, err := f.MB.ReleasesOfGroup(ctx, q.ReleaseGroup)
	switch {
	case errors.Is(err, musicbrainz.ErrNotFound):
		rels = nil
	case err != nil:
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if f.Log != nil {
			f.Log.Warn("musicbrainz release list failed, trying the cover art archive by release group", "err", err)
		}
		fronts, gerr := f.CAA.GroupFronts(ctx, q.ReleaseGroup)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if gerr != nil || len(fronts) == 0 {
			// Nothing known about the group's art; the MusicBrainz error is the
			// real reason, and the album must be tried again later.
			return nil, err
		}
		for i, im := range fronts {
			if i >= maxPerRelease {
				break
			}
			out = append(out, caaCandidate(im, musicbrainz.Release{}, q))
		}
		Rank(out)
		return out, nil
	}
	// The whole lookup is capped: the per-request timeout of the client would
	// otherwise add up over the releases asked one after the other.
	lctx, cancel := context.WithTimeout(ctx, f.caaTimeout())
	defer cancel()
	for _, rel := range pickReleases(rels, q.Release, f.maxReleases()) {
		if lctx.Err() == nil {
			fronts, err := f.CAA.Fronts(lctx, rel.ID)
			if err == nil {
				for i, im := range fronts {
					if i >= maxPerRelease {
						break
					}
					out = append(out, caaCandidate(im, rel, q))
				}
				continue
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if errors.Is(err, ErrNotFound) {
				continue
			}
			if f.Log != nil {
				f.Log.Warn("cover art archive lookup failed, using the redirect urls", "release", rel.ID, "err", logsafe.Err(err))
			}
		} else if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// The JSON endpoint redirects to an archive.org node that is often slow
		// or down. MusicBrainz says the release has a front image, so offer the
		// stable redirect URLs, which are followed when downloading.
		out = append(out, f.CAA.redirectCandidate(rel, q))
	}
	Rank(out)
	return out, nil
}

// caaTimeout is the cap for all Cover Art Archive requests of one lookup.
func (f *Finder) caaTimeout() time.Duration {
	if f.CAATimeout > 0 {
		return f.CAATimeout
	}
	return DefaultCAATimeout
}

// redirectCandidate is the front image of a release by its redirect URLs,
// without asking the JSON endpoint.
func (c *CAA) redirectCandidate(rel musicbrainz.Release, q Query) Candidate {
	id := url.PathEscape(rel.ID)
	return caaCandidate(Image{URL: c.base + "/release/" + id + "/front-1200", Preview: c.base + "/release/" + id + "/front-500", Small: c.base + "/release/" + id + "/front-500"}, rel, q)
}

func caaCandidate(im Image, rel musicbrainz.Release, q Query) Candidate {
	return Candidate{
		ID: MakeID(SourceCAA, im.URL), Source: SourceCAA, URL: im.URL, PreviewURL: im.Preview,
		nominalWidth: im.Width, smallURL: im.Small,
		ReleaseMBID: rel.ID, Country: rel.Country, Date: rel.Date, Disambiguation: rel.Disambiguation, Status: rel.Status,
		Comment: im.Comment, Approved: im.Approved,
		Clean: LogoOf(rel.Disambiguation, im.Comment), edited: editedOf(rel.Disambiguation, im.Comment), Mine: rel.ID != "" && strings.EqualFold(rel.ID, q.Release),
	}
}

// FindFanart returns the fanart.tv covers of the release group, ranked. It
// finds nothing without a key.
func (f *Finder) FindFanart(ctx context.Context, q Query) ([]Candidate, error) {
	if !f.Fanart.Enabled() {
		return nil, nil
	}
	covers, err := f.Fanart.AlbumCovers(ctx, q.ReleaseGroup)
	if err != nil {
		if ctx.Err() == nil && f.Log != nil {
			f.Log.Warn("fanart.tv lookup failed", "err", err)
		}
		return nil, err
	}
	var out []Candidate
	for _, c := range covers {
		out = append(out, Candidate{
			ID: MakeID(SourceFanart, c.URL), Source: SourceFanart, URL: c.URL, PreviewURL: fanartPreview(c.URL), Likes: c.Likes,
		})
	}
	Rank(out)
	return out, nil
}

// FindApple searches Apple Music by artist and album title (Query.Artist and
// Query.Title), ranked. It needs no release group and finds nothing when the
// source is switched off.
func (f *Finder) FindApple(ctx context.Context, q Query) ([]Candidate, error) {
	out, err := f.Apple.albums(ctx, q.Artist, q.SortName, q.Title, f.Log)
	if err != nil {
		if ctx.Err() == nil && f.Log != nil {
			f.Log.Warn("apple music lookup failed", "err", err)
		}
		return nil, err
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
// with a front image, ranked like candidates would be (no logo first, clean
// editions, the album's own release, official, earliest), at most n.
func pickReleases(rels []musicbrainz.Release, mine string, n int) []musicbrainz.Release {
	var items []Candidate
	byID := map[string]musicbrainz.Release{}
	for _, r := range rels {
		if !r.CoverArt.Front {
			continue
		}
		byID[r.ID] = r
		items = append(items, Candidate{
			ID: r.ID, Status: r.Status, Date: r.Date, Clean: LogoStatus(r.Disambiguation), edited: editedOf(r.Disambiguation, ""),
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

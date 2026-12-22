package importer

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/jeansy91/fjolka/internal/musicbrainz"
)

// TrackData is what a naming template sees for a track of a release. ext is
// the extension of the file, with or without the dot.
func TrackData(rel *musicbrainz.Release, t Track, ext string) Data {
	year := rel.Year()
	if year <= 0 {
		year = rel.ReleaseGroup.Year()
	}
	return Data{
		AlbumArtist: musicbrainz.CreditName(rel.ArtistCredit), AlbumArtistCurrent: CurrentCreditName(rel.ArtistCredit), Artist: musicbrainz.CreditName(t.Credit), Album: rel.Title,
		Year: year, OriginalYear: rel.ReleaseGroup.Year(), Title: t.Title, Track: t.Pos, Disc: t.Disc, Discs: len(rel.Media), Ext: strings.TrimPrefix(ext, "."),
	}
}

// CurrentCreditName joins the present names of the artists of a credit
// (the artist entities, not the names credited on the release).
func CurrentCreditName(cs []musicbrainz.Credit) string {
	var b strings.Builder
	for _, c := range cs {
		name := c.Artist.Name
		if name == "" {
			name = c.Name
		}
		b.WriteString(name)
		b.WriteString(c.JoinPhrase)
	}
	return b.String()
}

// RenamePlan is where a file belongs according to a template.
type RenamePlan struct {
	// From is the current path, To the one below the library root the template yields.
	From, To string
	// Rel is To relative to the root with "/".
	Rel string
}

// Moves reports whether the file has to change its place.
func (r RenamePlan) Moves() bool { return r.From != r.To }

// PlanRename works out the path a file gets below root. It touches nothing, so
// it serves imports as well as a preview of renaming files already in the
// library. An error means the template can't name this file, or yields a path
// outside root.
func PlanRename(tpl *Template, root, from string, d Data) (RenamePlan, error) {
	rel, err := tpl.Render(d)
	if err != nil {
		return RenamePlan{}, err
	}
	to := filepath.Join(root, filepath.FromSlash(rel))
	if !Under(root, to) {
		return RenamePlan{}, fmt.Errorf("%w: %s", ErrTemplate("the template leaves the library"), rel)
	}
	return RenamePlan{From: from, To: to, Rel: rel}, nil
}

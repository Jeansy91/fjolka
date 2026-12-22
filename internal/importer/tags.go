package importer

import (
	"slices"
	"strconv"
	"strings"

	"go.senan.xyz/taglib"

	"github.com/jeansy91/fjolka/internal/musicbrainz"
)

// variousArtistsMBID is MusicBrainz's "Various Artists".
const variousArtistsMBID = "89ad4ac3-39f7-470e-963a-56509c546377"

// managed are the tags the importer writes (or removes when it has no value
// for them). Everything else is up to the TagPolicy; the embedded cover is
// not a tag and stays.
var managed = []string{
	taglib.Title, taglib.Artist, taglib.Artists, taglib.ArtistSort, taglib.Album, taglib.AlbumArtist, taglib.AlbumArtistSort,
	taglib.TrackNumber, "TRACKTOTAL", taglib.DiscNumber, "DISCTOTAL", taglib.Date, taglib.OriginalDate,
	taglib.Media, taglib.ReleaseCountry, taglib.ReleaseStatus, taglib.Compilation,
	taglib.MusicBrainzAlbumID, taglib.MusicBrainzReleaseGroupID, taglib.MusicBrainzArtistID, taglib.MusicBrainzAlbumArtistID,
	taglib.MusicBrainzTrackID, taglib.MusicBrainzReleaseTrackID,
	// Spellings other taggers use for the same things.
	"TOTALTRACKS", "TOTALDISCS", "TRACKS", "DISCS", "YEAR",
}

// BuildTags plans the tags of a file once it carries the data of a track of
// the release and is cleaned by the policy.
func BuildTags(existing map[string][]string, rel *musicbrainz.Release, t Track, p TagPolicy) TagChange {
	return PlanTags(existing, ReleaseTags(rel, t), p)
}

// ReleaseTags returns the tags MusicBrainz knows for a track of a release.
// ORIGINALYEAR, DISCSUBTITLE, LABEL, CATALOGNUMBER, BARCODE, ISRC and
// RELEASETYPE are not managed: without a value here the file keeps its own.
func ReleaseTags(rel *musicbrainz.Release, t Track) map[string][]string {
	out := make(map[string][]string, 24)
	set := func(key string, vals ...string) {
		var keep []string
		for _, v := range vals {
			if v = strings.TrimSpace(v); v != "" {
				keep = append(keep, v)
			}
		}
		if len(keep) > 0 {
			out[key] = keep
		}
	}
	artists := names(t.Credit)
	set(taglib.Title, t.Title)
	set(taglib.Artist, musicbrainz.CreditName(t.Credit))
	if len(artists) > 1 {
		set(taglib.Artists, artists...)
	}
	set(taglib.ArtistSort, sortName(t.Credit))
	set(taglib.Album, rel.Title)
	set(taglib.AlbumArtist, musicbrainz.CreditName(rel.ArtistCredit))
	set(taglib.AlbumArtistSort, sortName(rel.ArtistCredit))
	set(taglib.TrackNumber, itoaPos(t.Pos))
	set("TRACKTOTAL", itoaPos(t.Total))
	set(taglib.DiscNumber, itoaPos(t.Disc))
	set("DISCTOTAL", itoaPos(len(rel.Media)))
	set(taglib.Date, rel.Date)
	set(taglib.OriginalDate, rel.ReleaseGroup.FirstReleaseDate)
	if len(rel.Media) > 0 {
		set(taglib.Media, rel.Media[min(max(t.Disc, 1), len(rel.Media))-1].Format)
	}
	set(taglib.ReleaseCountry, rel.Country)
	set(taglib.ReleaseStatus, rel.Status)
	set(taglib.MusicBrainzAlbumID, rel.ID)
	set(taglib.MusicBrainzReleaseGroupID, rel.ReleaseGroup.ID)
	set(taglib.MusicBrainzArtistID, ids(t.Credit)...)
	set(taglib.MusicBrainzAlbumArtistID, ids(rel.ArtistCredit)...)
	set(taglib.MusicBrainzTrackID, t.Recording)
	set(taglib.MusicBrainzReleaseTrackID, t.ID)
	if y := rel.ReleaseGroup.Year(); y > 0 {
		set("ORIGINALYEAR", strconv.Itoa(y))
	}
	if len(rel.Media) > 0 {
		set("DISCSUBTITLE", rel.Media[min(max(t.Disc, 1), len(rel.Media))-1].Title)
	}
	var labels, numbers []string
	for _, l := range rel.LabelInfo {
		if l.Label != nil {
			labels = append(labels, known(l.Label.Name))
		}
		numbers = append(numbers, known(l.CatalogNumber))
	}
	set("LABEL", dedupe(labels)...)
	set("CATALOGNUMBER", dedupe(numbers)...)
	set("BARCODE", known(rel.Barcode))
	set("ISRC", dedupe(t.ISRCs)...)
	var types []string
	if p := rel.ReleaseGroup.PrimaryType; p != "" {
		types = append(types, strings.ToLower(p))
	}
	for _, s := range rel.ReleaseGroup.SecondaryTypes {
		types = append(types, strings.ToLower(s))
	}
	set("RELEASETYPE", types...)
	if slices.Contains(ids(rel.ArtistCredit), variousArtistsMBID) {
		set(taglib.Compilation, "1")
	}
	return out
}

// known drops MusicBrainz's placeholders for "there is none".
func known(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "[none]", "[no label]":
		return ""
	}
	return v
}

func itoaPos(n int) string {
	if n <= 0 {
		return ""
	}
	return strconv.Itoa(n)
}

func names(cs []musicbrainz.Credit) []string {
	var out []string
	for _, c := range cs {
		n := c.Artist.Name
		if n == "" {
			n = c.Name
		}
		out = append(out, n)
	}
	return out
}

func ids(cs []musicbrainz.Credit) []string {
	var out []string
	for _, c := range cs {
		if c.Artist.ID != "" {
			out = append(out, c.Artist.ID)
		}
	}
	return out
}

// sortName joins the sort names of a credit; only a single artist has a
// reliable one.
func sortName(cs []musicbrainz.Credit) string {
	if len(cs) == 1 {
		return cs[0].Artist.SortName
	}
	var b strings.Builder
	for _, c := range cs {
		n := c.Artist.SortName
		if n == "" {
			return ""
		}
		b.WriteString(n)
		b.WriteString(c.JoinPhrase)
	}
	return b.String()
}

// WriteTags replaces the tags of the file at path and leaves one tag container
// in it (no stale ID3v1 or APEv2 copy, one Vorbis comment block). Audio data
// stays as it is.
func WriteTags(path string, tags map[string][]string) error {
	if err := taglib.WriteTags(path, tags, taglib.Clear); err != nil {
		return err
	}
	_, err := StripExtraTags(path)
	return err
}

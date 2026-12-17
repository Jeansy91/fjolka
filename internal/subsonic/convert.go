package subsonic

import (
	"path"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// ignoredArticles are the leading words the scanner skips when it builds the
// sort key of a name (see textnorm.SortKey).
const ignoredArticles = "The Die Der Das"

// libraryName is the name of the one music folder.
const libraryName = "Music"

var audioTypes = map[string]string{
	"mp3": "audio/mpeg", "flac": "audio/flac", "m4a": "audio/mp4", "mp4": "audio/mp4",
	"aac": "audio/aac", "ogg": "audio/ogg", "oga": "audio/ogg", "opus": "audio/ogg",
	"wav": "audio/wav", "aif": "audio/aiff", "aiff": "audio/aiff", "wv": "audio/x-wavpack",
	"ape": "audio/x-ape", "wma": "audio/x-ms-wma", "mpc": "audio/x-musepack", "dsf": "audio/x-dsf",
}

func contentType(ext string) string {
	if ct, ok := audioTypes[ext]; ok {
		return ct
	}
	return "application/octet-stream"
}

// formatTime renders a time as xs:dateTime in UTC.
func formatTime(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

func formatTimePtr(t *time.Time) string {
	if t == nil {
		return ""
	}
	return formatTime(*t)
}

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

// safeName keeps a name usable as one path element.
func safeName(s string) string {
	s = strings.NewReplacer("/", "_", "\\", "_").Replace(strings.TrimSpace(s))
	if s == "" {
		return "_"
	}
	return s
}

func ext(p string) string {
	return strings.TrimPrefix(strings.ToLower(path.Ext(strings.ReplaceAll(p, "\\", "/"))), ".")
}

func genreItems(g string) []ItemGenre {
	if g == "" {
		return nil
	}
	return []ItemGenre{{Name: g}}
}

func (r songRow) child() Child {
	suffix := ext(r.Path)
	if suffix == "" {
		suffix = r.Format
	}
	c := Child{
		ID: trackID(r.ID), Parent: albumID(r.AlbumID), Title: r.Title, Album: r.Album, Artist: r.Artist,
		Track: deref(r.TrackNo), Year: deref(r.Year), Genre: deref(r.Genre), Size: r.Size,
		ContentType: contentType(suffix), Suffix: suffix, Duration: (r.DurationMS + 500) / 1000, BitRate: deref(r.Bitrate),
		// A made-up path, so clients that show it don't learn the real folder layout.
		Path:       safeName(r.AlbumArtist) + "/" + safeName(r.Album) + "/" + safeName(path.Base(strings.ReplaceAll(r.Path, "\\", "/"))),
		DiscNumber: deref(r.DiscNo), Created: formatTime(r.Created), Starred: formatTimePtr(r.Starred), UserRating: r.Rating,
		AlbumID: albumID(r.AlbumID), ArtistID: artistID(r.ArtistID), Type: "music", PlayCount: r.PlayCount,
		Played: formatTimePtr(r.Played), SamplingRate: deref(r.SampleRate), BitDepth: deref(r.BitDepth),
		ChannelCount: deref(r.Channels), MusicBrainzID: deref(r.MBID), SortName: r.Title, MediaType: "song",
		DisplayArtist: r.Artist, DisplayAlbumArtist: r.AlbumArtist, Genres: genreItems(deref(r.Genre)),
		Artists:      []ItemArtist{{ID: artistID(r.ArtistID), Name: r.Artist}},
		AlbumArtists: []ItemArtist{{ID: artistID(r.AlbumArtistID), Name: r.AlbumArtist}},
	}
	if r.HasCover {
		c.CoverArt = coverID(prefixAlbum, r.AlbumID, r.CoverRev)
	}
	return c
}

func songChildren(rows []songRow) []Child {
	out := make([]Child, len(rows))
	for i, r := range rows {
		out[i] = r.child()
	}
	return out
}

func (a albumRow) id3() AlbumID3 {
	out := AlbumID3{
		ID: albumID(a.ID), Name: a.Title, Artist: a.Artist, ArtistID: artistID(a.ArtistID),
		SongCount: a.TrackCount, Duration: int((a.DurationMS + 500) / 1000), PlayCount: a.PlayCount,
		Created: formatTime(a.Created), Starred: formatTimePtr(a.Starred), UserRating: a.Rating, Year: deref(a.Year), Genre: deref(a.Genre),
		Played: formatTimePtr(a.Played), MusicBrainzID: deref(a.MBID), IsCompilation: a.Compilation, SortName: a.SortKey,
		DisplayArtist: a.Artist, Genres: genreItems(deref(a.Genre)),
		Artists: []ItemArtist{{ID: artistID(a.ArtistID), Name: a.Artist}},
	}
	if a.HasCover {
		out.CoverArt = coverID(prefixAlbum, a.ID, a.CoverRev)
	}
	return out
}

// dir is the album as a folder entry of the folder-style endpoints.
func (a albumRow) dir() Child {
	c := Child{
		ID: albumID(a.ID), Parent: artistID(a.ArtistID), IsDir: true, Title: a.Title, Album: a.Title, Artist: a.Artist,
		Year: deref(a.Year), Genre: deref(a.Genre), Created: formatTime(a.Created), Starred: formatTimePtr(a.Starred), UserRating: a.Rating,
		ArtistID: artistID(a.ArtistID), PlayCount: a.PlayCount, Played: formatTimePtr(a.Played),
		MusicBrainzID: deref(a.MBID), SortName: a.SortKey, MediaType: "album", DisplayArtist: a.Artist,
		Genres: genreItems(deref(a.Genre)), Artists: []ItemArtist{{ID: artistID(a.ArtistID), Name: a.Artist}},
	}
	if a.HasCover {
		c.CoverArt = coverID(prefixAlbum, a.ID, a.CoverRev)
	}
	return c
}

func albumList(rows []albumRow) []AlbumID3 {
	out := make([]AlbumID3, len(rows))
	for i, r := range rows {
		out[i] = r.id3()
	}
	return out
}

func albumDirs(rows []albumRow) []Child {
	out := make([]Child, len(rows))
	for i, r := range rows {
		out[i] = r.dir()
	}
	return out
}

func (a artistRow) coverArt() string {
	if a.HasPhoto || a.HasCover {
		return coverID(prefixArtist, a.ID, a.PhotoRev)
	}
	return ""
}

func (a artistRow) id3() ArtistID3 {
	return ArtistID3{
		ID: artistID(a.ID), Name: a.Name, CoverArt: a.coverArt(), AlbumCount: a.AlbumCount,
		MusicBrainzID: deref(a.MBID), SortName: a.SortKey,
		Starred: formatTimePtr(a.Starred), UserRating: a.Rating,
	}
}

// folder is the artist of the folder-style endpoints.
func (a artistRow) folder() Artist {
	return Artist{ID: artistID(a.ID), Name: a.Name, Starred: formatTimePtr(a.Starred), UserRating: a.Rating}
}

func (a artistRow) dir() Child {
	return Child{
		ID: artistID(a.ID), IsDir: true, Title: a.Name, Artist: a.Name, CoverArt: a.coverArt(),
		MusicBrainzID: deref(a.MBID), SortName: a.SortKey, MediaType: "artist",
		Starred: formatTimePtr(a.Starred), UserRating: a.Rating,
	}
}

// indexLetter is the index an artist is filed under: the first letter of the
// sort key, or "#" for digits and symbols.
func indexLetter(sortKey string) string {
	r, _ := utf8.DecodeRuneInString(sortKey)
	if r == utf8.RuneError || !unicode.IsLetter(r) {
		return "#"
	}
	return string(unicode.ToUpper(r))
}

// groupArtists files artists (already in sort order) under their index letters.
func groupArtists[T any](rows []artistRow, conv func(artistRow) T) (names []string, groups map[string][]T) {
	groups = map[string][]T{}
	for _, a := range rows {
		l := indexLetter(a.SortKey)
		if _, ok := groups[l]; !ok {
			names = append(names, l)
		}
		groups[l] = append(groups[l], conv(a))
	}
	return names, groups
}

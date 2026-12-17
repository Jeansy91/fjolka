package scanner

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"go.senan.xyz/taglib"
)

// audioExts lists the file types the scanner picks up.
var audioExts = map[string]bool{
	".mp3": true, ".flac": true, ".m4a": true, ".mp4": true, ".aac": true,
	".ogg": true, ".oga": true, ".opus": true, ".wav": true, ".aif": true,
	".aiff": true, ".wv": true, ".ape": true, ".wma": true, ".mpc": true,
	".dsf": true,
}

var imageExts = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".webp": true}

// coverNames are preferred folder images, in order of preference.
var coverNames = []string{"cover", "folder", "front", "album", "albumart"}

const (
	unknownArtist  = "Unknown Artist"
	unknownAlbum   = "Unknown Album"
	variousArtists = "Various Artists"
)

// fileInfo is a file found on disk that needs (re)reading.
type fileInfo struct {
	path    string
	size    int64
	mtimeUS int64
}

// trackMeta is everything the scanner stores for one audio file.
type trackMeta struct {
	fileInfo
	title            string
	artist           string
	artistSort       string
	artistMBID       string
	albumArtist      string
	albumArtistSort  string
	albumArtistMBID  string
	album            string
	albumMBID        string
	releaseGroupMBID string
	compilation      bool
	discNo           *int
	trackNo          *int
	year             *int
	genre            string
	durationMS       int
	format           string
	codec            string
	bitrate          int
	sampleRate       int
	bitDepth         int
	channels         int
	mbid             string
	releaseTrackMBID string
	coverPath        string
}

func readTrack(f fileInfo, coverFor func(dir string) string) (trackMeta, error) {
	tags, err := taglib.ReadTags(f.path)
	if err != nil {
		return trackMeta{}, err
	}
	props, err := taglib.ReadProperties(f.path)
	if err != nil {
		return trackMeta{}, err
	}
	first := func(key string) string {
		for _, v := range tags[key] {
			if v = strings.TrimSpace(v); v != "" {
				return v
			}
		}
		return ""
	}
	joined := func(key string) string {
		var vals []string
		for _, v := range tags[key] {
			if v = strings.TrimSpace(v); v != "" {
				vals = append(vals, v)
			}
		}
		return strings.Join(vals, ", ")
	}

	m := trackMeta{
		fileInfo:         f,
		title:            first(taglib.Title),
		artist:           joined(taglib.Artist),
		artistSort:       first(taglib.ArtistSort),
		artistMBID:       uuidOrEmpty(first(taglib.MusicBrainzArtistID)),
		albumArtist:      joined(taglib.AlbumArtist),
		albumArtistSort:  first(taglib.AlbumArtistSort),
		albumArtistMBID:  uuidOrEmpty(first(taglib.MusicBrainzAlbumArtistID)),
		album:            first(taglib.Album),
		albumMBID:        uuidOrEmpty(first(taglib.MusicBrainzAlbumID)),
		releaseGroupMBID: uuidOrEmpty(first(taglib.MusicBrainzReleaseGroupID)),
		compilation:      first(taglib.Compilation) == "1",
		discNo:           leadingInt(first(taglib.DiscNumber)),
		trackNo:          leadingInt(first(taglib.TrackNumber)),
		year:             parseYear(first(taglib.Date), first(taglib.OriginalDate)),
		genre:            first(taglib.Genre),
		durationMS:       int(props.Length.Milliseconds()),
		format:           strings.TrimPrefix(strings.ToLower(filepath.Ext(f.path)), "."),
		codec:            props.InnerCodec,
		bitrate:          int(props.BitRate),
		sampleRate:       int(props.SampleRate),
		bitDepth:         int(props.BitDepth),
		channels:         int(props.Channels),
		mbid:             uuidOrEmpty(first(taglib.MusicBrainzTrackID)),
		releaseTrackMBID: uuidOrEmpty(first(taglib.MusicBrainzReleaseTrackID)),
	}
	if m.codec == "" {
		m.codec = props.Format
	}
	if m.title == "" {
		m.title = strings.TrimSuffix(filepath.Base(f.path), filepath.Ext(f.path))
	}
	if m.artist == "" {
		m.artist = m.albumArtist
	}
	if m.artist == "" {
		m.artist = unknownArtist
	}
	if m.albumArtist == "" {
		if m.compilation {
			m.albumArtist = variousArtists
		} else {
			m.albumArtist = m.artist
			m.albumArtistSort = m.artistSort
			m.albumArtistMBID = m.artistMBID
		}
	}
	if m.album == "" {
		m.album = unknownAlbum
	}
	if c := coverFor(filepath.Dir(f.path)); c != "" {
		m.coverPath = c
	} else if len(props.Images) > 0 {
		m.coverPath = f.path
	}
	return m, nil
}

// findCover returns the best image file in dir, or "".
func findCover(dir string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	best, bestRank := "", len(coverNames)+1
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		ext := strings.ToLower(filepath.Ext(name))
		if !imageExts[ext] {
			continue
		}
		stem := strings.ToLower(strings.TrimSuffix(name, filepath.Ext(name)))
		rank := len(coverNames)
		for i, c := range coverNames {
			if stem == c {
				rank = i
				break
			}
		}
		if rank < bestRank || (rank == bestRank && name < filepath.Base(best)) {
			best, bestRank = filepath.Join(dir, name), rank
		}
	}
	return best
}

var leadingDigits = regexp.MustCompile(`^\s*(\d+)`)

// leadingInt parses values like "3", "03" or "3/12".
func leadingInt(s string) *int {
	m := leadingDigits.FindStringSubmatch(s)
	if m == nil {
		return nil
	}
	n, err := strconv.Atoi(m[1])
	if err != nil || n <= 0 || n > 10000 {
		return nil
	}
	return &n
}

var yearRe = regexp.MustCompile(`\b(1[0-9]{3}|2[0-9]{3})\b`)

func parseYear(values ...string) *int {
	for _, v := range values {
		if m := yearRe.FindString(v); m != "" {
			n, _ := strconv.Atoi(m)
			return &n
		}
	}
	return nil
}

var uuidRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func uuidOrEmpty(s string) string {
	if uuidRe.MatchString(s) {
		return strings.ToLower(s)
	}
	return ""
}

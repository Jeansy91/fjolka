package scanner

import (
	"bytes"
	"image"
	_ "image/jpeg" // registers the JPEG decoder
	_ "image/png"  // registers the PNG decoder
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.senan.xyz/taglib"
	_ "golang.org/x/image/webp" // registers the WebP decoder
)

// audioExts lists the file types the scanner picks up.
var audioExts = map[string]bool{
	".mp3": true, ".flac": true, ".m4a": true, ".mp4": true, ".aac": true,
	".ogg": true, ".oga": true, ".opus": true, ".wav": true, ".aif": true,
	".aiff": true, ".wv": true, ".ape": true, ".wma": true, ".mpc": true,
	".dsf": true,
}

var imageExts = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".webp": true}

// coverNames are preferred folder images, in order of preference. Below them
// rank the names starting with "albumart" (Windows Media Player leaves
// AlbumArtSmall.jpg and AlbumArt_{GUID}_Large.jpg), then any other image.
var coverNames = []string{"cover", "folder", "front", "album", "albumart"}

const (
	// goodCoverSide is the shorter side in pixels from which the preferred
	// folder image is used without looking any further.
	goodCoverSide = 500
	// maxArtProbes is how many audio files of a folder are asked for embedded art.
	maxArtProbes = 3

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
	artistMBIDs      []string // all of them, also several in one value
	albumArtist      string
	albumArtistSort  string
	albumArtistMBID  string
	albumArtistMBIDs []string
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
	// coverSmall marks a folder image below goodCoverSide, which loses against
	// the covers of the album's other folders.
	coverSmall bool
}

func readTrack(f fileInfo, coverFor func(dir string) folderCover) (trackMeta, error) {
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
		artistMBIDs:      allUUIDs(tags[taglib.MusicBrainzArtistID]),
		albumArtist:      joined(taglib.AlbumArtist),
		albumArtistSort:  first(taglib.AlbumArtistSort),
		albumArtistMBID:  uuidOrEmpty(first(taglib.MusicBrainzAlbumArtistID)),
		albumArtistMBIDs: allUUIDs(tags[taglib.MusicBrainzAlbumArtistID]),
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
			m.albumArtistMBIDs = m.artistMBIDs
		}
	}
	if m.album == "" {
		m.album = unknownAlbum
	}
	if c := coverFor(filepath.Dir(f.path)); c.path != "" {
		m.coverPath, m.coverSmall = c.path, c.small
	} else if len(props.Images) > 0 {
		m.coverPath = f.path
	}
	return m, nil
}

// folderCover is the cover all tracks of a folder with an image share.
type folderCover struct {
	// path is a folder image, or an audio file whose embedded art is larger
	// than the folder images; "" if the folder has no image.
	path string
	// small is set for a folder image known to be below goodCoverSide.
	small bool
}

// findCover chooses the cover of the folder dir. The best named image wins if
// it is large enough or its size can't be read. A small one is compared with
// the other named images and the art embedded in the audio files: the largest
// shorter side wins, ties go to the better ranked folder image.
func findCover(dir string) folderCover {
	entries, err := os.ReadDir(dir) // sorted by name
	if err != nil {
		return folderCover{}
	}
	unnamed := len(coverNames) + 1
	ranked := make([][]string, unnamed+1) // image paths by rank
	var audio []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		ext := strings.ToLower(filepath.Ext(name))
		if audioExts[ext] && !strings.HasPrefix(name, ".") {
			audio = append(audio, filepath.Join(dir, name))
		}
		if !imageExts[ext] {
			continue
		}
		stem := strings.ToLower(strings.TrimSuffix(name, filepath.Ext(name)))
		rank := slices.Index(coverNames, stem)
		switch {
		case rank >= 0:
		case strings.HasPrefix(stem, "albumart"):
			rank = len(coverNames)
		default:
			rank = unnamed
		}
		ranked[rank] = append(ranked[rank], filepath.Join(dir, name))
	}
	images := slices.Concat(ranked...)
	if len(images) == 0 {
		return folderCover{}
	}
	best := images[0]
	side := imageSide(best)
	if side == 0 || side >= goodCoverSide {
		return folderCover{path: best}
	}
	// Only named images compete; others may well be back covers.
	for _, p := range slices.Concat(ranked[:unnamed]...) {
		if n := imageSide(p); n > side {
			best, side = p, n
		}
	}
	for _, p := range audio[:min(len(audio), maxArtProbes)] {
		b, err := taglib.ReadImage(p)
		if err != nil {
			continue
		}
		if n := shorterSide(bytes.NewReader(b)); n > 0 {
			if n > side {
				return folderCover{path: p}
			}
			break
		}
	}
	return folderCover{path: best, small: side < goodCoverSide}
}

// imageSide is the shorter side of an image file in pixels, 0 if unknown.
func imageSide(path string) int {
	if fi, err := os.Stat(path); err != nil || !fi.Mode().IsRegular() {
		return 0
	}
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	return shorterSide(f)
}

// shorterSide reads only the header of an image; 0 if it can't be decoded.
func shorterSide(r io.Reader) int {
	c, _, err := image.DecodeConfig(r)
	if err != nil {
		return 0
	}
	return max(0, min(c.Width, c.Height))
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

const uuidPattern = `[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`

var (
	uuidRe  = regexp.MustCompile(`^` + uuidPattern + `$`)
	uuidsRe = regexp.MustCompile(uuidPattern)
)

// allUUIDs are the distinct IDs in the values of a tag, in order. Picard joins
// several with "/" in ID3v2.3.
func allUUIDs(values []string) []string {
	var out []string
	for _, v := range values {
		for _, id := range uuidsRe.FindAllString(v, -1) {
			if id = strings.ToLower(id); !slices.Contains(out, id) {
				out = append(out, id)
			}
		}
	}
	return out
}

func uuidOrEmpty(s string) string {
	if uuidRe.MatchString(s) {
		return strings.ToLower(s)
	}
	return ""
}

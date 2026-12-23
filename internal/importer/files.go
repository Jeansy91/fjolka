package importer

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"go.senan.xyz/taglib"

	"github.com/jeansy91/fjolka/internal/textnorm"
)

// audioExts are the files the importer takes over. Others (.ape, .dsf, .wma
// ...) are not imported; they are counted as ignored.
var audioExts = map[string]bool{
	".flac": true, ".mp3": true, ".m4a": true, ".aac": true, ".ogg": true,
	".oga": true, ".opus": true, ".wav": true, ".wv": true,
}

// IsAudio reports whether the importer takes over a file with this name.
func IsAudio(name string) bool { return audioExts[strings.ToLower(filepath.Ext(name))] }

var coverStems = []string{"cover", "folder", "front", "album", "albumart"}

// File is an audio file of a download with what its tags and name tell.
type File struct {
	// Path is the absolute path, Rel the one below the download folder with "/".
	Path string
	Rel  string
	// Ext is the lower case extension with the dot.
	Ext        string
	Size       int64
	DurationMS int
	// BitDepth and SampleRate (Hz) are read from the audio stream; 0 when unknown.
	BitDepth, SampleRate int

	Title, Artist, Album, AlbumArtist string
	// Disc and Track are 0 when neither the tags nor the names say.
	Disc, Track int
	// AlbumMBID is the MusicBrainz release ID in the tags, if any.
	AlbumMBID string
	// Tags are all tags of the file.
	Tags map[string][]string
	// Lyrics is the .lrc file next to the audio file, or "".
	Lyrics string
}

// NameTitle is the title the file name suggests: the name without extension
// and without a leading track number.
func (f File) NameTitle() string {
	base := strings.TrimSuffix(filepath.Base(f.Rel), filepath.Ext(f.Rel))
	return strings.TrimSpace(reLeadNumber.ReplaceAllString(base, ""))
}

// Source is what a download folder holds.
type Source struct {
	Files []File
	// Cover is the path of a front cover image in the folder, or "".
	Cover string
	// Ignored counts files that are no audio the importer takes (samples excluded).
	Ignored int
	// Unreadable lists audio files whose tags could not be read.
	Unreadable []string
}

var (
	reLeadNumber = regexp.MustCompile(`^\s*(?:\d{1,2}[-.])?\d{1,3}[\s._-]+(?:-\s*)?`)
	reDiscTrack  = regexp.MustCompile(`^\s*(\d{1,2})[-.](\d{2,3})\b`)
	reTrackOnly  = regexp.MustCompile(`^\s*(\d{1,3})\b`)
	reDiscDir    = regexp.MustCompile(`(?i)\b(?:cd|disc|disk|dvd)[\s._-]*0*(\d{1,2})\b`)
	reDigits     = regexp.MustCompile(`^\s*(\d+)`)
)

func skipDir(name string) bool {
	n := strings.ToLower(name)
	return strings.HasPrefix(name, ".") || n == "sample" || n == "samples" || n == "proof" || n == "proofs" || n == "__macosx" || n == "scans" || n == "artwork"
}

// ErrNotFound means the download folder does not exist (or can't be read).
var ErrNotFound = errors.New("download folder not found")

// Scan reads the audio files below root (or the file itself). It reads tags
// and durations one file after the other, so it stays light on small machines.
func Scan(root string) (Source, error) {
	var src Source
	fi, err := os.Stat(root)
	if err != nil {
		return src, fmt.Errorf("%w: %w", ErrNotFound, errors.Unwrap(err))
	}
	if !fi.IsDir() && !fi.Mode().IsRegular() {
		src.Ignored++
		return src, nil
	}
	base := root
	var paths []string
	if !fi.IsDir() {
		base = filepath.Dir(root)
		if IsAudio(root) && fi.Mode().IsRegular() {
			paths = append(paths, root)
		} else {
			src.Ignored++
		}
	} else {
		var covers []string
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				if p == root {
					return err
				}
				return nil // something unreadable inside is skipped
			}
			name := d.Name()
			if d.IsDir() {
				if p != root && skipDir(name) {
					return fs.SkipDir
				}
				return nil
			}
			if strings.HasPrefix(name, ".") {
				return nil
			}
			// Only plain files: no links, pipes or devices.
			if !d.Type().IsRegular() {
				src.Ignored++
				return nil
			}
			switch ext := strings.ToLower(filepath.Ext(name)); {
			case audioExts[ext]:
				paths = append(paths, p)
			case ext == ".jpg" || ext == ".jpeg" || ext == ".png":
				if info, err := d.Info(); err == nil && info.Size() <= maxImageBytes {
					covers = append(covers, p)
				} else {
					src.Ignored++
				}
			default:
				src.Ignored++
			}
			return nil
		})
		if err != nil {
			return src, fmt.Errorf("%w: %w", ErrNotFound, err)
		}
		src.Cover = pickCover(root, covers)
		src.Ignored += len(covers)
		if src.Cover != "" {
			src.Ignored--
		}
	}
	sort.Slice(paths, func(i, j int) bool { return naturalLess(paths[i], paths[j]) })
	for _, p := range paths {
		f, err := readFile(base, p)
		if err != nil {
			src.Unreadable = append(src.Unreadable, filepath.ToSlash(relTo(base, p)))
			continue
		}
		src.Files = append(src.Files, f)
	}
	return src, nil
}

func relTo(base, p string) string {
	r, err := filepath.Rel(base, p)
	if err != nil {
		return filepath.Base(p)
	}
	return r
}

// pickCover chooses a front cover: a file named cover, folder, front ... in
// the folder itself, or in a folder of one disc.
func pickCover(root string, images []string) string {
	best, rank := "", len(coverStems)+1
	for _, p := range images {
		stem := strings.ToLower(strings.TrimSuffix(filepath.Base(p), filepath.Ext(p)))
		r := -1
		for i, c := range coverStems {
			if stem == c {
				r = i
			}
		}
		if r < 0 {
			continue
		}
		if filepath.Dir(p) != root {
			r += len(coverStems) // deeper ones come after
		}
		if r < rank {
			best, rank = p, r
		}
	}
	return best
}

func readFile(base, p string) (File, error) {
	st, err := os.Lstat(p)
	if err != nil {
		return File{}, err
	}
	if !st.Mode().IsRegular() {
		return File{}, ErrNotRegular
	}
	tags, err := taglib.ReadTags(p)
	if err != nil {
		return File{}, err
	}
	props, err := taglib.ReadProperties(p)
	if err != nil {
		return File{}, err
	}
	rel := filepath.ToSlash(relTo(base, p))
	first := func(k string) string {
		for _, v := range tags[k] {
			if v = strings.TrimSpace(v); v != "" {
				return v
			}
		}
		return ""
	}
	f := File{
		Path: p, Rel: rel, Ext: strings.ToLower(filepath.Ext(p)), Size: st.Size(), DurationMS: int(props.Length.Milliseconds()),
		BitDepth: int(props.BitDepth), SampleRate: int(props.SampleRate),
		Title: first(taglib.Title), Artist: first(taglib.Artist), Album: first(taglib.Album), AlbumArtist: first(taglib.AlbumArtist),
		AlbumMBID: strings.ToLower(first(taglib.MusicBrainzAlbumID)), Tags: tags,
		Disc: leadingInt(first(taglib.DiscNumber)), Track: leadingInt(first(taglib.TrackNumber)),
	}
	for _, e := range []string{".lrc", ".LRC"} {
		lrc := strings.TrimSuffix(p, filepath.Ext(p)) + e
		if _, err := os.Lstat(lrc); err != nil {
			continue
		}
		// A link, a pipe, a huge or non-text file is not taken over.
		if _, err := readLyrics(lrc); err == nil {
			f.Lyrics = lrc
		}
		break
	}
	name := strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))
	if f.Track == 0 {
		if m := reDiscTrack.FindStringSubmatch(name); m != nil {
			f.Disc, f.Track = atoi(m[1]), atoi(m[2])
		} else if m := reTrackOnly.FindStringSubmatch(name); m != nil {
			f.Track = atoi(m[1])
		}
	}
	if f.Disc == 0 {
		if m := reDiscDir.FindStringSubmatch(filepath.ToSlash(filepath.Dir(rel))); m != nil {
			f.Disc = atoi(m[1])
		}
	}
	return f, nil
}

func atoi(s string) int { n, _ := strconv.Atoi(s); return n }

func leadingInt(s string) int {
	m := reDigits.FindStringSubmatch(s)
	if m == nil {
		return 0
	}
	n := atoi(m[1])
	if n > 10000 {
		return 0
	}
	return n
}

// naturalLess orders paths so that "2" comes before "10".
func naturalLess(a, b string) bool {
	a, b = strings.ToLower(a), strings.ToLower(b)
	for a != "" && b != "" {
		if isDigit(a[0]) && isDigit(b[0]) {
			i, j := digitRun(a), digitRun(b)
			x, y := strings.TrimLeft(a[:i], "0"), strings.TrimLeft(b[:j], "0")
			if len(x) != len(y) {
				return len(x) < len(y)
			}
			if x != y {
				return x < y
			}
			a, b = a[i:], b[j:]
			continue
		}
		if a[0] != b[0] {
			return a[0] < b[0]
		}
		a, b = a[1:], b[1:]
	}
	return len(a) < len(b)
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

func digitRun(s string) int {
	i := 0
	for i < len(s) && isDigit(s[i]) {
		i++
	}
	return i
}

// fold prepares a title for comparison: lower case, no accents, only letters
// and digits, single spaces.
func fold(s string) string {
	s = textnorm.Fold(s)
	var b strings.Builder
	space := true
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r > 127 {
			b.WriteRune(r)
			space = false
		} else if !space {
			b.WriteByte(' ')
			space = true
		}
	}
	return strings.TrimSpace(b.String())
}

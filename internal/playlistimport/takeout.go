package playlistimport

import (
	"archive/zip"
	"bytes"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"

	"github.com/jeansy91/fjolka/internal/textnorm"
)

// Reading a Google Takeout export of YouTube and YouTube Music.
//
// The folders and file names of a Takeout are in the language of the Google
// account ("YouTube and YouTube Music/playlists/Liked music-videos.csv" or
// "YouTube und YouTube Music/Playlists/Musik, die ich mag-Videos.csv"), so a
// file is recognised by its header, not by its path:
//
//   - a playlist: a video id column and a time column (one file per playlist,
//     named after it, with the suffix "-videos"); only ids, no titles
//   - saved songs of the music library: video id and song title, album, artists
//   - an index of the playlists (playlist id and title, no video ids)
//   - anything else is "unknown" and skipped
//
// The upload is untrusted: it is read in memory, never extracted, only
// .csv entries are read, every entry and the sum are capped (a zip bomb is
// refused), names with ".." or an absolute path are ignored, and at most
// maxArchiveRows songs are taken.
const (
	maxZipEntries   = 20000
	maxCSVBytes     = 32 << 20  // one file
	maxTotalCSV     = 128 << 20 // all files read
	maxZipRatio     = 500       // uncompressed to compressed, for entries over 1 MB
	maxArchiveRows  = 50000
	maxSkippedNames = 10
)

var errArchive = ErrBadFile

type csvKind int

const (
	csvUnknown csvKind = iota
	csvPlaylist
	csvLibrary
	csvIndex
)

type csvFile struct {
	name   string
	kind   csvKind
	tracks []SourceTrack
	// titles are the playlist titles of an index file.
	titles []string
}

// ReadArchive reads a Takeout ZIP, or a single CSV file.
func (y *YTMusic) ReadArchive(r io.ReaderAt, size int64, filename string) (Archive, error) {
	var head [4]byte
	n, _ := r.ReadAt(head[:], 0)
	var files []csvFile
	skipped := []string{}
	skippedCount := 0
	rows := 0
	truncated := false
	read := func(name string, data []byte) {
		f, ok := parseTakeoutCSV(name, data)
		if !ok || f.kind == csvUnknown {
			skippedCount++
			if len(skipped) < maxSkippedNames {
				skipped = append(skipped, path.Base(strings.ReplaceAll(name, "\\", "/")))
			}
			return
		}
		if rows+len(f.tracks) > maxArchiveRows {
			f.tracks = f.tracks[:max(maxArchiveRows-rows, 0)]
			truncated = true
		}
		rows += len(f.tracks)
		files = append(files, f)
	}
	if n >= 2 && head[0] == 'P' && head[1] == 'K' {
		zr, err := zip.NewReader(r, size)
		if err != nil {
			return Archive{}, fmt.Errorf("%w: not a readable ZIP file", errArchive)
		}
		if len(zr.File) > maxZipEntries {
			return Archive{}, fmt.Errorf("%w: too many files in the ZIP", errArchive)
		}
		entries := takeoutEntries(zr.File)
		var declared uint64
		for _, f := range entries {
			if f.UncompressedSize64 > maxCSVBytes {
				return Archive{}, fmt.Errorf("%w: a file in the ZIP is larger than %d MB", errArchive, maxCSVBytes>>20)
			}
			if f.UncompressedSize64 > 1<<20 && f.CompressedSize64 > 0 && f.UncompressedSize64/f.CompressedSize64 > maxZipRatio {
				return Archive{}, fmt.Errorf("%w: the ZIP is compressed suspiciously well", errArchive)
			}
			declared += f.UncompressedSize64
			if declared > maxTotalCSV {
				return Archive{}, fmt.Errorf("%w: the files in the ZIP are too large", errArchive)
			}
		}
		var total int64
		for _, f := range entries {
			rc, err := f.Open()
			if err != nil {
				continue
			}
			data, err := io.ReadAll(io.LimitReader(rc, maxCSVBytes+1))
			rc.Close()
			if err != nil {
				continue
			}
			total += int64(len(data))
			if len(data) > maxCSVBytes || total > maxTotalCSV {
				return Archive{}, fmt.Errorf("%w: the files in the ZIP are larger than they say", errArchive)
			}
			read(f.Name, data)
		}
	} else {
		if size > maxCSVBytes {
			return Archive{}, fmt.Errorf("%w: the file is larger than %d MB", errArchive, maxCSVBytes>>20)
		}
		data, err := io.ReadAll(io.NewSectionReader(r, 0, size))
		if err != nil {
			return Archive{}, fmt.Errorf("%w: unreadable", errArchive)
		}
		read(filename, data)
	}
	a := assembleArchive(files)
	a.Skipped, a.SkippedCount, a.Truncated = skipped, skippedCount, truncated
	return a, nil
}

// takeoutEntries picks the CSV files to read: those below a folder called
// YouTube... (whatever the language), or all if there is no such folder.
// Unsafe names are dropped.
func takeoutEntries(all []*zip.File) []*zip.File {
	var csvs, inYT []*zip.File
	for _, f := range all {
		name := f.Name
		if f.FileInfo().IsDir() || !strings.EqualFold(path.Ext(name), ".csv") || unsafeName(name) {
			continue
		}
		csvs = append(csvs, f)
		for _, seg := range strings.Split(name, "/") {
			if strings.HasPrefix(strings.ToLower(seg), "youtube") {
				inYT = append(inYT, f)
				break
			}
		}
	}
	if len(inYT) > 0 {
		return inYT
	}
	return csvs
}

// unsafeName: an absolute path, a ".." segment, a backslash or a control character.
func unsafeName(name string) bool {
	if name == "" || strings.HasPrefix(name, "/") || strings.Contains(name, "\\") || len(name) > 1024 {
		return true
	}
	for _, seg := range strings.Split(name, "/") {
		if seg == ".." {
			return true
		}
	}
	return strings.ContainsFunc(name, unicode.IsControl)
}

var videoIDRe = regexp.MustCompile(`^[A-Za-z0-9_-]{6,20}$`)

func normHeader(h string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimPrefix(h, "\ufeff")) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func containsAny(s string, subs ...string) bool {
	for _, x := range subs {
		if strings.Contains(s, x) {
			return true
		}
	}
	return false
}

// parseTakeoutCSV reads one file and decides what it is by its header.
func parseTakeoutCSV(name string, raw []byte) (csvFile, bool) {
	f := csvFile{name: name}
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	if !utf8.Valid(raw) {
		if dec, err := charmap.Windows1252.NewDecoder().Bytes(raw); err == nil {
			raw = dec
		}
	}
	cr := csv.NewReader(bytes.NewReader(raw))
	cr.Comma = detectDelimiter(raw)
	cr.FieldsPerRecord = -1
	cr.LazyQuotes = true
	head, err := cr.Read()
	if err != nil || len(head) < 2 {
		return f, false
	}
	idCol, titleCol, albumCol, timeCol, pidCol, ptitleCol := -1, -1, -1, -1, -1, -1
	var artistCols []int
	for i, h := range head {
		n := normHeader(h)
		switch {
		case idCol < 0 && (containsAny(n, "videoid") || (strings.HasPrefix(n, "id") && containsAny(n, "video", "vidéo", "vídeo"))):
			idCol = i
		case containsAny(n, "playlistid") || (containsAny(n, "playlist") && strings.HasSuffix(n, "id")):
			if pidCol < 0 {
				pidCol = i
			}
		case containsAny(n, "playlist") && containsAny(n, "title", "titel", "titre", "título", "titolo", "name"):
			if ptitleCol < 0 || containsAny(n, "original") {
				ptitleCol = i
			}
		case containsAny(n, "album"):
			if albumCol < 0 {
				albumCol = i
			}
		case containsAny(n, "artist", "interpret", "künstler", "kunstler", "artiste", "artista"):
			artistCols = append(artistCols, i)
		case containsAny(n, "title", "titel", "titre", "título", "titolo") && titleCol < 0:
			titleCol = i
		case timeCol < 0 && containsAny(n, "timestamp", "zeitstempel", "horodatage", "marcadetiempo", "creation", "erstellung", "création"):
			timeCol = i
		}
	}
	switch {
	case idCol >= 0 && titleCol >= 0:
		f.kind = csvLibrary
	case idCol >= 0:
		f.kind = csvPlaylist
		if timeCol < 0 {
			for i := range head {
				if i != idCol {
					timeCol = i
					break
				}
			}
		}
	case pidCol >= 0 && ptitleCol >= 0:
		f.kind = csvIndex
	default:
		return f, true // unknown
	}
	for {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			continue
		}
		cell := func(i int) string {
			if i < 0 || i >= len(rec) {
				return ""
			}
			return strings.TrimSpace(rec[i])
		}
		if f.kind == csvIndex {
			if t := cell(ptitleCol); t != "" && len(f.titles) < 5000 {
				f.titles = append(f.titles, t)
			}
			continue
		}
		id := cell(idCol)
		if !videoIDRe.MatchString(id) {
			continue
		}
		if len(f.tracks) >= MaxTracks {
			break
		}
		t := SourceTrack{ExternalID: id, AddedAt: parseTakeoutTime(cell(timeCol))}
		if f.kind == csvLibrary {
			t.Title, t.Album = cell(titleCol), cell(albumCol)
			seen := map[string]bool{}
			for _, c := range artistCols {
				if a := cell(c); a != "" && !seen[a] {
					seen[a] = true
					t.Artists = append(t.Artists, a)
				}
			}
		}
		f.tracks = append(f.tracks, t)
	}
	return f, true
}

var timeLayouts = []string{time.RFC3339, "2006-01-02 15:04:05 MST", "2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02"}

func parseTakeoutTime(s string) time.Time {
	s = strings.TrimSpace(s)
	for _, l := range timeLayouts {
		if t, err := time.Parse(l, s); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

var videosSuffix = regexp.MustCompile(`(?i)[\s_-]*(videos|vidéos|vídeos)$`)

// takeoutName is the playlist name of a file: the file name without ".csv"
// and without the "-videos" the export adds.
func takeoutName(file string) string {
	base := path.Base(strings.ReplaceAll(file, "\\", "/"))
	base = strings.TrimSuffix(base, path.Ext(base))
	return strings.TrimSpace(videosSuffix.ReplaceAllString(base, ""))
}

// isFavoritesName: the playlist of liked music ("Liked music", "Musik, die ich mag", "Liked videos", "Mag ich").
func isFavoritesName(name string) bool {
	n := strings.ToLower(name)
	return containsAny(n, "liked", "mag ich", "ich mag", "gefällt", "gefaellt", "me gusta", "j'aime", "mi piace")
}

var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

func slug(name string) string {
	s := strings.Trim(slugRe.ReplaceAllString(textnorm.Fold(name), "-"), "-")
	if len(s) > 80 {
		s = s[:80]
	}
	if s == "" {
		s = "list"
	}
	return s
}

// assembleArchive names the files and turns them into sources.
func assembleArchive(files []csvFile) Archive {
	var titles []string
	for _, f := range files {
		titles = append(titles, f.titles...)
	}
	// The index has the real titles (file names lose characters like "/" and "?").
	byFile := map[string]string{}
	for _, t := range titles {
		byFile[normHeader(takeoutName(t+".csv"))] = t
	}
	a := Archive{Sources: []ArchiveSource{}}
	used := map[string]int{}
	for _, f := range files {
		if f.kind != csvPlaylist && f.kind != csvLibrary || len(f.tracks) == 0 {
			continue
		}
		name := takeoutName(f.name)
		if t, ok := byFile[normHeader(name)]; ok {
			name = t
		}
		kind, prefix := KindPlaylist, "pl"
		switch {
		case f.kind == csvLibrary:
			kind, prefix = KindLibrary, "lib"
			if name == "" {
				name = "Library songs"
			}
		case isFavoritesName(name):
			kind, prefix = KindFavorites, "fav"
		}
		if name == "" {
			name = fmt.Sprintf("Playlist %d", len(a.Sources)+1)
		}
		ref := archiveRefPrefix + prefix + ":" + slug(name)
		if kind == KindFavorites {
			ref = archiveRefPrefix + prefix // the same in every language: a new upload merges
		}
		if used[ref]++; used[ref] > 1 {
			ref = fmt.Sprintf("%s-%d", ref, used[ref])
		}
		tracks := dedupeVideos(f.tracks)
		if kind == KindFavorites {
			sortNewestFirst(tracks)
		}
		a.Sources = append(a.Sources, ArchiveSource{Ref: ref, Kind: kind, Name: name, Tracks: tracks})
	}
	order := map[string]int{KindFavorites: 0, KindLibrary: 1, KindPlaylist: 2}
	sort.SliceStable(a.Sources, func(i, j int) bool { return order[a.Sources[i].Kind] < order[a.Sources[j].Kind] })
	return a
}

func dedupeVideos(in []SourceTrack) []SourceTrack {
	seen := make(map[string]bool, len(in))
	out := make([]SourceTrack, 0, len(in))
	for _, t := range in {
		if seen[t.ExternalID] {
			continue
		}
		seen[t.ExternalID] = true
		out = append(out, t)
	}
	return out
}

// sortNewestFirst orders favorites by the time they were added (newest first), when most have one.
func sortNewestFirst(ts []SourceTrack) {
	dated := 0
	for _, t := range ts {
		if !t.AddedAt.IsZero() {
			dated++
		}
	}
	if len(ts) == 0 || dated*10 < len(ts)*9 {
		return
	}
	sort.SliceStable(ts, func(i, j int) bool { return ts[i].AddedAt.After(ts[j].AddedAt) })
}

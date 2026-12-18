package playlistimport

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding/charmap"
)

const (
	// MaxFileSize is the biggest CSV upload.
	MaxFileSize = 2 << 20
	// MaxFileRows is the most rows read from a CSV.
	MaxFileRows = 10000
)

// File is the provider of uploaded CSV exports (Exportify for Spotify,
// TuneMyMusic, a spreadsheet with title and artist columns). It has no links
// and can't read a list again.
type File struct{}

func NewFile() *File { return &File{} }

func (File) ID() string                                    { return "file" }
func (File) Name() string                                  { return "CSV" }
func (File) Example() string                               { return "" }
func (File) Parse(string) (string, bool)                   { return "", false }
func (File) Fetch(context.Context, string) (Source, error) { return Source{}, ErrNoSync }

// columns the CSV may have, by header name (lowercase). The first header of a
// list that is found wins.
var csvColumns = map[string][]string{
	"title":    {"track name", "track title", "track", "title", "titel", "song", "song title", "songtitel", "name", "track name(s)"},
	"artist":   {"artist name(s)", "artist name", "artist names", "artists", "artist", "künstler", "kuenstler", "interpret", "artiste", "artist(s)"},
	"album":    {"album name", "album title", "album", "albumtitel"},
	"isrc":     {"isrc", "track isrc"},
	"duration": {"duration (ms)", "duration_ms", "duration ms", "track duration (ms)", "length (ms)", "duration", "dauer", "length"},
	"explicit": {"explicit", "is explicit", "explicit?"},
	"playlist": {"playlist name", "playlist", "playlist title"},
	"id":       {"track uri", "spotify uri", "spotify id", "video id", "videoid", "track id"},
}

// ParseCSV reads a playlist export. name is the file name, used for the
// playlist's name when the file has no name column.
func ParseCSV(r io.Reader, name string) (Source, error) {
	raw, err := io.ReadAll(io.LimitReader(r, MaxFileSize+1))
	if err != nil {
		return Source{}, fmt.Errorf("%w: %w", ErrBadFile, err)
	}
	if len(raw) > MaxFileSize {
		return Source{}, fmt.Errorf("%w: larger than %d MB", ErrBadFile, MaxFileSize>>20)
	}
	raw = bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	if !utf8.Valid(raw) { // Excel's "CSV" is often Windows-1252
		if dec, err := charmap.Windows1252.NewDecoder().Bytes(raw); err == nil {
			raw = dec
		}
	}
	cr := csv.NewReader(bytes.NewReader(raw))
	cr.Comma = detectDelimiter(raw)
	cr.FieldsPerRecord = -1
	cr.LazyQuotes = true
	cr.TrimLeadingSpace = true
	head, err := cr.Read()
	if err != nil {
		return Source{}, fmt.Errorf("%w: no header row", ErrBadFile)
	}
	idx := map[string]int{}
	for k, names := range csvColumns {
		for _, n := range names {
			for i, h := range head {
				if strings.EqualFold(strings.TrimSpace(h), n) {
					if _, ok := idx[k]; !ok {
						idx[k] = i
					}
				}
			}
			if _, ok := idx[k]; ok {
				break
			}
		}
	}
	ti, ok := idx["title"]
	if !ok {
		if _, vid := idx["id"]; vid {
			return Source{}, fmt.Errorf("%w: the file only has video ids (a Google Takeout export); export the playlist with a tool that includes titles and artists, for example TuneMyMusic or Exportify", ErrBadFile)
		}
		return Source{}, fmt.Errorf("%w: no title column (expected for example \"Track Name\" and \"Artist Name(s)\")", ErrBadFile)
	}
	_, hasArtist := idx["artist"]
	if !hasArtist {
		return Source{}, fmt.Errorf("%w: no artist column", ErrBadFile)
	}
	msColumn := false
	if i, ok := idx["duration"]; ok {
		h := strings.ToLower(head[i])
		msColumn = strings.Contains(h, "ms")
	}
	cell := func(rec []string, k string) string {
		i, ok := idx[k]
		if !ok || i >= len(rec) {
			return ""
		}
		return strings.TrimSpace(rec[i])
	}
	src := Source{Name: strings.TrimSpace(strings.TrimSuffix(path.Base(strings.ReplaceAll(name, "\\", "/")), path.Ext(name)))}
	if src.Name == "." || src.Name == "/" {
		src.Name = ""
	}
	for {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			continue // a broken line is skipped
		}
		if ti >= len(rec) || strings.TrimSpace(rec[ti]) == "" {
			continue
		}
		if len(src.Tracks) >= MaxFileRows {
			src.Truncated = true
			break
		}
		if pn := cell(rec, "playlist"); pn != "" && len(src.Tracks) == 0 {
			src.Name = pn
		}
		t := SourceTrack{
			Title: strings.TrimSpace(rec[ti]), Album: cell(rec, "album"), ISRC: normISRC(cell(rec, "isrc")),
			Artists: splitCSVArtists(cell(rec, "artist")), DurationMs: csvDuration(cell(rec, "duration"), msColumn),
			ExternalID: cell(rec, "id"),
		}
		switch strings.ToLower(cell(rec, "explicit")) {
		case "true", "yes", "1", "explicit", "ja":
			t.Explicit = true
		}
		src.Tracks = append(src.Tracks, t)
	}
	if len(src.Tracks) == 0 {
		return Source{}, ErrEmpty
	}
	return src, nil
}

// detectDelimiter picks the separator of the header line: comma, semicolon or tab.
func detectDelimiter(raw []byte) rune {
	line := raw
	if i := bytes.IndexByte(raw, '\n'); i >= 0 {
		line = raw[:i]
	}
	best, n := ',', 0
	for _, d := range []rune{',', ';', '\t'} {
		if c := bytes.Count(line, []byte(string(d))); c > n {
			best, n = d, c
		}
	}
	return best
}

// splitCSVArtists splits "A; B" (Exportify) into names. A list with commas only
// ("A, B") is kept as one text: names with a comma are common, and the
// matcher tries the parts and the whole.
func splitCSVArtists(s string) []string {
	sep := ";"
	if !strings.Contains(s, ";") {
		sep = "\x00"
	}
	var out []string
	for _, p := range strings.Split(s, sep) {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// csvDuration reads milliseconds (a column named ms, or a number above 20,000),
// seconds (a smaller number) or "m:ss".
func csvDuration(s string, ms bool) int {
	if s == "" {
		return 0
	}
	if strings.Contains(s, ":") {
		return parseClock(s) * 1000
	}
	f, err := strconv.ParseFloat(strings.ReplaceAll(s, ",", "."), 64)
	if err != nil || f < 0 {
		return 0
	}
	if !ms && f < 20000 {
		return int(f * 1000)
	}
	return int(f)
}

// normISRC uppercases an ISRC and drops dashes; anything that isn't one is dropped.
func normISRC(s string) string {
	s = strings.ToUpper(strings.NewReplacer("-", "", " ", "").Replace(s))
	if len(s) != 12 {
		return ""
	}
	for _, r := range s {
		if (r < 'A' || r > 'Z') && (r < '0' || r > '9') {
			return ""
		}
	}
	return s
}

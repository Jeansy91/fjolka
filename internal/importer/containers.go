package importer

import (
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"go.senan.xyz/taglib"
)

// Problem codes of a file whose tags are stored more than once.
const (
	// ProblemID3v1 is an ID3v1 block at the end (MP3 and FLAC): a second,
	// stale copy of the tags.
	ProblemID3v1 = "id3v1"
	// ProblemAPE is an APEv2 block at the end (MP3 and FLAC).
	ProblemAPE = "apev2"
	// ProblemID3v2Many is more than one ID3v2 tag stacked at the start.
	ProblemID3v2Many = "id3v2_multiple"
	// ProblemID3v2Old is an ID3v2.2 or 2.3 tag (MP3); one ID3v2.4 tag is the goal.
	ProblemID3v2Old = "id3v2_version"
	// ProblemID3v2InFLAC is an ID3v2 tag in front of a FLAC stream.
	ProblemID3v2InFLAC = "id3v2_in_flac"
	// ProblemVorbisMany is more than one Vorbis comment block in a FLAC file.
	ProblemVorbisMany = "vorbis_multiple"
	// ProblemIlstMany is more than one ilst atom in an MP4 file.
	ProblemIlstMany = "ilst_multiple"
	// ProblemDuplicateValue is a tag that holds the same value twice.
	ProblemDuplicateValue = "duplicate_value"
)

// TagProblem is one thing wrong with how a file stores its tags.
type TagProblem struct {
	Code string
	// Detail is the tag name for a duplicate value, the version for an old
	// ID3v2 tag and the number of copies for repeated containers.
	Detail string
}

func (p TagProblem) String() string {
	if p.Detail == "" {
		return p.Code
	}
	return p.Code + " (" + p.Detail + ")"
}

// TagReport says how a file stores its tags.
type TagReport struct {
	// Format is "mp3", "flac", "mp4" or "" for formats without a container check.
	Format   string
	Problems []TagProblem
}

// Clean reports whether the file has one tag container and no repeated values.
func (r TagReport) Clean() bool { return len(r.Problems) == 0 }

// NeedsCleaning reports whether the file is worth rewriting. An MP3 whose only
// problems are an ID3v2.3 tag and an ID3v1 block is not: ordinary players read
// both. Files that are written here are checked with Clean, which is strict.
func (r TagReport) NeedsCleaning() bool {
	return slices.ContainsFunc(r.Problems, func(p TagProblem) bool {
		harmless := p.Code == ProblemID3v1 || p.Code == ProblemID3v2Old && p.Detail == "2.3"
		return r.Format != "mp3" || !harmless
	})
}

// Has reports whether the report holds a problem with the code.
func (r TagReport) Has(code string) bool {
	return slices.ContainsFunc(r.Problems, func(p TagProblem) bool { return p.Code == code })
}

func (r TagReport) String() string {
	var s []string
	for _, p := range r.Problems {
		s = append(s, p.String())
	}
	return strings.Join(s, ", ")
}

// layout is where the tag containers of a file are.
type layout struct {
	format string
	size   int64
	// id3 are the ID3v2 tags at the start, in order; start is where the audio
	// (or for FLAC the stream marker) begins after all of them.
	id3   []span
	start int64
	// end is where the data ends before the trailing ID3v1/APE blocks.
	end int64
	// v1 and ape count the trailing blocks.
	v1, ape int
	// vorbis are the offsets of the headers of FLAC Vorbis comment blocks.
	vorbis []int64
	// ilst are the offsets of the headers of MP4 ilst atoms.
	ilst []int64
}

type span struct {
	off, n  int64
	version int
}

func formatOf(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mp3":
		return "mp3"
	case ".flac":
		return "flac"
	case ".m4a", ".m4b", ".mp4", ".aac":
		return "mp4"
	}
	return ""
}

func readLayout(path string) (layout, error) {
	l := layout{format: formatOf(path)}
	if l.format == "" {
		return l, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return l, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return l, err
	}
	l.size, l.end = st.Size(), st.Size()
	if l.format == "mp4" {
		return l, mp4Atoms(f, &l)
	}
	// ID3v2 tags stacked at the start.
	var h [10]byte
	for l.start+10 <= l.size {
		if _, err := f.ReadAt(h[:], l.start); err != nil {
			return l, err
		}
		if string(h[:3]) != "ID3" || h[3] == 0xff || h[6]&0x80 != 0 || h[7]&0x80 != 0 || h[8]&0x80 != 0 || h[9]&0x80 != 0 {
			break
		}
		n := 10 + int64(h[6])<<21 + int64(h[7])<<14 + int64(h[8])<<7 + int64(h[9])
		if h[5]&0x10 != 0 { // footer
			n += 10
		}
		if l.start+n > l.size {
			break
		}
		l.id3 = append(l.id3, span{l.start, n, int(h[3])})
		l.start += n
	}
	// ID3v1 and APEv2 blocks at the end, in any order.
	for l.end-l.start >= 32 {
		if l.end-l.start >= 128 {
			var b [3]byte
			if _, err := f.ReadAt(b[:], l.end-128); err != nil {
				return l, err
			}
			if string(b[:]) == "TAG" {
				l.end -= 128
				l.v1++
				continue
			}
		}
		var foot [32]byte
		if _, err := f.ReadAt(foot[:], l.end-32); err != nil {
			return l, err
		}
		if string(foot[:8]) != "APETAGEX" {
			break
		}
		n := int64(binary.LittleEndian.Uint32(foot[12:16]))
		if binary.LittleEndian.Uint32(foot[20:24])&0x80000000 != 0 {
			n += 32 // header
		}
		if n < 32 || n > l.end-l.start {
			break
		}
		l.end -= n
		l.ape++
	}
	if l.format == "flac" {
		return l, flacBlocks(f, &l)
	}
	return l, nil
}

func flacBlocks(f *os.File, l *layout) error {
	var h [4]byte
	if _, err := f.ReadAt(h[:], l.start); err != nil || string(h[:]) != "fLaC" {
		return nil // not a stream we know; leave it to the tag library
	}
	pos := l.start + 4
	for pos+4 <= l.end {
		if _, err := f.ReadAt(h[:], pos); err != nil {
			return err
		}
		if h[0]&0x7f == 4 {
			l.vorbis = append(l.vorbis, pos)
		}
		pos += 4 + (int64(h[1])<<16 | int64(h[2])<<8 | int64(h[3]))
		if h[0]&0x80 != 0 {
			break
		}
	}
	return nil
}

// mp4Atoms finds the ilst atoms below moov.
func mp4Atoms(f *os.File, l *layout) error {
	var walk func(off, end int64, depth int) error
	walk = func(off, end int64, depth int) error {
		var h [16]byte
		for off+8 <= end {
			if _, err := f.ReadAt(h[:8], off); err != nil {
				return err
			}
			n := int64(binary.BigEndian.Uint32(h[:4]))
			hdr := int64(8)
			switch n {
			case 1:
				if _, err := f.ReadAt(h[8:16], off+8); err != nil {
					return err
				}
				n, hdr = int64(binary.BigEndian.Uint64(h[8:16])), 16 //nolint:gosec // a size above MaxInt64 fails the bounds check below as negative
			case 0:
				n = end - off
			}
			if n < hdr || off+n > end {
				return nil // damaged: stop looking
			}
			switch string(h[4:8]) {
			case "ilst":
				l.ilst = append(l.ilst, off)
			case "moov", "udta":
				if depth < 4 {
					if err := walk(off+hdr, off+n, depth+1); err != nil {
						return err
					}
				}
			case "meta":
				if depth < 4 && n >= hdr+4 {
					if err := walk(off+hdr+4, off+n, depth+1); err != nil {
						return err
					}
				}
			}
			off += n
		}
		return nil
	}
	return walk(0, l.size, 0)
}

// InspectTags reports how the file at path stores its tags: more than one
// container, stale copies at the end, repeated values. It reads the file and
// changes nothing, so a preview of cleaning up the library can use it.
func InspectTags(path string) (TagReport, error) {
	return inspectTags(path, func() (map[string][]string, error) { return taglib.ReadTags(path) })
}

// InspectTagsOf is InspectTags for a caller that has read the tags of the file
// already, so they aren't read a second time.
func InspectTagsOf(path string, tags map[string][]string) (TagReport, error) {
	return inspectTags(path, func() (map[string][]string, error) { return tags, nil })
}

func inspectTags(path string, read func() (map[string][]string, error)) (TagReport, error) {
	l, err := readLayout(path)
	if err != nil {
		return TagReport{}, err
	}
	r := TagReport{Format: l.format}
	add := func(code, detail string) { r.Problems = append(r.Problems, TagProblem{code, detail}) }
	switch l.format {
	case "mp3":
		if len(l.id3) > 1 {
			add(ProblemID3v2Many, fmt.Sprint(len(l.id3)))
		}
		if len(l.id3) > 0 && l.id3[0].version != 4 {
			add(ProblemID3v2Old, fmt.Sprintf("2.%d", l.id3[0].version))
		}
	case "flac":
		if len(l.id3) > 0 {
			add(ProblemID3v2InFLAC, "")
		}
		if len(l.vorbis) > 1 {
			add(ProblemVorbisMany, fmt.Sprint(len(l.vorbis)))
		}
	case "mp4":
		if len(l.ilst) > 1 {
			add(ProblemIlstMany, fmt.Sprint(len(l.ilst)))
		}
	}
	if l.v1 > 0 {
		add(ProblemID3v1, "")
	}
	if l.ape > 0 {
		add(ProblemAPE, "")
	}
	tags, err := read()
	if err != nil {
		return r, err
	}
	var keys []string
	for k, v := range tags {
		if len(dedupe(v)) != len(v) {
			keys = append(keys, strings.ToUpper(k))
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		add(ProblemDuplicateValue, k)
	}
	return r, nil
}

// StripExtraTags leaves one tag container in the file: an MP3 keeps its first
// ID3v2 tag, a FLAC file only its first Vorbis comment block, an MP4 file its
// first ilst atom, and ID3v1 and APEv2 blocks go. Audio data is not touched.
// Call it after the tags are written; the container that stays is the one the
// tag library updates. It reports whether the file changed.
func StripExtraTags(path string) (bool, error) {
	l, err := readLayout(path)
	if err != nil || l.format == "" {
		return false, err
	}
	changed := false
	if len(l.ilst) > 1 {
		// Same size, so no offset moves: the surplus atoms become free space.
		if err := patch(path, l.ilst[1:], 4, func(_ byte) []byte { return []byte("free") }); err != nil {
			return false, err
		}
		changed = true
	}
	if len(l.vorbis) > 1 {
		// Surplus Vorbis comment blocks become padding blocks (type 1).
		if err := patch(path, l.vorbis[1:], 0, func(b byte) []byte { return []byte{b&0x80 | 1} }); err != nil {
			return false, err
		}
		changed = true
	}
	if l.format == "mp4" {
		return changed, nil
	}
	keep := 1 // MP3 keeps the first ID3v2 tag
	if l.format == "flac" {
		keep = 0
	}
	if len(l.id3) > keep {
		return true, rewriteWithout(path, l, keep)
	}
	if l.end < l.size {
		if err := os.Truncate(path, l.end); err != nil {
			return false, err
		}
		changed = true
	}
	return changed, nil
}

// patch overwrites bytes at offs+at with what repl makes of the first byte there.
func patch(path string, offs []int64, at int64, repl func(first byte) []byte) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return err
	}
	for _, o := range offs {
		var b [1]byte
		if _, err = f.ReadAt(b[:], o+at); err != nil {
			break
		}
		if _, err = f.WriteAt(repl(b[0]), o+at); err != nil {
			break
		}
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// rewriteWithout writes the file again with only the first keep ID3v2 tags
// and without the trailing blocks.
func rewriteWithout(path string, l layout, keep int) error {
	in, err := os.Open(path)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := filepath.Join(filepath.Dir(path), ".fjolka-strip-"+filepath.Base(path))
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644) //nolint:gosec // library files must stay readable by players, Samba and the scanner
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		if !ok {
			_ = out.Close() // safety net for early returns; the happy path checks Close below
			_ = os.Remove(tmp)
		}
	}()
	for _, s := range l.id3[:keep] {
		if _, err := io.Copy(out, io.NewSectionReader(in, s.off, s.n)); err != nil {
			return err
		}
	}
	if _, err := io.Copy(out, io.NewSectionReader(in, l.start, l.end-l.start)); err != nil {
		return err
	}
	if err := out.Sync(); err != nil {
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	if st, err := os.Stat(path); err == nil {
		_ = os.Chmod(tmp, st.Mode())
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	ok = true
	return nil
}

// dedupe drops repeats of identical values, keeping the order of first
// appearance; different values of a multi-valued tag stay.
func dedupe(vs []string) []string {
	if len(vs) < 2 {
		return vs
	}
	out := make([]string, 0, len(vs))
	for _, v := range vs {
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}
